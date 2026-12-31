package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"todo-app/internal/auth"
	"todo-app/internal/config"
	"todo-app/internal/model"
	"todo-app/internal/service"
	"todo-app/internal/storage"
	"todo-app/internal/web"
)

func TestHealthz_OKAndDatabaseError503(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "health.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}

	root := buildRootHandler(db, http.NotFoundHandler(), nil, defaultMaxBodyBytes)

	// 1. Database đang hoạt động -> 200 OK
	recOK := httptest.NewRecorder()
	root.ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("GET /healthz khi DB khỏe status = %d; mong muốn 200", recOK.Code)
	}
	if strings.TrimSpace(recOK.Body.String()) != "ok" {
		t.Errorf("GET /healthz body = %q; mong muốn \"ok\"", recOK.Body.String())
	}

	// 2. Đóng DB để mô phỏng lỗi kết nối -> phải trả 503 và không lộ chi tiết SQL
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close() lỗi = %v", err)
	}
	recFail := httptest.NewRecorder()
	root.ServeHTTP(recFail, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /healthz khi DB lỗi status = %d; mong muốn 503", recFail.Code)
	}
	if strings.Contains(recFail.Body.String(), "sql:") {
		t.Errorf("GET /healthz không được lộ lỗi SQL nội bộ: %q", recFail.Body.String())
	}
}

func TestSecurityHeadersAndPanicRecovery(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sec.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	panicHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/boom" {
			panic("secret-internal-sql-details")
		}
		w.WriteHeader(http.StatusOK)
	})

	root := buildRootHandler(db, panicHandler, nil, defaultMaxBodyBytes)

	// Kiểm tra đủ 4 security headers
	rec := httptest.NewRecorder()
	root.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ok", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /ok status = %d; mong muốn 200", rec.Code)
	}
	wantHeaders := map[string]string{
		"X-Content-Type-Options":  "nosniff",
		"X-Frame-Options":         "DENY",
		"Referrer-Policy":         "strict-origin-when-cross-origin",
		"Content-Security-Policy": "default-src 'self'; img-src 'self' blob:; form-action 'self'; frame-ancestors 'none'; base-uri 'self'",
	}
	for k, want := range wantHeaders {
		if got := rec.Header().Get(k); got != want {
			t.Errorf("header %s = %q; mong muốn %q", k, got, want)
		}
	}

	// Kiểm tra panic recovery trả 500 và không lộ nội dung panic / stack trace
	recBoom := httptest.NewRecorder()
	root.ServeHTTP(recBoom, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if recBoom.Code != http.StatusInternalServerError {
		t.Fatalf("GET /boom status = %d; mong muốn 500", recBoom.Code)
	}
	if strings.Contains(recBoom.Body.String(), "secret-internal-sql-details") {
		t.Errorf("response lỗi 500 bị rò rỉ thông tin panic: %q", recBoom.Body.String())
	}

	// Kiểm tra panic(http.ErrAbortHandler) phải được re-panic theo chuẩn net/http
	abortRoot := buildRootHandler(db, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}), nil, defaultMaxBodyBytes)
	defer func() {
		r := recover()
		if r != http.ErrAbortHandler {
			t.Errorf("recover() = %v; mong muốn re-panic http.ErrAbortHandler", r)
		}
	}()
	abortRoot.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/abort", nil))
}

func TestMaxBodyBytesMiddleware_RealWebRouteReturns413(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "limit.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	webSrv, err := web.NewServer(web.Options{
		TaskService: service.NewTaskService(storage.NewSQLiteStorage(db), nil, nil),
		AuthService: auth.NewService(db, auth.Options{}),
	})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}

	// Giới hạn 64 byte gắn thẳng lên web.Server thật
	root := buildRootHandler(db, webSrv, nil, 64)

	reqLarge := httptest.NewRequest(http.MethodPost, "http://example.com/login", strings.NewReader("username=admin&password="+strings.Repeat("a", 200)))
	reqLarge.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqLarge.Header.Set("Sec-Fetch-Site", "same-origin")
	reqLarge.Header.Set("Origin", "http://example.com")

	recLarge := httptest.NewRecorder()
	root.ServeHTTP(recLarge, reqLarge)
	if recLarge.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("POST /login vượt quá giới hạn body status = %d; mong muốn 413", recLarge.Code)
	}

	// WEB-04: sau khi từ chối request quá lớn, server vẫn phục vụ các request bình thường
	recAfter := httptest.NewRecorder()
	root.ServeHTTP(recAfter, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recAfter.Code != http.StatusOK {
		t.Errorf("GET /healthz sau request 413 status = %d; mong muốn 200", recAfter.Code)
	}
}

