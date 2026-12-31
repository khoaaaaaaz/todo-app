package web

import (
	"archive/zip"
	"bytes"
	"context"
	"mime/multipart"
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

func doGet(h http.Handler, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "http://example.com"+path, nil)
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(c)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func findCookie(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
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

	// AUTH-03: sai mật khẩu và sai username phải trả cùng mã 401 và cùng thông báo (không lộ tài khoản tồn tại)
	recBadPass := doFormPost(env.server, "/login", url.Values{
		"username": {"boss"},
		"password": {"WrongPassword"},
	}, nil)
	recBadUser := doFormPost(env.server, "/login", url.Values{
		"username": {"khong_ton_tai"},
		"password": {"WrongPassword"},
	}, nil)
	if recBadPass.Code != http.StatusUnauthorized || recBadUser.Code != http.StatusUnauthorized {
		t.Errorf("status sai MK/sai user = (%d, %d); mong muốn cùng 401", recBadPass.Code, recBadUser.Code)
	}
	if !strings.Contains(recBadPass.Body.String(), auth.ErrInvalidCredentials.Error()) ||
		!strings.Contains(recBadUser.Body.String(), auth.ErrInvalidCredentials.Error()) {
		t.Errorf("sai MK và sai username phải hiển thị cùng thông báo %q", auth.ErrInvalidCredentials.Error())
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

	// Đăng xuất bằng POST -> PRG 303 về /login sạch + gắn cookie todo_flash + vô hiệu hóa phiên cũ
	recLogout := doFormPost(env.server, "/logout", nil, cookie)
	if recLogout.Code != http.StatusSeeOther || recLogout.Header().Get("Location") != "/login" {
		t.Errorf("POST /logout = (%d, %q); mong muốn (303, /login)", recLogout.Code, recLogout.Header().Get("Location"))
	}
	if fc := findCookie(recLogout, flashCookieName); fc == nil || fc.Value != "logged_out" || !fc.HttpOnly {
		t.Errorf("POST /logout phải gắn cookie flash logged_out (HttpOnly), nhận: %+v", fc)
	}

	recAfterLogout := doGet(env.server, "/tasks", cookie)
	if recAfterLogout.Code != http.StatusSeeOther || recAfterLogout.Header().Get("Location") != "/login" {
		t.Errorf("GET /tasks bằng cookie đã logout = (%d, %q); mong muốn (303, /login)", recAfterLogout.Code, recAfterLogout.Header().Get("Location"))
	}

	// POST /logout với cookie đã hết hạn vẫn xóa cookie trên trình duyệt (MaxAge == -1)
	recExpiredLogout := doFormPost(env.server, "/logout", nil, &http.Cookie{Name: auth.SessionCookieName, Value: "expired-token"})
	if recExpiredLogout.Code != http.StatusSeeOther || recExpiredLogout.Header().Get("Location") != "/login" {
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

	// 3. Thêm hợp lệ (gồm Người yêu cầu & Phòng ban) -> PRG 303 See Other về /tasks sạch + cookie flash 1 lần
	recCreate := doFormPost(env.server, "/tasks", url.Values{
		"date":       {"2026-12-30"},
		"requester":  {"Nguyễn Thị Hằng"},
		"department": {"Phòng Kế Toán"},
		"module":     {"Quản Lý Web"},
		"summary":    {"Xây dựng giao diện HTML"},
		"detail":     {"Chi tiết công việc tiếng Việt có dấu rất dài để kiểm tra việc cắt rune"},
		"status":     {"In Progress"},
		"pic":        {"Khoa"},
	}, cookie)
	if recCreate.Code != http.StatusSeeOther || recCreate.Header().Get("Location") != "/tasks" {
		t.Fatalf("POST /tasks = (%d, %q); mong muốn (303, /tasks)", recCreate.Code, recCreate.Header().Get("Location"))
	}
	createFlash := findCookie(recCreate, flashCookieName)
	if createFlash == nil || createFlash.Value != "created" {
		t.Fatalf("POST /tasks phải gắn cookie flash created, nhận: %+v", createFlash)
	}

	// 4. Người vừa tạo tải /tasks kèm bộ lọc tiếng Việt (module, requester, department) + flash cookie -> thấy thông báo ĐÚNG 1 LẦN
	recList := doGet(env.server, "/tasks?module="+url.QueryEscape("quản lý")+"&requester="+url.QueryEscape("hằng")+"&department="+url.QueryEscape("kế toán"), cookie, createFlash)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /tasks status = %d; mong muốn 200", recList.Code)
	}
	body := recList.Body.String()
	if !strings.Contains(body, "2026.12.30.001") || !strings.Contains(body, "Nguyễn Thị Hằng") || !strings.Contains(body, "Phòng Kế Toán") || !strings.Contains(body, "Đã thêm công việc mới thành công.") {
		t.Errorf("danh sách thiếu task, Người yêu cầu, Phòng ban hoặc thông báo flash")
	}
	if clearedFlash := findCookie(recList, flashCookieName); clearedFlash == nil || clearedFlash.MaxAge != -1 {
		t.Errorf("cookie flash phải bị xóa ngay sau khi hiển thị 1 lần, nhận: %+v", clearedFlash)
	}

	// Bấm F5 (hoặc người khác tải /tasks không có flash cookie) -> KHÔNG thấy lại thông báo
	recReload := doGet(env.server, "/tasks", cookie)
	if strings.Contains(recReload.Body.String(), "Đã thêm công việc mới thành công.") {
		t.Errorf("F5 hoặc người khác tải lại /tasks không được hiển thị thông báo của thao tác trước")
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
		"version":    {"1"},
		"date":       {"2026-12-30"},
		"requester":  {"Trần Văn Nam"},
		"department": {"Phòng Nhân Sự"},
		"module":     {"Quản Lý Web"},
		"summary":    {"Đã cập nhật lần 1"},
		"status":     {"Done"},
	}, cookie)
	if recUpdate1.Code != http.StatusSeeOther || recUpdate1.Header().Get("Location") != "/tasks/2026.12.30.001" {
		t.Fatalf("POST /tasks/.../edit = (%d, %q); mong muốn (303, /tasks/2026.12.30.001)", recUpdate1.Code, recUpdate1.Header().Get("Location"))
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
	// Xác nhận bản ghi không bị ghi đè sau khi trả 409 (TASK-11) và giữ đúng Requester/Department vừa cập nhật
	afterConflict := doGet(env.server, "/tasks/2026.12.30.001", cookie)
	if !strings.Contains(afterConflict.Body.String(), "Đã cập nhật lần 1") || !strings.Contains(afterConflict.Body.String(), "Trần Văn Nam") || !strings.Contains(afterConflict.Body.String(), "Phòng Nhân Sự") || strings.Contains(afterConflict.Body.String(), "Người khác ghi đè") {
		t.Errorf("dữ liệu bị ghi đè hoặc thiếu Người yêu cầu/Phòng ban sau 409 Conflict")
	}

	// 7. Xác nhận xóa & POST xóa -> PRG 303 -> sau đó GET báo 404
	if rec := doGet(env.server, "/tasks/2026.12.30.001/delete", cookie); rec.Code != http.StatusOK {
		t.Errorf("GET /tasks/.../delete status = %d; mong muốn 200", rec.Code)
	}
	recDel := doFormPost(env.server, "/tasks/2026.12.30.001/delete", nil, cookie)
	if recDel.Code != http.StatusSeeOther || recDel.Header().Get("Location") != "/tasks" {
		t.Errorf("POST /tasks/.../delete = (%d, %q); mong muốn (303, /tasks)", recDel.Code, recDel.Header().Get("Location"))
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

	// khoa (member) thêm, sửa, xóa việc của chính mình (ROLE-03)
	recAddOwn := doFormPost(env.server, "/tasks", url.Values{
		"date":    {"2026-12-30"},
		"summary": {"Việc riêng của khoa"},
		"status":  {"New"},
	}, khoaCookie)
	if recAddOwn.Code != http.StatusSeeOther {
		t.Fatalf("member thêm việc 1 status = %d; mong muốn 303", recAddOwn.Code)
	}
	recEditOwn := doFormPost(env.server, "/tasks/2026.12.30.001/edit", url.Values{
		"version": {"1"},
		"date":    {"2026-12-30"},
		"summary": {"Khoa tự sửa việc của mình"},
		"status":  {"In Progress"},
	}, khoaCookie)
	if recEditOwn.Code != http.StatusSeeOther {
		t.Fatalf("member tự sửa việc mình tạo status = %d; mong muốn 303", recEditOwn.Code)
	}
	recDelOwn := doFormPost(env.server, "/tasks/2026.12.30.001/delete", nil, khoaCookie)
	if recDelOwn.Code != http.StatusSeeOther {
		t.Fatalf("member tự xóa việc mình tạo status = %d; mong muốn 303", recDelOwn.Code)
	}

	// khoa thêm việc thứ 2 (.002) để test phân quyền viewer, member khác và admin
	recAdd := doFormPost(env.server, "/tasks", url.Values{
		"date":    {"2026-12-30"},
		"summary": {"Việc của khoa"},
		"status":  {"New"},
	}, khoaCookie)
	if recAdd.Code != http.StatusSeeOther {
		t.Fatalf("member thêm việc status = %d; mong muốn 303", recAdd.Code)
	}

	// viewer xem danh sách & chi tiết được (200), nhưng mọi thao tác thêm/sửa/xóa/quản lý user đều bị chặn 403 (ROLE-02)
	if rec := doGet(env.server, "/tasks", viewerCookie); rec.Code != http.StatusOK {
		t.Errorf("viewer GET /tasks = %d; mong muốn 200", rec.Code)
	}
	if rec := doGet(env.server, "/tasks/2026.12.30.002", viewerCookie); rec.Code != http.StatusOK {
		t.Errorf("viewer GET /tasks/{id} = %d; mong muốn 200", rec.Code)
	}
	for _, tc := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"viewer GET /tasks/new", doGet(env.server, "/tasks/new", viewerCookie)},
		{"viewer POST /tasks", doFormPost(env.server, "/tasks", url.Values{"summary": {"X"}}, viewerCookie)},
		{"viewer GET /tasks/{id}/edit", doGet(env.server, "/tasks/2026.12.30.002/edit", viewerCookie)},
		{"viewer POST /tasks/{id}/edit", doFormPost(env.server, "/tasks/2026.12.30.002/edit", url.Values{"version": {"1"}, "date": {"2026-12-30"}, "summary": {"X"}, "status": {"New"}}, viewerCookie)},
		{"viewer GET /tasks/{id}/delete", doGet(env.server, "/tasks/2026.12.30.002/delete", viewerCookie)},
		{"viewer POST /tasks/{id}/delete", doFormPost(env.server, "/tasks/2026.12.30.002/delete", nil, viewerCookie)},
		{"viewer GET /admin/users", doGet(env.server, "/admin/users", viewerCookie)},
	} {
		if tc.rec.Code != http.StatusForbidden {
			t.Errorf("%s status = %d; mong muốn 403", tc.name, tc.rec.Code)
		}
	}

	// lan (member khác) không được sửa/xóa việc của khoa và không được vào trang admin (ROLE-04)
	if rec := doGet(env.server, "/tasks/2026.12.30.002/edit", lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member khác GET edit status = %d; mong muốn 403", rec.Code)
	}
	if rec := doFormPost(env.server, "/tasks/2026.12.30.002/edit", url.Values{"version": {"1"}, "date": {"2026-12-30"}, "summary": {"Lan sửa trộm"}, "status": {"Done"}}, lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member khác POST edit status = %d; mong muốn 403", rec.Code)
	}
	if rec := doFormPost(env.server, "/tasks/2026.12.30.002/delete", nil, lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member khác POST delete status = %d; mong muốn 403", rec.Code)
	}
	if rec := doGet(env.server, "/admin/users", lanCookie); rec.Code != http.StatusForbidden {
		t.Errorf("member GET /admin/users status = %d; mong muốn 403", rec.Code)
	}
	// Xác nhận dữ liệu không bị thay đổi sau các request 403 của viewer & lan
	recCheckIntact := doGet(env.server, "/tasks/2026.12.30.002", khoaCookie)
	if recCheckIntact.Code != http.StatusOK || !strings.Contains(recCheckIntact.Body.String(), "Việc của khoa") {
		t.Errorf("dữ liệu việc .002 bị thay đổi dù các yêu cầu trái phép đã trả 403")
	}

	// admin sửa và xóa được việc của người khác (ROLE-05)
	recAdminEdit := doFormPost(env.server, "/tasks/2026.12.30.002/edit", url.Values{
		"version": {"1"},
		"date":    {"2026-12-30"},
		"summary": {"Admin sửa hộ khoa"},
		"status":  {"In Progress"},
	}, adminCookie)
	if recAdminEdit.Code != http.StatusSeeOther {
		t.Errorf("admin sửa việc người khác status = %d; mong muốn 303", recAdminEdit.Code)
	}

	// CSRF: POST chéo nguồn dù có cookie admin hợp lệ vẫn phải bị chặn 403 (WEB-01)
	csrfReq := httptest.NewRequest(http.MethodPost, "http://example.com/tasks/2026.12.30.002/delete", nil)
	csrfReq.Header.Set("Sec-Fetch-Site", "cross-site")
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfReq.AddCookie(adminCookie)
	recCSRF := httptest.NewRecorder()
	env.server.ServeHTTP(recCSRF, csrfReq)
	if recCSRF.Code != http.StatusForbidden {
		t.Errorf("CSRF cross-site POST status = %d; mong muốn 403", recCSRF.Code)
	}

	// Admin xóa việc của khoa hợp lệ (cùng nguồn) -> 303 rồi 404
	recAdminDel := doFormPost(env.server, "/tasks/2026.12.30.002/delete", nil, adminCookie)
	if recAdminDel.Code != http.StatusSeeOther {
		t.Errorf("admin xóa việc người khác status = %d; mong muốn 303", recAdminDel.Code)
	}
	if rec := doGet(env.server, "/tasks/2026.12.30.002", adminCookie); rec.Code != http.StatusNotFound {
		t.Errorf("việc sau khi admin xóa phải trả 404, nhận %d", rec.Code)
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

	// Kiểm tra mã flash lạ (từ URL hoặc cookie giả) không bị in vào HTML (chống content spoofing)
	recSpoof := doGet(env.server, "/tasks?msg=PhishingMessage123", viewerCookie, &http.Cookie{Name: flashCookieName, Value: "PhishingCookie456"})
	if strings.Contains(recSpoof.Body.String(), "PhishingMessage123") || strings.Contains(recSpoof.Body.String(), "PhishingCookie456") {
		t.Error("mã flash lạ không được phép hiển thị trong HTML")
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
	if recOKPass.Code != http.StatusSeeOther || recOKPass.Header().Get("Location") != "/login" {
		t.Errorf("POST /account/password hợp lệ = (%d, %q)", recOKPass.Code, recOKPass.Header().Get("Location"))
	}
	if fc := findCookie(recOKPass, flashCookieName); fc == nil || fc.Value != "password_changed" {
		t.Errorf("POST /account/password phải gắn cookie flash password_changed, nhận: %+v", fc)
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
		Date:       "2026-12-30",
		Requester:  "Lê Minh Tâm",
		Department: "Phòng Tài Chính",
		Module:     "Quản Lý",
		Summary:    "Xuất báo cáo cuối năm",
	}); err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}

	rec := doGet(env.server, "/tasks/export?module="+url.QueryEscape("quản lý")+"&requester="+url.QueryEscape("tâm")+"&department="+url.QueryEscape("tài chính"), adminCookie)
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

	// WEB-03: chuỗi SQLi trong bộ lọc Module trên HTTP không lỗi và không lộ task
	recSQLi := doGet(env.server, "/tasks?module="+url.QueryEscape("' OR 1=1 --"), adminCookie)
	if recSQLi.Code != http.StatusOK || strings.Contains(recSQLi.Body.String(), "Xuất báo cáo cuối năm") {
		t.Errorf("GET /tasks với payload SQLi status=%d không nên hiển thị dữ liệu không khớp", recSQLi.Code)
	}
}

func TestWeb_LoginRateLimitIgnoresSpoofedXFF(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "xff.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	authSvc := auth.NewService(db, auth.Options{
		Limiter: auth.NewLoginLimiter(auth.LimiterConfig{
			IPMaxAttempts:   2,
			IPWindow:        1 * time.Minute,
			UserMaxFailures: 10,
		}),
	})
	srv, err := NewServer(Options{
		TaskService: service.NewTaskService(storage.NewSQLiteStorage(db), nil, nil),
		AuthService: authSvc,
		TrustProxy:  true,
	})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}

	// AUTH-08 / PROD-05: giả lập Render+Cloudflare — kẻ tấn công đổi IP giả ở đầu X-Forwarded-For
	// và Render xoay vòng IP load balancer nội bộ ở cuối X-Forwarded-For, nhưng CF-Connecting-IP cố định -> lần 3 vẫn nhận 429
	const realClientIP = "203.0.113.55"
	lbIPs := []string{"10.226.90.11", "10.226.90.22", "10.226.90.33"}
	for i, spoofed := range []string{"1.1.1.1", "2.2.2.2", "3.3.3.3"} {
		form := url.Values{"username": {"nobody"}, "password": {"wrongpass"}}
		req := httptest.NewRequest(http.MethodPost, "http://example.com/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Origin", "http://example.com")
		req.Header.Set("CF-Connecting-IP", realClientIP)
		req.Header.Set("X-Forwarded-For", spoofed+", "+realClientIP+", 172.71.195.123, "+lbIPs[i])
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)

		if i < 2 && rec.Code != http.StatusUnauthorized {
			t.Fatalf("lần %d status = %d; mong muốn 401", i+1, rec.Code)
		}
		if i == 2 && rec.Code != http.StatusTooManyRequests {
			t.Errorf("lần thứ 3 dù đổi X-Forwarded-For giả và LB xoay vòng vẫn phải bị chặn 429, nhận %d", rec.Code)
		}
	}
}

