package web

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"todo-app/internal/auth"
	"todo-app/internal/config"
	"todo-app/internal/model"
	"todo-app/internal/service"
	"todo-app/internal/storage"
)

type testWebEnv struct {
	server  *Server
	authSvc *auth.Service
	taskSvc *service.TaskService
	admin   model.User
}

func setupTestWebEnv(t *testing.T, exportFn ExportHandler) *testWebEnv {
	t.Helper()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "web.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	fixedNow := func() time.Time {
		return time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	}

	store := storage.NewSQLiteStorage(db)
	taskSvc := service.NewTaskService(store, fixedNow, nil)
	authSvc := auth.NewService(db, auth.Options{
		Now: fixedNow,
		Limiter: auth.NewLoginLimiter(auth.LimiterConfig{
			IPMaxAttempts:   100,
			UserMaxFailures: 20,
			Now:             fixedNow,
		}),
	})

	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := authSvc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}

	srv, err := NewServer(Options{
		TaskService:   taskSvc,
		AuthService:   authSvc,
		ExportHandler: exportFn,
	})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}

	return &testWebEnv{
		server:  srv,
		authSvc: authSvc,
		taskSvc: taskSvc,
		admin:   admin,
	}
}

func doFormPost(h http.Handler, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "http://example.com"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", "http://example.com")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func doGet(h http.Handler, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func loginViaHTTP(t *testing.T, h http.Handler, username, password string) *http.Cookie {
	t.Helper()
	rec := doFormPost(h, "/login", url.Values{
		"username": {username},
		"password": {password},
	}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/tasks" {
		t.Fatalf("login(%s) thất bại: status=%d location=%q", username, rec.Code, rec.Header().Get("Location"))
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	t.Fatalf("login(%s) không trả về cookie %s", username, auth.SessionCookieName)
	return nil
}

func TestWeb_StaticCSSAndUnauthenticatedRedirect(t *testing.T) {
	env := setupTestWebEnv(t, nil)

	recCSS := doGet(env.server, "/static/style.css", nil)
	if recCSS.Code != http.StatusOK || !strings.Contains(recCSS.Body.String(), "--primary:") {
		t.Errorf("GET /static/style.css status=%d", recCSS.Code)
	}

	recRoot := doGet(env.server, "/", nil)
	if recRoot.Code != http.StatusSeeOther || recRoot.Header().Get("Location") != "/tasks" {
		t.Errorf("GET / = (%d, %q); mong muốn (303, /tasks)", recRoot.Code, recRoot.Header().Get("Location"))
	}

	// Chưa đăng nhập truy cập /tasks bị chuyển hướng về /login
	recTasks := doGet(env.server, "/tasks", nil)
	if recTasks.Code != http.StatusSeeOther || recTasks.Header().Get("Location") != "/login" {
		t.Errorf("GET /tasks khi chưa đăng nhập = (%d, %q); mong muốn (303, /login)", recTasks.Code, recTasks.Header().Get("Location"))
	}

	recLogin := doGet(env.server, "/login", nil)
	if recLogin.Code != http.StatusOK || !strings.Contains(recLogin.Body.String(), "Đăng nhập") {
		t.Errorf("GET /login status=%d", recLogin.Code)
	}
}

func TestWeb_LoginLogoutAndInvalidCredentials(t *testing.T) {
	env := setupTestWebEnv(t, nil)

	// Sai mật khẩu -> 401
	recBad := doFormPost(env.server, "/login", url.Values{
		"username": {"boss"},
		"password": {"WrongPassword"},
	}, nil)
	if recBad.Code != http.StatusUnauthorized {
		t.Errorf("POST /login sai MK status = %d; mong muốn 401", recBad.Code)
	}

	// Đúng mật khẩu -> 303 + set cookie
	cookie := loginViaHTTP(t, env.server, "boss", "BossPass123")
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("cookie đăng nhập thiếu cờ bảo mật: %+v", cookie)
	}

	// Đã đăng nhập vào lại /login -> 303 sang /tasks
	recLoginAgain := doGet(env.server, "/login", cookie)
	if recLoginAgain.Code != http.StatusSeeOther || recLoginAgain.Header().Get("Location") != "/tasks" {
		t.Errorf("GET /login khi đã đăng nhập = (%d, %q)", recLoginAgain.Code, recLoginAgain.Header().Get("Location"))
	}

	// Đăng xuất bằng POST -> PRG 303 + xóa cookie + vô hiệu hóa phiên cũ
	recLogout := doFormPost(env.server, "/logout", nil, cookie)
	if recLogout.Code != http.StatusSeeOther || recLogout.Header().Get("Location") != "/login?msg=logged_out" {
		t.Errorf("POST /logout = (%d, %q); mong muốn (303, /login?msg=logged_out)", recLogout.Code, recLogout.Header().Get("Location"))
	}

	recAfterLogout := doGet(env.server, "/tasks", cookie)
	if recAfterLogout.Code != http.StatusSeeOther || recAfterLogout.Header().Get("Location") != "/login" {
		t.Errorf("GET /tasks bằng cookie đã logout = (%d, %q); mong muốn (303, /login)", recAfterLogout.Code, recAfterLogout.Header().Get("Location"))
	}

	// POST /logout với cookie đã hết hạn vẫn xóa cookie trên trình duyệt (MaxAge == -1)
	recExpiredLogout := doFormPost(env.server, "/logout", nil, &http.Cookie{Name: auth.SessionCookieName, Value: "expired-token"})
	if recExpiredLogout.Code != http.StatusSeeOther || recExpiredLogout.Header().Get("Location") != "/login?msg=logged_out" {
		t.Errorf("POST /logout với cookie hết hạn = (%d, %q)", recExpiredLogout.Code, recExpiredLogout.Header().Get("Location"))
	}
	var cleared bool
	for _, c := range recExpiredLogout.Result().Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge == -1 {
			cleared = true
		}
	}
	if !cleared {
		t.Error("POST /logout với cookie hết hạn phải trả Set-Cookie MaxAge=-1 để xóa cookie trình duyệt")
	}
}