func TestMaxBodyBytesMiddleware_UploadRouteLimitAndSSEWithServerTimeouts(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upload_limit.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	authSvc := auth.NewService(db, auth.Options{})
	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	if _, err := authSvc.CreateAdminFromEnv(ctx); err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}
	tok, _, err := authSvc.Login(ctx, "127.0.0.1", "boss", "BossPass123")
	if err != nil {
		t.Fatalf("Login() lỗi = %v", err)
	}
	cookie := authSvc.NewSessionCookie(tok)

	webSrv, err := web.NewServer(web.Options{
		TaskService: service.NewTaskService(storage.NewSQLiteStorage(db), nil, nil),
		AuthService: authSvc,
	})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}
	defer webSrv.Close()

	// Route thường giới hạn 128 byte, route multipart /tasks giới hạn 4096 byte.
	root := buildRootHandlerWithLimits(db, webSrv, nil, 128, 4096)

	buildMultipartReq := func(path string, payload []byte) *http.Request {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("date", "2026-12-30")
		_ = mw.WriteField("summary", "Upload qua giới hạn riêng")
		_ = mw.WriteField("status", "New")
		pw, _ := mw.CreateFormFile("attachments", "doc.pdf")
		_, _ = pw.Write(payload)
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, "http://example.com"+path, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Origin", "http://example.com")
		req.AddCookie(cookie)
		return req
	}

	// 1. Multipart >128B và <=4096B tới /tasks được phép đi qua -> 303
	smallPDF := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("A"), 512)...)
	recOK := httptest.NewRecorder()
	root.ServeHTTP(recOK, buildMultipartReq("/tasks", smallPDF))
	if recOK.Code != http.StatusSeeOther {
		t.Fatalf("POST /tasks multipart (512B) status = %d; mong muốn 303", recOK.Code)
	}

	// 2. Multipart >4096B tới /tasks bị chặn 413
	bigPDF := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("A"), 5000)...)
	recTooBig := httptest.NewRecorder()
	root.ServeHTTP(recTooBig, buildMultipartReq("/tasks", bigPDF))
	if recTooBig.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("POST /tasks multipart vượt uploadLimit status = %d; mong muốn 413", recTooBig.Code)
	}

	// 3. Route thường (/login) vẫn bị ép theo defaultLimit (128B), không được nâng giới hạn!
	loginBig := httptest.NewRequest(http.MethodPost, "http://example.com/login", strings.NewReader("username=boss&password="+strings.Repeat("x", 200)))
	loginBig.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginBig.Header.Set("Sec-Fetch-Site", "same-origin")
	loginBig.Header.Set("Origin", "http://example.com")
	recLoginBig := httptest.NewRecorder()
	root.ServeHTTP(recLoginBig, loginBig)
	if recLoginBig.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("POST /login quá 128B phải bị chặn 413, nhận %d", recLoginBig.Code)
	}
	if isMultipartUploadRequest(buildMultipartReq("/login", smallPDF)) {
		t.Error("isMultipartUploadRequest(/login) phải là false")
	}
	if !isMultipartUploadRequest(buildMultipartReq("/tasks/2026.12.30.001/edit", smallPDF)) {
		t.Error("isMultipartUploadRequest(/tasks/{id}/edit) phải là true")
	}
	if isMultipartUploadRequest(buildMultipartReq("/tasks/a/b/edit", smallPDF)) {
		t.Error("isMultipartUploadRequest(/tasks/a/b/edit) phải là false")
	}

	// 4. Kiểm tra SSE vẫn hoạt động bình thường qua toàn bộ middleware + http.Server timeout của main.go.
	ts := httptest.NewUnstartedServer(root)
	ts.Config.ReadHeaderTimeout = 5 * time.Second
	ts.Config.ReadTimeout = 15 * time.Second
	ts.Config.WriteTimeout = 30 * time.Second
	ts.Start()
	defer ts.Close()

	sseCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/tasks/events", nil)
	sseReq.AddCookie(cookie)
	resp, err := ts.Client().Do(sseReq)
	if err != nil {
		t.Fatalf("GET /tasks/events qua rootHandler lỗi = %v", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("SSE qua rootHandler sai: status=%d ct=%q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	buf := make([]byte, 256)
	n, err := resp.Body.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), ": connected") {
		t.Errorf("SSE không nhận được ': connected': %q, err=%v", string(buf[:n]), err)
	}
	webSrv.Close()
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'a'
	}
	return len(p), nil
}