func TestWeb_SSELiveTaskUpdatesAndCleanClose(t *testing.T) {
	ctx := context.Background()
	env := setupTestWebEnv(t, nil)

	if _, err := env.authSvc.CreateUser(ctx, env.admin, "xem", "XemPass123", model.RoleViewer); err != nil {
		t.Fatalf("CreateUser(xem) lỗi = %v", err)
	}
	adminCookie := loginViaHTTP(t, env.server, "boss", "BossPass123")
	viewerCookie := loginViaHTTP(t, env.server, "xem", "XemPass123")

	// Chưa đăng nhập gọi /tasks/events -> 303 về /login
	recUnauth := doGet(env.server, "/tasks/events", nil)
	if recUnauth.Code != http.StatusSeeOther || recUnauth.Header().Get("Location") != "/login" {
		t.Fatalf("GET /tasks/events chưa đăng nhập = (%d, %q)", recUnauth.Code, recUnauth.Header().Get("Location"))
	}

	// Kiểm tra phục vụ /static/app.js thành công
	recJS := doGet(env.server, "/static/app.js", nil)
	if recJS.Code != http.StatusOK || !strings.Contains(recJS.Body.String(), "EventSource") {
		t.Fatalf("GET /static/app.js thất bại: status=%d", recJS.Code)
	}

	// Viewer mở luồng SSE /tasks/events -> khi Admin thêm việc, Viewer lập tức nhận sự kiện "event: tasks"
	ts := httptest.NewServer(env.server)
	defer ts.Close()
	defer env.server.Close()

	sseCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/tasks/events", nil)
	if err != nil {
		t.Fatalf("NewRequest lỗi = %v", err)
	}
	req.AddCookie(viewerCookie)

	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("kết nối SSE lỗi = %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE header sai: status=%d content-type=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// Đọc dòng ": connected" ban đầu
	buf := make([]byte, 512)
	n, err := resp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), ": connected") {
		t.Fatalf("không nhận được tín hiệu kết nối SSE ban đầu: %q, err=%v", string(buf[:n]), err)
	}

	// Admin thêm 1 công việc mới -> phát sự kiện SSE ngay lập tức tới Viewer
	recAdd := doFormPost(env.server, "/tasks", url.Values{
		"date":    {"2026-12-30"},
		"summary": {"Công việc live realtime"},
		"status":  {"New"},
	}, adminCookie)
	if recAdd.Code != http.StatusSeeOther {
		t.Fatalf("admin POST /tasks status = %d; mong muốn 303", recAdd.Code)
	}

	n, err = resp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "event: tasks") {
		t.Fatalf("Viewer không nhận được sự kiện SSE sau khi Admin thêm việc: %q, err=%v", string(buf[:n]), err)
	}

	// Gọi env.server.Close() phải đóng luồng SSE sạch sẽ ngay lập tức (phục vụ Graceful Shutdown)
	env.server.Close()
	cancel()
}

