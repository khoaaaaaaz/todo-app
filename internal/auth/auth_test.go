package auth

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"todo-app/internal/config"
	"todo-app/internal/model"
	"todo-app/internal/storage"
)

func setupTestAuth(t *testing.T, nowPtr *time.Time, secureCookie bool) (*Service, *sql.DB, *bytes.Buffer) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "auth.db")
	db, err := storage.OpenDB(context.Background(), config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	nowFn := func() time.Time { return *nowPtr }
	var logBuf bytes.Buffer
	logger := config.NewLogger(&logBuf, slog.LevelInfo)

	svc := NewService(db, Options{
		SessionTTL:   1 * time.Hour,
		SecureCookie: secureCookie,
		Limiter: NewLoginLimiter(LimiterConfig{
			IPMaxAttempts:   5,
			IPWindow:        1 * time.Minute,
			UserMaxFailures: 3,
			UserLockWindow:  15 * time.Minute,
			Now:             nowFn,
		}),
		Now:        nowFn,
		Logger:     logger,
		iterations: 1000, // giảm vòng lặp trong test tích hợp để chạy nhanh; 600.000 vòng đã test ở password_test.go
	})
	return svc, db, &logBuf
}

func TestAuth_BootstrapAdminFromEnvAndNoPasswordInLogs(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, logBuf := setupTestAuth(t, &now, true)

	// Thiếu biến môi trường -> ErrInvalidInput
	t.Setenv("APP_ADMIN_USERNAME", "")
	t.Setenv("APP_ADMIN_PASSWORD", "")
	if _, err := svc.CreateAdminFromEnv(ctx); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("CreateAdminFromEnv() khi trống phải báo ErrInvalidInput, nhận: %v", err)
	}

	const secretPass = "SuperSecretAdmin#2026"
	t.Setenv("APP_ADMIN_USERNAME", "  Admin_One ")
	t.Setenv("APP_ADMIN_PASSWORD", secretPass)

	admin, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}
	if admin.Username != "admin_one" || admin.Role != model.RoleAdmin || admin.Disabled {
		t.Errorf("admin không khớp: %+v", admin)
	}

	// Gọi lại lần 2 cùng username -> ErrUserExists
	if _, err := svc.CreateAdminFromEnv(ctx); !errors.Is(err, ErrUserExists) {
		t.Errorf("CreateAdminFromEnv() lần 2 lỗi = %v; mong muốn %v", err, ErrUserExists)
	}

	// Mật khẩu tuyệt đối không được xuất hiện trong log
	if strings.Contains(logBuf.String(), secretPass) {
		t.Errorf("mật khẩu bị rò rỉ trong log: %s", logBuf.String())
	}
}