func TestWeb_TaskCRUD_PRG303_Conflict409_AndNotFound404(t *testing.T) {
	env := setupTestWebEnv(t, nil)
	cookie := loginViaHTTP(t, env.server, "boss", "BossPass123")

	// 1. Mở trang thêm mới
	if rec := doGet(env.server, "/tasks/new", cookie); rec.Code != http.StatusOK {
		t.Fatalf("GET /tasks/new status = %d; mong muốn 200", rec.Code)
	}

	// 2. Thêm thiếu Summary -> 400 Bad Request
	recInvalid := doFormPost(env.server, "/tasks", url.Values{
		"summary": {"   "},
		"status":  {"New"},
	}, cookie)
	if recInvalid.Code != http.StatusBadRequest {
		t.Errorf("POST /tasks thiếu Summary status = %d; mong muốn 400", recInvalid.Code)
	}

	// 3. Thêm hợp lệ -> PRG 303 See Other
	recCreate := doFormPost(env.server, "/tasks", url.Values{
		"date":    {"2026-12-30"},
		"module":  {"Quản Lý Web"},
		"summary": {"Xây dựng giao diện HTML"},
		"detail":  {"Chi tiết công việc tiếng Việt có dấu rất dài để kiểm tra việc cắt rune"},
		"status":  {"In Progress"},
		"pic":     {"Khoa"},
	}, cookie)
	if recCreate.Code != http.StatusSeeOther || recCreate.Header().Get("Location") != "/tasks?msg=created" {
		t.Fatalf("POST /tasks = (%d, %q); mong muốn (303, /tasks?msg=created)", recCreate.Code, recCreate.Header().Get("Location"))
	}

	// 4. Xem danh sách + lọc tiếng Việt có dấu
	recList := doGet(env.server, "/tasks?msg=created&module=qu%E1%BA%A3n+l%C3%BD", cookie)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /tasks status = %d; mong muốn 200", recList.Code)
	}
	body := recList.Body.String()
	if !strings.Contains(body, "2026.12.30.001") || !strings.Contains(body, "Đã thêm công việc mới thành công.") {
		t.Errorf("danh sách thiếu task hoặc thông báo flash")
	}

	// Lọc sai định dạng ngày -> 400
	if rec := doGet(env.server, "/tasks?date=30-12-2026", cookie); rec.Code != http.StatusBadRequest {
		t.Errorf("GET /tasks?date=30-12-2026 status = %d; mong muốn 400", rec.Code)
	}

	// 5. Xem chi tiết & 404 khi không tồn tại
	if rec := doGet(env.server, "/tasks/2026.12.30.001", cookie); rec.Code != http.StatusOK {
		t.Errorf("GET /tasks/2026.12.30.001 status = %d; mong muốn 200", rec.Code)
	}
	if rec := doGet(env.server, "/tasks/2026.12.30.999", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("GET /tasks/2026.12.30.999 status = %d; mong muốn 404", rec.Code)
	}

	// 6. Sửa hợp lệ (version=1 -> PRG 303), sau đó gửi lại version=1 cũ -> 409 Conflict!
	recEditPage := doGet(env.server, "/tasks/2026.12.30.001/edit", cookie)
	if recEditPage.Code != http.StatusOK || !strings.Contains(recEditPage.Body.String(), `name="version" value="1"`) {
		t.Fatalf("GET /tasks/.../edit thiếu version=1: status=%d", recEditPage.Code)
	}

	recUpdate1 := doFormPost(env.server, "/tasks/2026.12.30.001/edit", url.Values{
		"version": {"1"},
		"date":    {"2026-12-30"},
		"module":  {"Quản Lý Web"},
		"summary": {"Đã cập nhật lần 1"},
		"status":  {"Done"},
	}, cookie)
	if recUpdate1.Code != http.StatusSeeOther || recUpdate1.Header().Get("Location") != "/tasks/2026.12.30.001?msg=updated" {
		t.Fatalf("POST /tasks/.../edit = (%d, %q); mong muốn (303, /tasks/2026.12.30.001?msg=updated)", recUpdate1.Code, recUpdate1.Header().Get("Location"))
	}

	recConflict := doFormPost(env.server, "/tasks/2026.12.30.001/edit", url.Values{
		"version": {"1"}, // version cũ!
		"date":    {"2026-12-30"},
		"summary": {"Người khác ghi đè"},
		"status":  {"Pending"},
	}, cookie)
	if recConflict.Code != http.StatusConflict {
		t.Errorf("POST /tasks/.../edit với version cũ status = %d; mong muốn 409 Conflict", recConflict.Code)
	}

	// 7. Xác nhận xóa & POST xóa -> PRG 303 -> sau đó GET báo 404
	if rec := doGet(env.server, "/tasks/2026.12.30.001/delete", cookie); rec.Code != http.StatusOK {
		t.Errorf("GET /tasks/.../delete status = %d; mong muốn 200", rec.Code)
	}
	recDel := doFormPost(env.server, "/tasks/2026.12.30.001/delete", nil, cookie)
	if recDel.Code != http.StatusSeeOther || recDel.Header().Get("Location") != "/tasks?msg=deleted" {
		t.Errorf("POST /tasks/.../delete = (%d, %q); mong muốn (303, /tasks?msg=deleted)", recDel.Code, recDel.Header().Get("Location"))
	}
	if rec := doGet(env.server, "/tasks/2026.12.30.001", cookie); rec.Code != http.StatusNotFound {
		t.Errorf("GET sau khi xóa status = %d; mong muốn 404", rec.Code)
	}
}