type uploadFilePart struct {
	Filename string
	Data     []byte
}

func doMultipartPost(t *testing.T, h http.Handler, path string, fields map[string][]string, files []uploadFilePart, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, vals := range fields {
		for _, v := range vals {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatalf("WriteField(%q) lỗi = %v", k, err)
			}
		}
	}
	for _, f := range files {
		pw, err := mw.CreateFormFile("attachments", f.Filename)
		if err != nil {
			t.Fatalf("CreateFormFile(%q) lỗi = %v", f.Filename, err)
		}
		if _, err := pw.Write(f.Data); err != nil {
			t.Fatalf("Write(%q) lỗi = %v", f.Filename, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart Close() lỗi = %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "http://example.com"+path, &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Origin", "http://example.com")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func makeSampleXLSXBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"[Content_Types].xml": "<Types/>",
		"xl/workbook.xml":     "<workbook/>",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create lỗi = %v", err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close lỗi = %v", err)
	}
	return buf.Bytes()
}

func TestWeb_AttachmentsUploadPreviewDownloadAndRBAC(t *testing.T) {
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

	khoaCookie := loginViaHTTP(t, env.server, "khoa", "KhoaPass123")
	lanCookie := loginViaHTTP(t, env.server, "lan", "LanPass123")
	viewerCookie := loginViaHTTP(t, env.server, "xem", "XemPass123")

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, []byte("png-image-body-bytes-0123456789")...)
	pdfBytes := []byte("%PDF-1.7\n% Bao cao\n%%EOF\n")
	xlsxBytes := makeSampleXLSXBytes(t)
	docBytes := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 32)...)

	// 1. Từ chối tệp vượt quá 5 MiB -> 413 và không tạo việc
	over5MiB := make([]byte, model.MaxAttachmentSize+1)
	copy(over5MiB, "%PDF-1.4\n")
	recTooLarge := doMultipartPost(t, env.server, "/tasks", map[string][]string{
		"date":    {"2026-12-30"},
		"summary": {"Quá dung lượng"},
		"status":  {"New"},
	}, []uploadFilePart{{Filename: "big.pdf", Data: over5MiB}}, khoaCookie)
	if recTooLarge.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("upload >5 MiB status = %d; mong muốn 413", recTooLarge.Code)
	}

	// 2. Từ chối tệp giả mạo đuôi (HTML đổi tên .png) -> 400 và không tạo việc
	recSpoof := doMultipartPost(t, env.server, "/tasks", map[string][]string{
		"date":    {"2026-12-30"},
		"summary": {"Tệp giả mạo"},
		"status":  {"New"},
	}, []uploadFilePart{{Filename: "fake.png", Data: []byte("<html><script>alert(1)</script></html>")}}, khoaCookie)
	if recSpoof.Code != http.StatusBadRequest {
		t.Errorf("upload tệp giả mạo status = %d; mong muốn 400", recSpoof.Code)
	}

	// 3. Khoa upload hợp lệ 3 tệp (PNG + PDF + XLSX) khi tạo việc -> PRG 303
	recCreate := doMultipartPost(t, env.server, "/tasks", map[string][]string{
		"date":       {"2026-12-30"},
		"requester":  {"Nguyễn Thị Hằng"},
		"department": {"Phòng Kế Toán"},
		"summary":    {"Công việc có 3 tệp đính kèm"},
		"status":     {"In Progress"},
	}, []uploadFilePart{
		{Filename: "ảnh minh họa.png", Data: pngBytes},
		{Filename: "báo cáo.pdf", Data: pdfBytes},
		{Filename: "bảng tính.xlsx", Data: xlsxBytes},
	}, khoaCookie)
	if recCreate.Code != http.StatusSeeOther || recCreate.Header().Get("Location") != "/tasks" {
		t.Fatalf("POST /tasks multipart = (%d, %q); mong muốn (303, /tasks)", recCreate.Code, recCreate.Header().Get("Location"))
	}

	atts, err := env.taskSvc.ListAttachments(ctx, env.admin, "2026.12.30.001")
	if err != nil || len(atts) != 3 {
		t.Fatalf("ListAttachments() = (%d, %v); mong muốn 3", len(atts), err)
	}
	pngAtt, pdfAtt, xlsxAtt := atts[0], atts[1], atts[2]

	// Kiểm tra giao diện Danh sách, Chi tiết và Sửa hiển thị đúng huy hiệu và thẻ đính kèm Teams
	recListUI := doGet(env.server, "/tasks", viewerCookie)
	if recListUI.Code != http.StatusOK || !strings.Contains(recListUI.Body.String(), `title="3 tệp đính kèm"`) {
		t.Errorf("GET /tasks thiếu huy hiệu 3 tệp đính kèm")
	}
	recDetailUI := doGet(env.server, "/tasks/2026.12.30.001", viewerCookie)
	if recDetailUI.Code != http.StatusOK ||
		!strings.Contains(recDetailUI.Body.String(), `data-lightbox-src="/attachments/`+pngAtt.ID+`"`) ||
		!strings.Contains(recDetailUI.Body.String(), `/attachments/`+pdfAtt.ID) ||
		!strings.Contains(recDetailUI.Body.String(), `/attachments/`+xlsxAtt.ID+`?download=1`) {
		t.Errorf("GET /tasks/2026.12.30.001 thiếu thẻ đính kèm hoặc link xem/tải")
	}
	recEditUI := doGet(env.server, "/tasks/2026.12.30.001/edit", khoaCookie)
	if recEditUI.Code != http.StatusOK ||
		!strings.Contains(recEditUI.Body.String(), `enctype="multipart/form-data"`) ||
		!strings.Contains(recEditUI.Body.String(), `name="remove_attachment" value="`+pdfAtt.ID+`"`) {
		t.Errorf("GET /tasks/2026.12.30.001/edit thiếu form multipart hoặc checkbox đánh dấu xóa đính kèm")
	}
	for _, asset := range []struct {
		path   string
		needle string
	}{
		{"/static/attachments.js", "DataTransfer"},
		{"/static/lightbox.js", "att-lightbox"},
		{"/static/datepicker.js", "dp-popover"},
		{"/static/components.css", ".upload-modal"},
		{"/static/dashboard.css", ".kpi-grid"},
	} {
		recAsset := doGet(env.server, asset.path, khoaCookie)
		if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Body.String(), asset.needle) {
			t.Errorf("GET %s thiếu nội dung %q (status=%d)", asset.path, asset.needle, recAsset.Code)
		}
	}

	// 4. Kiểm tra GET /attachments/{id}: chưa đăng nhập bị 303 -> /login
	recUnauth := doGet(env.server, "/attachments/"+pngAtt.ID, nil)
	if recUnauth.Code != http.StatusSeeOther || recUnauth.Header().Get("Location") != "/login" {
		t.Errorf("GET /attachments chưa đăng nhập = (%d, %q)", recUnauth.Code, recUnauth.Header().Get("Location"))
	}

	// Viewer xem trực tiếp PNG (inline), tải PNG (?download=1 -> attachment), xem trực tiếp PDF (inline), tải XLSX (luôn attachment!)
	recPNG := doGet(env.server, "/attachments/"+pngAtt.ID, viewerCookie)
	if recPNG.Code != http.StatusOK || recPNG.Header().Get("Content-Type") != "image/png" ||
		recPNG.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(recPNG.Header().Get("Content-Disposition"), "inline;") ||
		!bytes.Equal(recPNG.Body.Bytes(), pngBytes) {
		t.Errorf("GET PNG inline sai: status=%d ct=%q cd=%q nosniff=%q", recPNG.Code, recPNG.Header().Get("Content-Type"), recPNG.Header().Get("Content-Disposition"), recPNG.Header().Get("X-Content-Type-Options"))
	}

	recPNGDown := doGet(env.server, "/attachments/"+pngAtt.ID+"?download=1", viewerCookie)
	if recPNGDown.Code != http.StatusOK || !strings.HasPrefix(recPNGDown.Header().Get("Content-Disposition"), "attachment;") {
		t.Errorf("GET PNG ?download=1 phải trả attachment: status=%d cd=%q", recPNGDown.Code, recPNGDown.Header().Get("Content-Disposition"))
	}

	recPDF := doGet(env.server, "/attachments/"+pdfAtt.ID, viewerCookie)
	if recPDF.Code != http.StatusOK || recPDF.Header().Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(recPDF.Header().Get("Content-Disposition"), "inline;") {
		t.Errorf("GET PDF inline sai: status=%d ct=%q cd=%q", recPDF.Code, recPDF.Header().Get("Content-Type"), recPDF.Header().Get("Content-Disposition"))
	}

	recXLSX := doGet(env.server, "/attachments/"+xlsxAtt.ID, viewerCookie)
	if recXLSX.Code != http.StatusOK || !strings.HasPrefix(recXLSX.Header().Get("Content-Disposition"), "attachment;") {
		t.Errorf("GET XLSX phải luôn trả attachment (không inline): status=%d cd=%q", recXLSX.Code, recXLSX.Header().Get("Content-Disposition"))
	}

	// ID tệp không tồn tại -> 404
	if rec404 := doGet(env.server, "/attachments/khong-ton-tai", viewerCookie); rec404.Code != http.StatusNotFound {
		t.Errorf("GET /attachments/khong-ton-tai status = %d; mong muốn 404", rec404.Code)
	}

	// 5. Phân quyền sửa/xóa tệp: viewer và member khác (lan) bị chặn 403
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"viewer xóa tệp", viewerCookie},
		{"member khác xóa tệp", lanCookie},
	} {
		recForbidden := doMultipartPost(t, env.server, "/tasks/2026.12.30.001/edit", map[string][]string{
			"version":           {"1"},
			"date":              {"2026-12-30"},
			"summary":           {"Sửa trái phép"},
			"status":            {"In Progress"},
			"remove_attachment": {pdfAtt.ID},
		}, nil, tc.cookie)
		if recForbidden.Code != http.StatusForbidden {
			t.Errorf("%s status = %d; mong muốn 403", tc.name, recForbidden.Code)
		}
	}

	// 6. Chủ sở hữu (khoa) xóa PDF và thêm DOC cùng lúc trong 1 lần Lưu -> PRG 303, version tăng 1 -> 2
	recEdit := doMultipartPost(t, env.server, "/tasks/2026.12.30.001/edit", map[string][]string{
		"version":           {"1"},
		"date":              {"2026-12-30"},
		"summary":           {"Đã đổi tệp đính kèm"},
		"status":            {"Done"},
		"remove_attachment": {pdfAtt.ID},
	}, []uploadFilePart{{Filename: "hop_dong.doc", Data: docBytes}}, khoaCookie)
	if recEdit.Code != http.StatusSeeOther || recEdit.Header().Get("Location") != "/tasks/2026.12.30.001" {
		t.Fatalf("POST /tasks/.../edit multipart = (%d, %q); mong muốn 303", recEdit.Code, recEdit.Header().Get("Location"))
	}

	// Tệp PDF đã bị xóa trả 404; số tệp hiện tại vẫn là 3 (PNG, XLSX, DOC mới)
	if recGone := doGet(env.server, "/attachments/"+pdfAtt.ID, khoaCookie); recGone.Code != http.StatusNotFound {
		t.Errorf("tệp đã xóa khi Lưu phải trả 404, nhận %d", recGone.Code)
	}
	afterAtts, _ := env.taskSvc.ListAttachments(ctx, env.admin, "2026.12.30.001")
	if len(afterAtts) != 3 || afterAtts[2].Filename != "hop_dong.doc" {
		t.Fatalf("danh sách tệp sau sửa không khớp: %+v", afterAtts)
	}

	// 7. Gửi lại version = 1 cũ -> 409 Conflict, không làm mất thêm tệp nào
	recStale := doMultipartPost(t, env.server, "/tasks/2026.12.30.001/edit", map[string][]string{
		"version":           {"1"},
		"date":              {"2026-12-30"},
		"summary":           {"Ghi đè cũ"},
		"status":            {"Done"},
		"remove_attachment": {pngAtt.ID},
	}, nil, khoaCookie)
	if recStale.Code != http.StatusConflict {
		t.Errorf("edit multipart version cũ status = %d; mong muốn 409", recStale.Code)
	}
	if recStillThere := doGet(env.server, "/attachments/"+pngAtt.ID, khoaCookie); recStillThere.Code != http.StatusOK {
		t.Errorf("tệp PNG không được bị xóa khi gặp 409 Conflict, status = %d", recStillThere.Code)
	}
}