func TestAuth_LoginSessionCookieExpiryAndLogout(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, db, _ := setupTestAuth(t, &now, true)

	t.Setenv("APP_ADMIN_USERNAME", "khoa")
	t.Setenv("APP_ADMIN_PASSWORD", "Password123!")
	if _, err := svc.CreateAdminFromEnv(ctx); err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}

	// Đăng nhập thành công
	token, user, err := svc.Login(ctx, "203.0.113.10", "  Khoa ", "Password123!")
	if err != nil {
		t.Fatalf("Login() lỗi = %v", err)
	}
	if user.Username != "khoa" || user.Role != model.RoleAdmin {
		t.Fatalf("Login() trả user sai: %+v", user)
	}
	if token == "" {
		t.Fatal("token phiên không được rỗng")
	}

	// DB chỉ lưu SHA-256 của token, không lưu token gốc
	var storedHash string
	if err := db.QueryRowContext(ctx, `SELECT token_hash FROM sessions WHERE username = 'khoa'`).Scan(&storedHash); err != nil {
		t.Fatalf("đọc bảng sessions lỗi = %v", err)
	}
	if storedHash == token || storedHash != HashToken(token) {
		t.Errorf("sessions.token_hash = %q; phải là SHA-256 của token gốc", storedHash)
	}

	// Kiểm tra cờ cookie HttpOnly, Secure, SameSite=Lax
	cookie := svc.NewSessionCookie(token)
	if !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Name != SessionCookieName {
		t.Errorf("cookie flags chưa chuẩn: %+v", cookie)
	}

	// Xác thực qua HTTP request
	req := httptest.NewRequest(http.MethodGet, "/tasks", nil)
	req.AddCookie(cookie)
	authed, err := svc.AuthenticateRequest(ctx, req)
	if err != nil {
		t.Fatalf("AuthenticateRequest() lỗi = %v", err)
	}
	if authed.Username != "khoa" || authed.Role != model.RoleAdmin {
		t.Errorf("AuthenticateRequest() = %+v", authed)
	}

	// Kiểm tra phiên hết hạn sau 1 giờ
	now = now.Add(61 * time.Minute)
	if _, err := svc.Authenticate(ctx, token); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Authenticate() khi phiên hết hạn lỗi = %v; mong muốn %v", err, ErrUnauthenticated)
	}

	// Đăng nhập lại rồi Logout -> phiên bị hủy ngay
	token2, _, err := svc.Login(ctx, "203.0.113.10", "khoa", "Password123!")
	if err != nil {
		t.Fatalf("Login() lần 2 lỗi = %v", err)
	}
	if err := svc.Logout(ctx, token2); err != nil {
		t.Fatalf("Logout() lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, token2); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Authenticate() sau Logout lỗi = %v; mong muốn %v", err, ErrUnauthenticated)
	}
	clearCookie := svc.ClearSessionCookie()
	if clearCookie.MaxAge != -1 || !clearCookie.HttpOnly || !clearCookie.Secure {
		t.Errorf("ClearSessionCookie() chưa chuẩn: %+v", clearCookie)
	}
}

func TestAuth_LoginRateLimitIPAndUsername(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "CorrectPass123")
	if _, err := svc.CreateAdminFromEnv(ctx); err != nil {
		t.Fatalf("seed admin lỗi = %v", err)
	}

	// 3 lần sai từ 3 IP khác nhau -> khóa theo username "boss"
	for i, ip := range []string{"198.51.100.1", "198.51.100.2", "198.51.100.3"} {
		_, _, err := svc.Login(ctx, ip, "boss", "wrong-pass")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("lần sai %d lỗi = %v; mong muốn %v", i+1, err, ErrInvalidCredentials)
		}
	}

	// Lần 4 dù gõ ĐÚNG mật khẩu từ IP mới vẫn bị chặn ErrRateLimited do khóa theo username
	if _, _, err := svc.Login(ctx, "198.51.100.4", "boss", "CorrectPass123"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("Login() khi username bị khóa lỗi = %v; mong muốn %v", err, ErrRateLimited)
	}

	// Sau 15 phút tài khoản tự mở lại -> đăng nhập đúng thành công
	now = now.Add(15 * time.Minute)
	if _, _, err := svc.Login(ctx, "198.51.100.4", "boss", "CorrectPass123"); err != nil {
		t.Fatalf("Login() sau khi hết khóa username lỗi = %v", err)
	}

	// Kiểm tra chặn theo IP (IPMaxAttempts = 5)
	const attackerIP = "203.0.113.99"
	for i := range 5 {
		_, _, err := svc.Login(ctx, attackerIP, "user_khac_"+string(rune('a'+i)), "wrong-pass")
		if !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("lần thử %d từ attackerIP lỗi = %v", i+1, err)
		}
	}
	if _, _, err := svc.Login(ctx, attackerIP, "boss", "CorrectPass123"); !errors.Is(err, ErrRateLimited) {
		t.Errorf("lần thứ 6 từ cùng IP phải bị chặn ErrRateLimited, nhận: %v", err)
	}
}