func TestWeb_ThreeRolesAdminManagementAndCSRF(t *testing.T) {
	ctx := context.Background()
	env := setupTestWebEnv(t, nil)

	if _, err := env.authSvc.CreateUser(ctx, env.admin, "khoa", "KhoaPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(khoa) lỗi = %v", err)
	}
	if _, err := env.authSvc.CreateUser(ctx, env.admin, "lan", "LanPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(lan) lỗi = %v", err)
	}
	if _, err := env.authSvc.CreateUser(ctx, env.admin, "xem", "XemPass123", model.RoleViewer); err != nil {
		t.Fatalf("CreateUser(xem) lỗi = %v", err)
	}

	adminCookie := loginViaHTTP(t, env.server, "boss", "BossPass123")
	khoaCookie := loginViaHTTP(t, env.server, "khoa", "KhoaPass123")
	lanCookie := loginViaHTTP(t, env.server, "lan", "LanPass123")
	viewerCookie := loginViaHTTP(t, env.server, "xem", "XemPass123")

	// khoa (member) thêm việc mới -> 303
	recAdd := doFormPost(env.server, "/tasks", url.Values{
		"date":    {"2026-12-30"},
		"summary": {"Việc của khoa"},
		"status":  {"New"},
	}, khoaCookie)
	if recAdd.Code != http.StatusSeeOther {
		t.Fatalf("member thêm việc status = %d; mong muốn 303", recAdd.Code)
	}

	// viewer xem danh sách & chi tiết được (200), nhưng mọi thao tác thêm/sửa/xóa/quản lý user đều bị chặn 403
	if rec := doGet(env.server, "/tasks", viewerCookie); rec.Code != http.StatusOK {
		t.Errorf("viewer GET /tasks = %d; mong muốn 200", rec.Code)
	}
	if rec := doGet(env.server, "/tasks/2026.12.30.001", viewerCookie); rec.Code != http.StatusOK {
		t.Errorf("viewer GET /tasks/{id} = %d; mong muốn 200", rec.Code)
	}
	for _, tc := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"viewer GET /tasks/new", doGet(env.server, "/tasks/new", viewerCookie)},
		{"viewer POST /tasks", doFormPost(env.server, "/tasks", url.Values{"summary": {"X"}}, viewerCookie)},
		{"viewer GET /tasks/{id}/edit", doGet(env.server, "/tasks/2026.12.30.001/edit", viewerCookie)},
		{"viewer POST /tasks/{id}/edit", doFormPost(env.server, "/tasks/2026.12.30.001/edit", url.Values{"version": {"1"}, "date": {"2026-12-30"}, "summary": {"X"}, "status": {"New"}}, viewerCookie)},
		{"viewer GET /tasks/{id}/delete", doGet(env.server, "/tasks/2026.12.30.001/delete", viewerCookie)},
		{"viewer POST /tasks/{id}/delete", doFormPost(env.server, "/tasks/2026.12.30.001/delete", nil, viewerCookie)},
		{"viewer GET /admin/users", doGet(env.server, "/admin/users", viewerCookie)},
	} {
		if tc.rec.Code != http.StatusForbidden {
			t.Errorf("%s status = %d; mong muốn 403", tc.name, tc.rec.Code)
		}
	}

	// lan (member khác) không được sửa/xóa việc của khoa và không được vào trang admin
	if rec := doGet(env.server, "/tasks/2026.12.30.001/edit", lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member khác GET edit status = %d; mong muốn 403", rec.Code)
	}
	if rec := doFormPost(env.server, "/tasks/2026.12.30.001/delete", nil, lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member khác POST delete status = %d; mong muốn 403", rec.Code)
	}
	if rec := doGet(env.server, "/admin/users", lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member GET /admin/users status = %d; mong muốn 403", rec.Code)
	}

	// admin sửa được việc của khoa -> PRG 303
	recAdminEdit := doFormPost(env.server, "/tasks/2026.12.30.001/edit", url.Values{
		"version": {"1"},
		"date":    {"2026-12-30"},
		"summary": {"Admin sửa hộ khoa"},
		"status":  {"In Progress"},
	}, adminCookie)
	if recAdminEdit.Code != http.StatusSeeOther {
		t.Errorf("admin sửa việc người khác status = %d; mong muốn 303", recAdminEdit.Code)
	}

	// Admin quản lý người dùng: xem danh sách, tạo user, đổi quyền, khóa/mở, đặt lại mật khẩu, chặn khóa admin cuối
	if rec := doGet(env.server, "/admin/users", adminCookie); rec.Code != http.StatusOK {
		t.Fatalf("admin GET /admin/users status = %d; mong muốn 200", rec.Code)
	}
	if rec := doFormPost(env.server, "/admin/users", url.Values{
		"username": {"newbie"},
		"password": {"NewbiePass1"},
		"role":     {"viewer"},
	}, adminCookie); rec.Code != http.StatusSeeOther {
		t.Errorf("admin POST /admin/users status = %d; mong muốn 303", rec.Code)
	}
	if rec := doFormPost(env.server, "/admin/users/newbie/role", url.Values{"role": {"member"}}, adminCookie); rec.Code != http.StatusSeeOther {
		t.Errorf("admin đổi quyền status = %d; mong muốn 303", rec.Code)
	}
	if rec := doFormPost(env.server, "/admin/users/newbie/status", url.Values{"disabled": {"true"}}, adminCookie); rec.Code != http.StatusSeeOther {
		t.Errorf("admin khóa user status = %d; mong muốn 303", rec.Code)
	}
	if rec := doFormPost(env.server, "/admin/users/newbie/reset-password", url.Values{"new_password": {"ResetPass123"}}, adminCookie); rec.Code != http.StatusSeeOther {
		t.Errorf("admin reset mật khẩu status = %d; mong muốn 303", rec.Code)
	}
	// Chặn khóa admin cuối cùng -> 409 Conflict
	if rec := doFormPost(env.server, "/admin/users/boss/status", url.Values{"disabled": {"true"}}, adminCookie); rec.Code != http.StatusConflict {
		t.Errorf("admin tự khóa admin cuối cùng status = %d; mong muốn 409", rec.Code)
	}

	// CSRF: POST chéo nguồn dù có cookie admin hợp lệ vẫn phải bị chặn 403
	csrfReq := httptest.NewRequest(http.MethodPost, "http://example.com/tasks/2026.12.30.001/delete", nil)
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.AddCookie(adminCookie)
	recCSRF := httptest.NewRecorder()
	env.server.ServeHTTP(recCSRF, csrfReq)
	if recCSRF.Code != http.StatusForbidden {
		t.Errorf("CSRF cross-site POST status = %d; mong muốn 403", recCSRF.Code)
	}
}