func TestWeb_AdminDashboardAccessAndStats(t *testing.T) {
	ctx := context.Background()
	env := setupTestWebEnv(t, nil)

	if _, err := env.authSvc.CreateUser(ctx, env.admin, "khoa", "KhoaPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(khoa) lỗi = %v", err)
	}
	if _, err := env.authSvc.CreateUser(ctx, env.admin, "xem", "XemPass123", model.RoleViewer); err != nil {
		t.Fatalf("CreateUser(xem) lỗi = %v", err)
	}

	adminCookie := loginViaHTTP(t, env.server, "boss", "BossPass123")
	memberCookie := loginViaHTTP(t, env.server, "khoa", "KhoaPass123")
	viewerCookie := loginViaHTTP(t, env.server, "xem", "XemPass123")

	// 1. Chưa đăng nhập -> chuyển hướng 303 về /login
	recUnauth := doGet(env.server, "/admin/dashboard", nil)
	if recUnauth.Code != http.StatusSeeOther || recUnauth.Header().Get("Location") != "/login" {
		t.Errorf("GET /admin/dashboard chưa đăng nhập = (%d, %q); mong muốn (303, /login)", recUnauth.Code, recUnauth.Header().Get("Location"))
	}

	// 2. Member và Viewer bị chặn 403 và KHÔNG thấy mục Dashboard trên thanh điều hướng
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"member", memberCookie},
		{"viewer", viewerCookie},
	} {
		recDash := doGet(env.server, "/admin/dashboard", tc.cookie)
		if recDash.Code != http.StatusForbidden {
			t.Errorf("%s GET /admin/dashboard status = %d; mong muốn 403", tc.name, recDash.Code)
		}
		recNav := doGet(env.server, "/tasks", tc.cookie)
		if strings.Contains(recNav.Body.String(), `href="/admin/dashboard"`) {
			t.Errorf("%s không được thấy link Dashboard trên thanh điều hướng", tc.name)
		}
	}

	// 3. Kiểm tra DASH-05: Dashboard khi chưa có việc nào -> 200, hiện 0 và không lỗi chia cho 0
	recEmptyDash := doGet(env.server, "/admin/dashboard", adminCookie)
	if recEmptyDash.Code != http.StatusOK {
		t.Fatalf("admin GET /admin/dashboard khi 0 việc status = %d; mong muốn 200", recEmptyDash.Code)
	}
	emptyDashBody := recEmptyDash.Body.String()
	if !strings.Contains(emptyDashBody, "Chưa có dữ liệu thống kê") || !strings.Contains(emptyDashBody, "Tỷ lệ hoàn thành: 0%") || strings.Contains(emptyDashBody, "NaN") {
		t.Errorf("dashboard khi 0 việc hiển thị sai")
	}

	// 4. Seed dữ liệu nhiều Module/Status (kể cả module trống tiếng Việt)
	for _, item := range []model.Task{
		{Date: "2026-12-30", Department: "Phòng Tài Chính", Module: "Kế Toán", Summary: "Việc 1", Status: model.StatusDone},
		{Date: "2026-12-30", Department: "Phòng Tài Chính", Module: "kế toán", Summary: "Việc 2", Status: model.StatusInProgress},
		{Date: "2026-12-30", Department: "Phòng Vận Hành", Module: "Quản Lý Kho", Summary: "Việc 3", Status: model.StatusWaiting},
		{Date: "2026-12-30", Department: "Phòng Nhân Sự", Module: "", Summary: "Việc 4", Status: model.StatusNew},
	} {
		if _, err := env.taskSvc.Add(ctx, env.admin, item); err != nil {
			t.Fatalf("seed Add() lỗi = %v", err)
		}
	}

	// 4. Admin thấy mục Dashboard trên thanh điều hướng và mở /admin/dashboard trả 200 với đầy đủ số liệu & liên kết lọc
	recAdminNav := doGet(env.server, "/tasks", adminCookie)
	if !strings.Contains(recAdminNav.Body.String(), `href="/admin/dashboard"`) {
		t.Errorf("admin phải thấy link Dashboard trên thanh điều hướng")
	}

	recAdminDash := doGet(env.server, "/admin/dashboard", adminCookie)
	if recAdminDash.Code != http.StatusOK {
		t.Fatalf("admin GET /admin/dashboard status = %d; mong muốn 200", recAdminDash.Code)
	}
	body := recAdminDash.Body.String()
	for _, want := range []string{
		"Dashboard thống kê",
		"2 module · 3 phòng ban",
		"Tỷ lệ hoàn thành: 25%",
		"Kế Toán",
		"Quản Lý Kho",
		model.UncategorizedModule,
		`/tasks?module=K%E1%BA%BF%20To%C3%A1n`,
		`/tasks?status=In%20Progress`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("GET /admin/dashboard thiếu nội dung %q", want)
		}
	}

	// Xác nhận bấm thẳng link lọc từ Dashboard sang /tasks trả về đúng công việc khớp
	recDrill := doGet(env.server, "/tasks?module=K%E1%BA%BF%20To%C3%A1n&status=In%20Progress", adminCookie)
	if recDrill.Code != http.StatusOK || !strings.Contains(recDrill.Body.String(), "Việc 2") || strings.Contains(recDrill.Body.String(), "Việc 1") {
		t.Errorf("bấm link lọc từ Dashboard không lọc đúng công việc khớp: status=%d", recDrill.Code)
	}
}

func makeSampleDOCXBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   "<w:document/>",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create lỗi = %v", err)
		}
		_, _ = w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close lỗi = %v", err)
	}
	return buf.Bytes()
}

func TestWeb_V2AttachmentEdgeCases(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "v2_att.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	currentNow := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return currentNow }

	store := storage.NewSQLiteStorage(db)
	taskSvc := service.NewTaskService(store, nowFn, nil)
	authSvc := auth.NewService(db, auth.Options{Now: nowFn})
	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := authSvc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}
	if _, err := authSvc.CreateUser(ctx, admin, "khoa", "KhoaPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(khoa) lỗi = %v", err)
	}
	if _, err := authSvc.CreateUser(ctx, admin, "lan", "LanPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser(lan) lỗi = %v", err)
	}

	srv, err := NewServer(Options{TaskService: taskSvc, AuthService: authSvc})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}

	khoaCookie := loginViaHTTP(t, srv, "khoa", "KhoaPass123")
	lanCookie := loginViaHTTP(t, srv, "lan", "LanPass123")

	pngBytes := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 24)...)
	jpegBytes := append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, make([]byte, 20)...)
	pdfBytes := []byte("%PDF-1.7\n%%EOF\n")
	ole2Bytes := append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 32)...)
	docxBytes := makeSampleDOCXBytes(t)
	xlsxBytes := makeSampleXLSXBytes(t)

	// FILE-03: tệp rỗng 0 byte bị từ chối (400) và không tạo việc
	recEmpty := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"Tệp rỗng"}, "status": {"New"},
	}, []uploadFilePart{{Filename: "empty.pdf", Data: nil}}, khoaCookie)
	if recEmpty.Code != http.StatusBadRequest {
		t.Errorf("FILE-03: tệp rỗng status = %d; mong muốn 400", recEmpty.Code)
	}

	// FILE-04: EXE đổi đuôi .pdf và tệp SVG đều bị từ chối (400)
	recExe := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"EXE giả PDF"}, "status": {"New"},
	}, []uploadFilePart{{Filename: "fake.pdf", Data: []byte("MZ\x90\x00exe-payload")}}, khoaCookie)
	if recExe.Code != http.StatusBadRequest {
		t.Errorf("FILE-04 (EXE->.pdf) status = %d; mong muốn 400", recExe.Code)
	}
	recSVG := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"SVG"}, "status": {"New"},
	}, []uploadFilePart{{Filename: "pic.svg", Data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`)}}, khoaCookie)
	if recSVG.Code != http.StatusBadRequest {
		t.Errorf("FILE-04 (SVG) status = %d; mong muốn 400", recSVG.Code)
	}

	// FILE-07: 1 file hợp lệ + 1 file sai trong cùng 1 POST -> bị từ chối, 0 việc được tạo
	recMixed := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"Hỗn hợp"}, "status": {"New"},
	}, []uploadFilePart{
		{Filename: "ok.pdf", Data: pdfBytes},
		{Filename: "bad.png", Data: []byte("<html>nope</html>")},
	}, khoaCookie)
	if recMixed.Code != http.StatusBadRequest {
		t.Errorf("FILE-07 status = %d; mong muốn 400", recMixed.Code)
	}
	allTasks, _ := taskSvc.List(ctx, admin, model.Filter{})
	if len(allTasks) != 0 {
		t.Fatalf("FILE-03/04/07 không được tạo bất kỳ việc nào, tìm thấy %d việc", len(allTasks))
	}

	// FILE-01 + FILE-05: Tải lên đủ 5 tệp hợp lệ đầu tiên (PDF, DOC, DOCX, XLS, XLSX) -> 303
	rec5 := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"Task 1 đủ 5 định dạng"}, "status": {"New"},
	}, []uploadFilePart{
		{Filename: "1.pdf", Data: pdfBytes},
		{Filename: "2.doc", Data: ole2Bytes},
		{Filename: "3.docx", Data: docxBytes},
		{Filename: "4.xls", Data: ole2Bytes},
		{Filename: "5.xlsx", Data: xlsxBytes},
	}, khoaCookie)
	if rec5.Code != http.StatusSeeOther {
		t.Fatalf("FILE-01/05 upload 5 tệp status = %d; mong muốn 303", rec5.Code)
	}

	// FILE-05: Đã có 5 tệp, thử thêm tệp thứ 6 trên Edit -> 400, vẫn giữ nguyên 5 tệp
	rec6th := doMultipartPost(t, srv, "/tasks/2026.12.30.001/edit", map[string][]string{
		"version": {"1"}, "date": {"2026-12-30"}, "summary": {"Thêm file 6"}, "status": {"New"},
	}, []uploadFilePart{{Filename: "6.png", Data: pngBytes}}, khoaCookie)
	if rec6th.Code != http.StatusBadRequest {
		t.Errorf("FILE-05 thêm tệp thứ 6 status = %d; mong muốn 400", rec6th.Code)
	}

	// FILE-01 (PNG, JPEG) + FILE-02 (đúng 5 MiB) + FILE-15 (tên tiếng Việt có dấu cách & dấu ngoặc kép)
	exact5MiB := make([]byte, model.MaxAttachmentSize)
	copy(exact5MiB, "%PDF-1.4\n%%EOF\n")
	recTask2 := doMultipartPost(t, srv, "/tasks", map[string][]string{
		"date": {"2026-12-30"}, "summary": {"Task 2 ảnh và 5 MiB"}, "status": {"New"},
	}, []uploadFilePart{
		{Filename: "photo.png", Data: pngBytes},
		{Filename: "pic.jpeg", Data: jpegBytes},
		{Filename: `Báo cáo "Q4" tháng 12.pdf`, Data: exact5MiB},
	}, khoaCookie)
	if recTask2.Code != http.StatusSeeOther {
		t.Fatalf("FILE-01/02/15 upload task 2 status = %d; mong muốn 303", recTask2.Code)
	}

	task2Atts, _ := taskSvc.ListAttachments(ctx, admin, "2026.12.30.002")
	if len(task2Atts) != 3 {
		t.Fatalf("task 2 phải có 3 tệp, nhận %d", len(task2Atts))
	}
	// FILE-02 & FILE-15: Tải đúng 5 MiB và kiểm tra header Content-Disposition an toàn, đọc được
	rec5MiB := doGet(srv, "/attachments/"+task2Atts[2].ID+"?download=1", khoaCookie)
	if rec5MiB.Code != http.StatusOK || len(rec5MiB.Body.Bytes()) != model.MaxAttachmentSize {
		t.Fatalf("FILE-02 tải 5 MiB sai: status=%d len=%d", rec5MiB.Code, len(rec5MiB.Body.Bytes()))
	}
	cd := rec5MiB.Header().Get("Content-Disposition")
	if !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "filename*=UTF-8''") || strings.Contains(cd, "\r") || strings.Contains(cd, "\n") {
		t.Errorf("FILE-15 Content-Disposition không an toàn: %q", cd)
	}

	// FILE-18: member khác (lan) thêm file vào việc của khoa -> 403
	recLanAdd := doMultipartPost(t, srv, "/tasks/2026.12.30.002/edit", map[string][]string{
		"version": {"1"}, "date": {"2026-12-30"}, "summary": {"Lan thêm file trộm"}, "status": {"New"},
	}, []uploadFilePart{{Filename: "steal.png", Data: pngBytes}}, lanCookie)
	if recLanAdd.Code != http.StatusForbidden {
		t.Errorf("FILE-18 member khác thêm file status = %d; mong muốn 403", recLanAdd.Code)
	}

	// FILE-19: Gửi ID tệp của Task 1 trong remove_attachment khi sửa Task 2 -> 400, tệp của Task 1 vẫn còn nguyên!
	task1Atts, _ := taskSvc.ListAttachments(ctx, admin, "2026.12.30.001")
	recCross := doMultipartPost(t, srv, "/tasks/2026.12.30.002/edit", map[string][]string{
		"version": {"1"}, "date": {"2026-12-30"}, "summary": {"Xóa chéo"}, "status": {"New"},
		"remove_attachment": {task1Atts[0].ID},
	}, nil, khoaCookie)
	if recCross.Code != http.StatusBadRequest {
		t.Errorf("FILE-19 xóa chéo attachment việc khác status = %d; mong muốn 400", recCross.Code)
	}
	if recIntact := doGet(srv, "/attachments/"+task1Atts[0].ID, khoaCookie); recIntact.Code != http.StatusOK {
		t.Errorf("FILE-19 tệp của task 1 phải còn nguyên (200), nhận %d", recIntact.Code)
	}

	// FILE-12: Sang ngày hôm sau, xóa 1 tệp trên Task 2 rồi Lưu -> tệp bị xóa, version tăng 1->2 và UpdatedDate đổi!
	currentNow = time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	recDelAtt := doMultipartPost(t, srv, "/tasks/2026.12.30.002/edit", map[string][]string{
		"version": {"1"}, "date": {"2026-12-30"}, "summary": {"Đã xóa 1 tệp"}, "status": {"In Progress"},
		"remove_attachment": {task2Atts[0].ID},
	}, nil, khoaCookie)
	if recDelAtt.Code != http.StatusSeeOther {
		t.Fatalf("FILE-12 xóa tệp khi Lưu status = %d; mong muốn 303", recDelAtt.Code)
	}
	updatedTask2, _ := taskSvc.Get(ctx, admin, "2026.12.30.002")
	if updatedTask2.Version != 2 || updatedTask2.UpdatedDate != "2026-12-31" {
		t.Errorf("FILE-12 sau khi xóa tệp: version=%d updated_date=%q; mong muốn (2, 2026-12-31)", updatedTask2.Version, updatedTask2.UpdatedDate)
	}
	if recGone := doGet(srv, "/attachments/"+task2Atts[0].ID, khoaCookie); recGone.Code != http.StatusNotFound {
		t.Errorf("FILE-12 link tệp đã xóa phải trả 404, nhận %d", recGone.Code)
	}

	// FILE-20: Xóa việc có tệp đính kèm qua HTTP -> tệp đính kèm bị xóa theo, link cũ trả 404!
	recDelTask := doFormPost(srv, "/tasks/2026.12.30.002/delete", nil, khoaCookie)
	if recDelTask.Code != http.StatusSeeOther {
		t.Fatalf("FILE-20 POST /tasks/.../delete status = %d; mong muốn 303", recDelTask.Code)
	}
	if recCascade := doGet(srv, "/attachments/"+task2Atts[1].ID, khoaCookie); recCascade.Code != http.StatusNotFound {
		t.Errorf("FILE-20 sau khi xóa task, mở link attachment cũ phải trả 404, nhận %d", recCascade.Code)
	}
}

func TestWeb_StaticAssetImmutableCacheAndETag304(t *testing.T) {
	env := setupTestWebEnv(t, nil)
	ver := env.server.renderer.staticVersion
	if len(ver) != 8 {
		t.Fatalf("staticVersion = %q; mong muốn chuỗi hex 8 ký tự", ver)
	}

	// 1. Trang HTML phải gắn ?v=<hash> vào link CSS
	recLogin := doGet(env.server, "/login", nil)
	if !strings.Contains(recLogin.Body.String(), `/static/style.css?v=`+ver) {
		t.Errorf("trang /login thiếu ?v=%s trên link /static/style.css", ver)
	}

	// 2. Request đúng ?v=<hash> nhận Cache-Control immutable + ETag
	recAsset := doGet(env.server, "/static/style.css?v="+ver, nil)
	if recAsset.Code != http.StatusOK {
		t.Fatalf("GET /static/style.css?v=%s status = %d; mong muốn 200", ver, recAsset.Code)
	}
	if cc := recAsset.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("Cache-Control = %q; mong muốn có immutable", cc)
	}
	etag := recAsset.Header().Get("ETag")
	if etag == "" {
		t.Fatal("thiếu header ETag trên tài nguyên tĩnh")
	}

	// 3. Gửi lại kèm If-None-Match khớp ETag -> 304 Not Modified
	req304 := httptest.NewRequest(http.MethodGet, "/static/style.css?v="+ver, nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	env.server.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified {
		t.Errorf("If-None-Match khớp phải trả 304, nhận %d", rec304.Code)
	}

	// 4. Tệp không tồn tại vẫn trả 404 kể cả khi gửi kèm If-None-Match
	req404 := httptest.NewRequest(http.MethodGet, "/static/not-found.css", nil)
	req404.Header.Set("If-None-Match", etag)
	rec404 := httptest.NewRecorder()
	env.server.ServeHTTP(rec404, req404)
	if rec404.Code != http.StatusNotFound {
		t.Errorf("tệp tĩnh không tồn tại phải trả 404, nhận %d", rec404.Code)
	}
}