func TestAuth_SessionJoinImmediateDisableAndRoleChange(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("seed admin lỗi = %v", err)
	}

	if _, err := svc.CreateUser(ctx, admin, "lan", "LanPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(lan) lỗi = %v", err)
	}

	lanToken, _, err := svc.Login(ctx, "127.0.0.1", "lan", "LanPass123")
	if err != nil {
		t.Fatalf("Login(lan) lỗi = %v", err)
	}

	// Đổi quyền lan từ member -> viewer: phiên cũ phản ánh role mới NGAY LẬP TỨC nhờ JOIN
	if err := svc.UpdateUserRole(ctx, admin, "lan", model.RoleViewer); err != nil {
		t.Fatalf("UpdateUserRole() lỗi = %v", err)
	}
	authed, err := svc.Authenticate(ctx, lanToken)
	if err != nil {
		t.Fatalf("Authenticate() sau đổi role lỗi = %v", err)
	}
	if authed.Role != model.RoleViewer {
		t.Errorf("role từ Authenticate() = %q; mong muốn %q ngay lập tức", authed.Role, model.RoleViewer)
	}

	// Khóa tài khoản lan: mất quyền NGAY LẬP TỨC và không thể đăng nhập lại
	if err := svc.SetUserDisabled(ctx, admin, "lan", true); err != nil {
		t.Fatalf("SetUserDisabled(true) lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, lanToken); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Authenticate() của tài khoản vừa bị khóa lỗi = %v; mong muốn %v", err, ErrUnauthenticated)
	}
	if _, _, err := svc.Login(ctx, "127.0.0.1", "lan", "LanPass123"); !errors.Is(err, ErrAccountDisabled) {
		t.Errorf("Login() tài khoản bị khóa lỗi = %v; mong muốn %v", err, ErrAccountDisabled)
	}

	// Mở khóa lại cho lan
	if err := svc.SetUserDisabled(ctx, admin, "lan", false); err != nil {
		t.Fatalf("SetUserDisabled(false) lỗi = %v", err)
	}
	if _, _, err := svc.Login(ctx, "127.0.0.1", "lan", "LanPass123"); err != nil {
		t.Fatalf("Login() sau khi mở khóa lỗi = %v", err)
	}
}

func TestAuth_ProtectLastActiveAdmin(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "admin1")
	t.Setenv("APP_ADMIN_PASSWORD", "AdminPass1")
	admin1, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("seed admin1 lỗi = %v", err)
	}

	// Không cho hạ quyền admin cuối cùng
	if err := svc.UpdateUserRole(ctx, admin1, "admin1", model.RoleMember); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("hạ quyền admin cuối lỗi = %v; mong muốn %v", err, ErrLastAdmin)
	}
	// Không cho khóa admin cuối cùng
	if err := svc.SetUserDisabled(ctx, admin1, "admin1", true); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("khóa admin cuối lỗi = %v; mong muốn %v", err, ErrLastAdmin)
	}

	// Tạo thêm admin2 -> lúc này có 2 admin đang hoạt động nên được phép khóa admin1
	admin2, err := svc.CreateUser(ctx, admin1, "admin2", "AdminPass2", model.RoleAdmin)
	if err != nil {
		t.Fatalf("CreateUser(admin2) lỗi = %v", err)
	}
	if err := svc.SetUserDisabled(ctx, admin2, "admin1", true); err != nil {
		t.Fatalf("khóa admin1 khi còn admin2 phải thành công, lỗi = %v", err)
	}

	// Bây giờ admin2 là admin đang hoạt động cuối cùng -> không cho hạ quyền hay khóa admin2
	if err := svc.UpdateUserRole(ctx, admin2, "admin2", model.RoleViewer); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("hạ quyền admin2 cuối cùng lỗi = %v; mong muốn %v", err, ErrLastAdmin)
	}
	if err := svc.SetUserDisabled(ctx, admin2, "admin2", true); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("khóa admin2 cuối cùng lỗi = %v; mong muốn %v", err, ErrLastAdmin)
	}
}