func TestWeb_ChangePasswordAndExportHook(t *testing.T) {
	ctx := context.Background()
	var exportedCount int
	exportHook := func(w http.ResponseWriter, _ *http.Request, tasks []model.Task) {
		exportedCount = len(tasks)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("xlsx-ok"))
	}

	env := setupTestWebEnv(t, exportHook)
	if _, err := env.authSvc.CreateUser(ctx, env.admin, "xem", "OldPass123", model.RoleViewer); err != nil {
		t.Fatalf("CreateUser() lỗi = %v", err)
	}
	if _, err := env.taskSvc.Add(ctx, env.admin, model.Task{
		Date:    "2026-12-30",
		Module:  "Auth",
		Summary: "Việc xuất Excel",
	}); err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}

	viewerCookie := loginViaHTTP(t, env.server, "xem", "OldPass123")

	// Kiểm tra hook ExportHandler nhận đúng kết quả lọc
	recExport := doGet(env.server, "/tasks/export?module=auth", viewerCookie)
	if recExport.Code != http.StatusOK || recExport.Body.String() != "xlsx-ok" || exportedCount != 1 {
		t.Errorf("GET /tasks/export = (%d, %q, count=%d)", recExport.Code, recExport.Body.String(), exportedCount)
	}

	// Kiểm tra mã flash lạ không bị in vào HTML (chống content spoofing)
	recSpoof := doGet(env.server, "/tasks?msg=PhishingMessage123", viewerCookie)
	if strings.Contains(recSpoof.Body.String(), "PhishingMessage123") {
		t.Error("mã msg lạ trên URL không được phép hiển thị trong HTML")
	}

	// Viewer tự đổi mật khẩu: sai MK cũ -> 400; đúng -> 303 + hủy phiên cũ
	if rec := doGet(env.server, "/account/password", viewerCookie); rec.Code != http.StatusOK {
		t.Errorf("GET /account/password status = %d; mong muốn 200", rec.Code)
	}
	recBadPass := doFormPost(env.server, "/account/password", url.Values{
		"current_password": {"WrongOldPass"},
		"new_password":     {"NewPass456"},
	}, viewerCookie)
	if recBadPass.Code != http.StatusBadRequest {
		t.Errorf("POST /account/password sai MK cũ status = %d; mong muốn 400", recBadPass.Code)
	}

	recOKPass := doFormPost(env.server, "/account/password", url.Values{
		"current_password": {"OldPass123"},
		"new_password":     {"NewPass456"},
	}, viewerCookie)
	if recOKPass.Code != http.StatusSeeOther || recOKPass.Header().Get("Location") != "/login?msg=password_changed" {
		t.Errorf("POST /account/password hợp lệ = (%d, %q)", recOKPass.Code, recOKPass.Header().Get("Location"))
	}

	// Cookie cũ lập tức bị đá về /login
	recOldCookie := doGet(env.server, "/tasks", viewerCookie)
	if recOldCookie.Code != http.StatusSeeOther || recOldCookie.Header().Get("Location") != "/login" {
		t.Errorf("cookie cũ sau đổi MK vẫn truy cập được: (%d, %q)", recOldCookie.Code, recOldCookie.Header().Get("Location"))
	}
}