func TestMaxBodyBytesMiddleware_ProductionLimits1MiBAnd26MiB(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "prod_limits.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	authSvc := auth.NewService(db, auth.Options{})
	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	if _, err := authSvc.CreateAdminFromEnv(ctx); err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}
	tok, _, err := authSvc.Login(ctx, "127.0.0.1", "boss", "BossPass123")
	if err != nil {
		t.Fatalf("Login() lỗi = %v", err)
	}
	cookie := authSvc.NewSessionCookie(tok)

	webSrv, err := web.NewServer(web.Options{
		TaskService: service.NewTaskService(storage.NewSQLiteStorage(db), nil, nil),
		AuthService: authSvc,
	})
	if err != nil {
		t.Fatalf("NewServer() lỗi = %v", err)
	}
	defer webSrv.Close()

	// Dùng đúng hằng số production: 1 MiB mặc định và 26 MiB cho multipart /tasks.
	root := buildRootHandler(db, webSrv, nil, defaultMaxBodyBytes)

	// V2-04 (1): Gửi >1 MiB vào route thường (/login) -> 413
	over1MiB := io.MultiReader(strings.NewReader("username=boss&password="), io.LimitReader(zeroReader{}, defaultMaxBodyBytes+1024))
	reqLogin := httptest.NewRequest(http.MethodPost, "http://example.com/login", over1MiB)
	reqLogin.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqLogin.Header.Set("Sec-Fetch-Site", "same-origin")
	reqLogin.Header.Set("Origin", "http://example.com")
	recLogin := httptest.NewRecorder()
	root.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("V2-04 (>1 MiB tới /login) status = %d; mong muốn 413", recLogin.Code)
	}

	// V2-04 (2): Gửi >26 MiB multipart tới /tasks -> 413
	boundary := "v2testboundary"
	prefix := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"attachments\"; filename=\"huge.pdf\"\r\nContent-Type: application/pdf\r\n\r\n%PDF-1.4\n"
	suffix := "\r\n--" + boundary + "--\r\n"
	over26MiB := io.MultiReader(
		strings.NewReader(prefix),
		io.LimitReader(zeroReader{}, uploadMaxBodyBytes+1024),
		strings.NewReader(suffix),
	)
	reqUpload := httptest.NewRequest(http.MethodPost, "http://example.com/tasks", over26MiB)
	reqUpload.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	reqUpload.Header.Set("Sec-Fetch-Site", "same-origin")
	reqUpload.Header.Set("Origin", "http://example.com")
	reqUpload.AddCookie(cookie)
	recUpload := httptest.NewRecorder()
	root.ServeHTTP(recUpload, reqUpload)
	if recUpload.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("V2-04 (>26 MiB multipart tới /tasks) status = %d; mong muốn 413", recUpload.Code)
	}

	// Server vẫn khỏe và phục vụ bình thường sau khi chặn cả hai request quá lớn
	recHealth := httptest.NewRecorder()
	root.ServeHTTP(recHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if recHealth.Code != http.StatusOK {
		t.Errorf("GET /healthz sau khi chặn 413 status = %d; mong muốn 200", recHealth.Code)
	}
}

func TestNewHTTPServer_HasAllTimeouts(t *testing.T) {
	srv := newHTTPServer(":8080", http.NotFoundHandler())
	if srv.ReadHeaderTimeout <= 0 || srv.ReadTimeout <= 0 || srv.WriteTimeout <= 0 || srv.IdleTimeout <= 0 {
		t.Errorf("http.Server thiếu timeout: %+v", srv)
	}
}

func TestRunBackup_AndRestoreSuccessfully(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "tasks.db")
	backupFile := filepath.Join(tmpDir, "backups", "tasks_backup.db")

	// Khởi tạo DB gốc và chèn 1 công việc thật
	db, err := storage.OpenDB(ctx, config.Config{DBPath: srcPath})
	if err != nil {
		t.Fatalf("OpenDB() nguồn lỗi = %v", err)
	}
	store := storage.NewSQLiteStorage(db)
	created, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Module:      "Backup",
		Summary:     "Kiểm tra sao lưu VACUUM INTO",
		Status:      model.StatusDone,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("db.Close() lỗi = %v", err)
	}

	// 1. Chạy backup cục bộ thành công
	cfg := config.Config{DBPath: srcPath}
	if err := runBackup(ctx, cfg, backupFile); err != nil {
		t.Fatalf("runBackup() lỗi = %v", err)
	}

	// 2. Chạy lại vào đúng file đích đã tồn tại -> phải từ chối ghi đè
	if err := runBackup(ctx, cfg, backupFile); err == nil {
		t.Fatal("runBackup() phải từ chối khi file đích đã tồn tại")
	}

	// 3. Từ chối khi đang cấu hình remote Turso
	if err := runBackup(ctx, config.Config{DBURL: "libsql://demo.turso.io"}, filepath.Join(tmpDir, "x.db")); err == nil {
		t.Fatal("runBackup() phải từ chối ở chế độ Turso cloud")
	}

	// 4. Từ chối khi APP_DB_PATH nguồn không tồn tại (không âm thầm tạo DB rỗng rồi backup)
	missingSrc := filepath.Join(tmpDir, "does_not_exist.db")
	missingDst := filepath.Join(tmpDir, "should_not_be_created.db")
	if err := runBackup(ctx, config.Config{DBPath: missingSrc}, missingDst); err == nil {
		t.Fatal("runBackup() phải báo lỗi khi file DB nguồn không tồn tại")
	}
	if _, err := os.Stat(missingSrc); !os.IsNotExist(err) {
		t.Errorf("runBackup() không được tạo file nguồn %q khi nguồn không tồn tại", missingSrc)
	}
	if _, err := os.Stat(missingDst); !os.IsNotExist(err) {
		t.Errorf("runBackup() không được tạo file backup %q khi nguồn không tồn tại", missingDst)
	}

	// 5. Khôi phục: mở trực tiếp file backupFile như DB mới và đọc lại đúng công việc đã lưu
	restoredDB, err := storage.OpenDB(ctx, config.Config{DBPath: backupFile})
	if err != nil {
		t.Fatalf("mở file backup thất bại: %v", err)
	}
	defer func() { _ = restoredDB.Close() }()

	restoredStore := storage.NewSQLiteStorage(restoredDB)
	got, err := restoredStore.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("đọc lại công việc từ bản backup thất bại: %v", err)
	}
	if got != created {
		t.Errorf("dữ liệu khôi phục = %+v; mong muốn %+v", got, created)
	}
}