func TestAuth_ChangeAndResetPasswordRevokesOldSessions(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("seed admin lỗi = %v", err)
	}

	member, err := svc.CreateUser(ctx, admin, "khoa", "OldPass123", model.RoleMember)
	if err != nil {
		t.Fatalf("CreateUser(khoa) lỗi = %v", err)
	}

	// Đăng nhập trên 2 thiết bị -> có 2 phiên đang hoạt động
	tok1, _, err := svc.Login(ctx, "127.0.0.1", "khoa", "OldPass123")
	if err != nil {
		t.Fatalf("Login() 1 lỗi = %v", err)
	}
	tok2, _, err := svc.Login(ctx, "127.0.0.1", "khoa", "OldPass123")
	if err != nil {
		t.Fatalf("Login() 2 lỗi = %v", err)
	}

	// Đổi mật khẩu sai mật khẩu hiện tại -> ErrInvalidCredentials
	if err := svc.ChangePassword(ctx, member, "WrongCurrent", "NewPass456"); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("ChangePassword() sai MK cũ lỗi = %v; mong muốn %v", err, ErrInvalidCredentials)
	}

	// Đổi mật khẩu thành công -> cả 2 phiên cũ bị hủy ngay
	if err := svc.ChangePassword(ctx, member, "OldPass123", "NewPass456"); err != nil {
		t.Fatalf("ChangePassword() lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, tok1); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("phiên 1 phải bị hủy sau khi đổi mật khẩu, lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, tok2); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("phiên 2 phải bị hủy sau khi đổi mật khẩu, lỗi = %v", err)
	}

	// Đăng nhập bằng mật khẩu mới thành công
	tok3, _, err := svc.Login(ctx, "127.0.0.1", "khoa", "NewPass456")
	if err != nil {
		t.Fatalf("Login() bằng MK mới lỗi = %v", err)
	}

	// Admin đặt lại mật khẩu cho khoa -> tok3 cũng bị hủy ngay
	if err := svc.ResetPassword(ctx, admin, "khoa", "ResetPass789"); err != nil {
		t.Fatalf("ResetPassword() lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, tok3); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("phiên cũ phải bị hủy sau khi admin ResetPassword, lỗi = %v", err)
	}
	if _, _, err := svc.Login(ctx, "127.0.0.1", "khoa", "ResetPass789"); err != nil {
		t.Fatalf("Login() bằng MK sau reset lỗi = %v", err)
	}
}

func TestAuth_AdminOnlyManagementAndListUsers(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, _, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("seed admin lỗi = %v", err)
	}

	member := model.User{Username: "khoa", Role: model.RoleMember}
	viewer := model.User{Username: "lan", Role: model.RoleViewer}

	// member và viewer không được quản lý user
	for _, nonAdmin := range []model.User{member, viewer} {
		if _, err := svc.ListUsers(ctx, nonAdmin); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("ListUsers(%s) lỗi = %v; mong muốn ErrForbidden", nonAdmin.Role, err)
		}
		if _, err := svc.CreateUser(ctx, nonAdmin, "newuser", "Pass1234", model.RoleViewer); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("CreateUser(%s) lỗi = %v; mong muốn ErrForbidden", nonAdmin.Role, err)
		}
		if err := svc.UpdateUserRole(ctx, nonAdmin, "boss", model.RoleViewer); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("UpdateUserRole(%s) lỗi = %v; mong muốn ErrForbidden", nonAdmin.Role, err)
		}
		if err := svc.SetUserDisabled(ctx, nonAdmin, "boss", true); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("SetUserDisabled(%s) lỗi = %v; mong muốn ErrForbidden", nonAdmin.Role, err)
		}
		if err := svc.ResetPassword(ctx, nonAdmin, "boss", "Pass1234"); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("ResetPassword(%s) lỗi = %v; mong muốn ErrForbidden", nonAdmin.Role, err)
		}
	}

	if _, err := svc.CreateUser(ctx, admin, "an_user", "Pass1234", model.RoleViewer); err != nil {
		t.Fatalf("CreateUser() lỗi = %v", err)
	}
	// ROLE-09: tạo 'Khoa' khi đã có 'khoa' phải báo ErrUserExists
	if _, err := svc.CreateUser(ctx, admin, "khoa", "Pass1234", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(khoa) lỗi = %v", err)
	}
	if _, err := svc.CreateUser(ctx, admin, "Khoa", "Pass1234", model.RoleMember); !errors.Is(err, ErrUserExists) {
		t.Errorf("CreateUser('Khoa') khi đã có 'khoa' lỗi = %v; mong muốn %v", err, ErrUserExists)
	}

	users, err := svc.ListUsers(ctx, admin)
	if err != nil {
		t.Fatalf("ListUsers() lỗi = %v", err)
	}
	if len(users) != 3 || users[0].Username != "an_user" || users[1].Username != "boss" || users[2].Username != "khoa" {
		t.Errorf("ListUsers() = %+v; mong muốn [an_user, boss, khoa]", users)
	}

	// Dọn phiên hết hạn trực tiếp
	if _, err := svc.CleanupExpiredSessions(ctx); err != nil {
		t.Fatalf("CleanupExpiredSessions() lỗi = %v", err)
	}
}