func TestWeb_DefaultXLSXExportEndToEnd(t *testing.T) {
	ctx := context.Background()
	env := setupTestWebEnv(t, nil) // dùng mặc định export.NewHTTPHandler
	adminCookie := loginViaHTTP(t, env.server, "boss", "BossPass123")

	// Khi chưa có công việc nào: nút Xuất Excel bị disable và GET /tasks/export trả 400 (không tải file rỗng)
	recEmptyList := doGet(env.server, "/tasks", adminCookie)
	if !strings.Contains(recEmptyList.Body.String(), `disabled title="Chưa có công việc để xuất"`) {
		t.Errorf("nút Xuất Excel phải bị vô hiệu hóa khi danh sách rỗng")
	}
	recEmptyExport := doGet(env.server, "/tasks/export", adminCookie)
	if recEmptyExport.Code != http.StatusBadRequest {
		t.Errorf("GET /tasks/export khi 0 công việc status = %d; mong muốn 400", recEmptyExport.Code)
	}

	if _, err := env.taskSvc.Add(ctx, env.admin, model.Task{
		Date:    "2026-12-30",
		Module:  "Quản Lý",
		Summary: "Xuất báo cáo cuối năm",
	}); err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}

	rec := doGet(env.server, "/tasks/export?module=qu%E1%BA%A3n+l%C3%BD", adminCookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /tasks/export status = %d; mong muốn 200", rec.Code)
	}
	disp := rec.Header().Get("Content-Disposition")
	if !strings.HasPrefix(disp, `attachment; filename="tasks_`) || !strings.HasSuffix(disp, `.xlsx"`) {
		t.Errorf("Content-Disposition không đúng chuẩn: %q", disp)
	}
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatalf("response /tasks/export không phải tệp .xlsx hợp lệ: %v", err)
	}
	if len(zr.File) != 5 {
		t.Errorf("số file trong .xlsx = %d; mong muốn 5", len(zr.File))
	}
}
