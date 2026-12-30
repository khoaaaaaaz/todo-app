package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		"Content-Security-Policy": "default-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'self'",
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