func TestAuth_SessionCacheHitExpiryAndInstantEviction(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	svc, db, _ := setupTestAuth(t, &now, false)

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := svc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("seed admin lỗi = %v", err)
	}
	if _, err := svc.CreateUser(ctx, admin, "lan", "LanPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(lan) lỗi = %v", err)
	}

	// 1. Login tự nạp bộ đệm phiên: xóa trực tiếp bản ghi trong DB vẫn hit cache trong vòng 15s
	tok, _, err := svc.Login(ctx, "127.0.0.1", "lan", "LanPass123")
	if err != nil {
		t.Fatalf("Login(lan) lỗi = %v", err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, HashToken(tok)); err != nil {
		t.Fatalf("DELETE sessions trực tiếp lỗi = %v", err)
	}
	got, err := svc.Authenticate(ctx, tok)
	if err != nil || got.Username != "lan" || got.Role != model.RoleMember {
		t.Fatalf("Authenticate() trong cửa sổ cache phải hit RAM: user=%+v err=%v", got, err)
	}

	// 2. Sau khi hết TTL cache (15s), Authenticate buộc đọc lại DB và trả ErrUnauthenticated
	now = now.Add(DefaultSessionCacheTTL)
	if _, err := svc.Authenticate(ctx, tok); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Authenticate() sau khi hết TTL cache lỗi = %v; mong muốn %v", err, ErrUnauthenticated)
	}

	// 3. Mọi thao tác đổi quyền / khóa / đăng xuất đều xóa cache NGAY LẬP TỨC (0s)
	tok2, _, err := svc.Login(ctx, "127.0.0.1", "lan", "LanPass123")
	if err != nil {
		t.Fatalf("Login(lan) lần 2 lỗi = %v", err)
	}
	if err := svc.UpdateUserRole(ctx, admin, "lan", model.RoleViewer); err != nil {
		t.Fatalf("UpdateUserRole() lỗi = %v", err)
	}
	gotAfterRole, err := svc.Authenticate(ctx, tok2)
	if err != nil || gotAfterRole.Role != model.RoleViewer {
		t.Fatalf("Authenticate() sau UpdateUserRole phải thấy role mới ngay: user=%+v err=%v", gotAfterRole, err)
	}

	if err := svc.SetUserDisabled(ctx, admin, "lan", true); err != nil {
		t.Fatalf("SetUserDisabled(true) lỗi = %v", err)
	}
	if _, err := svc.Authenticate(ctx, tok2); !errors.Is(err, ErrUnauthenticated) {
		t.Errorf("Authenticate() sau SetUserDisabled phải bị chặn ngay, lỗi = %v", err)
	}
}