func TestRunCreateAdmin(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "admin.db")

	t.Setenv("APP_ADMIN_USERNAME", "super_admin")
	t.Setenv("APP_ADMIN_PASSWORD", "StrongPass#2026")

	username, err := runCreateAdmin(ctx, config.Config{DBPath: dbPath}, nil)
	if err != nil {
		t.Fatalf("runCreateAdmin() lỗi = %v", err)
	}
	if username != "super_admin" {
		t.Errorf("username = %q; mong muốn \"super_admin\"", username)
	}
}

func TestGzipAndServerTimingMiddleware(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "gzip.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	defer func() { _ = db.Close() }()

	inner := http.NewServeMux()
	inner.HandleFunc("GET /page", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(strings.Repeat("<h1>Danh sách công việc</h1>", 30)))
	})
	inner.HandleFunc("GET /redir", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/page", http.StatusSeeOther)
	})
	inner.HandleFunc("GET /attachments/123", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("raw-binary-payload"))
	})
	inner.HandleFunc("GET /tasks/events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(": connected\n\n"))
	})

	handler := buildRootHandler(db, inner, nil, defaultMaxBodyBytes)

	// 1. HTML nén gzip + có Vary + Server-Timing
	req := httptest.NewRequest(http.MethodGet, "/page", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /page status = %d; mong muốn 200", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Errorf("Content-Encoding = %q; mong muốn gzip", rec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Errorf("Vary = %q; mong muốn chứa Accept-Encoding", rec.Header().Get("Vary"))
	}
	if !strings.HasPrefix(rec.Header().Get("Server-Timing"), "app;dur=") {
		t.Errorf("Server-Timing = %q; mong muốn bắt đầu bằng app;dur=", rec.Header().Get("Server-Timing"))
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip.NewReader() lỗi = %v", err)
	}
	decoded, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !strings.Contains(string(decoded), "Danh sách công việc") {
		t.Errorf("giải nén gzip thất bại: err=%v body=%q", err, string(decoded))
	}

	// 2. Chuyển hướng 303 không gắn Content-Encoding: gzip
	reqRedir := httptest.NewRequest(http.MethodGet, "/redir", nil)
	reqRedir.Header.Set("Accept-Encoding", "gzip")
	recRedir := httptest.NewRecorder()
	handler.ServeHTTP(recRedir, reqRedir)
	if recRedir.Code != http.StatusSeeOther || recRedir.Header().Get("Content-Encoding") != "" {
		t.Errorf("303 redirect không được gắn Content-Encoding: status=%d ce=%q", recRedir.Code, recRedir.Header().Get("Content-Encoding"))
	}

	// 3. Tệp nhị phân (/attachments/) và SSE (/tasks/events) không bị nén gzip
	for _, p := range []string{"/attachments/123", "/tasks/events"} {
		rSkip := httptest.NewRequest(http.MethodGet, p, nil)
		rSkip.Header.Set("Accept-Encoding", "gzip")
		wSkip := httptest.NewRecorder()
		handler.ServeHTTP(wSkip, rSkip)
		if wSkip.Header().Get("Content-Encoding") != "" {
			t.Errorf("%s không được nén gzip, nhận Content-Encoding=%q", p, wSkip.Header().Get("Content-Encoding"))
		}
	}
}
