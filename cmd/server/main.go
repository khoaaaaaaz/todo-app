package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"todo-app/internal/auth"
	"todo-app/internal/config"
	"todo-app/internal/export"
	"todo-app/internal/service"
	"todo-app/internal/storage"
	"todo-app/internal/web"
)

const (
	defaultMaxBodyBytes   int64 = 1 << 20  // 1 MiB cho các route thường
	uploadMaxBodyBytes    int64 = 26 << 20 // 26 MiB cho multipart upload tối đa 5 tệp × 5 MiB + overhead
	healthCheckTimeout          = 3 * time.Second
	gracefulShutdownLimit       = 10 * time.Second
)

func main() {
	createAdmin := flag.Bool("create-admin", false, "khởi tạo tài khoản admin từ biến môi trường APP_ADMIN_USERNAME và APP_ADMIN_PASSWORD")
	backupPath := flag.String("backup", "", "sao lưu database SQLite cục bộ ra file đích (dùng VACUUM INTO)")
	flag.Parse()

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "lỗi cấu hình: %v\n", err)
		os.Exit(1)
	}

	logger := config.NewLogger(os.Stdout, cfg.LogLevel)

	switch {
	case *createAdmin:
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		user, err := runCreateAdmin(ctx, cfg, logger)
		if err != nil {
			fmt.Fprintf(os.Stderr, "không thể tạo quản trị viên: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Đã tạo tài khoản quản trị viên thành công: %s\n", user)

	case strings.TrimSpace(*backupPath) != "":
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := runBackup(ctx, cfg, *backupPath); err != nil {
			fmt.Fprintf(os.Stderr, "sao lưu thất bại: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Đã sao lưu cơ sở dữ liệu thành công tới: %s\n", *backupPath)

	default:
		if err := runServer(cfg, logger); err != nil {
			logger.Error("máy chủ dừng do lỗi", "error", err)
			os.Exit(1)
		}
	}
}

func runCreateAdmin(ctx context.Context, cfg config.Config, logger *slog.Logger) (string, error) {
	db, err := storage.OpenDB(ctx, cfg)
	if err != nil {
		return "", err
	}
	defer func() {
		_ = db.Close()
	}()

	authSvc := auth.NewService(db, auth.Options{
		SecureCookie: cfg.SecureCookie,
		Logger:       logger,
	})
	user, err := authSvc.CreateAdminFromEnv(ctx)
	if err != nil {
		return "", err
	}
	return user.Username, nil
}

// runBackup sao lưu cơ sở dữ liệu SQLite cục bộ ra file đích bằng VACUUM INTO.
// Từ chối ghi đè file đích đã tồn tại và từ chối chạy khi đang trỏ sang Turso cloud.
func runBackup(ctx context.Context, cfg config.Config, destPath string) error {
	if cfg.UseRemoteDB() {
		return errors.New("lệnh -backup chỉ hỗ trợ SQLite cục bộ; với Turso hãy dùng: turso db shell <ten-db> .dump > backup.sql")
	}

	destPath = strings.TrimSpace(destPath)
	if destPath == "" {
		return errors.New("đường dẫn file sao lưu không được để trống")
	}

	// Kiểm tra file SQLite nguồn phải tồn tại trước khi mở (tránh tự tạo DB rỗng rồi backup).
	srcInfo, err := os.Stat(cfg.DBPath)
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("không tìm thấy cơ sở dữ liệu nguồn %q", cfg.DBPath)
	}
	if err != nil {
		return fmt.Errorf("không thể kiểm tra cơ sở dữ liệu nguồn %q: %w", cfg.DBPath, err)
	}
	if srcInfo.IsDir() {
		return fmt.Errorf("đường dẫn cơ sở dữ liệu nguồn %q là thư mục, không phải tệp", cfg.DBPath)
	}

	absDest, err := filepath.Abs(destPath)
	if err != nil {
		return fmt.Errorf("đường dẫn sao lưu không hợp lệ: %w", err)
	}

	if _, err := os.Stat(absDest); err == nil {
		return fmt.Errorf("tệp sao lưu %q đã tồn tại, từ chối ghi đè", destPath)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("không thể kiểm tra tệp sao lưu %q: %w", destPath, err)
	}

	dir := filepath.Dir(absDest)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("không thể tạo thư mục sao lưu %q: %w", dir, err)
		}
	}

	db, err := storage.OpenDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer func() {
		_ = db.Close()
	}()

	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, absDest); err != nil {
		return fmt.Errorf("VACUUM INTO thất bại: %w", err)
	}
	return nil
}

func runServer(cfg config.Config, logger *slog.Logger) error {
	initCtx, initCancel := context.WithTimeout(context.Background(), 30*time.Second)
	db, err := storage.OpenDB(initCtx, cfg)
	initCancel()
	if err != nil {
		return fmt.Errorf("không thể khởi tạo cơ sở dữ liệu: %w", err)
	}
	defer func() {
		_ = db.Close()
	}()

	store := storage.NewSQLiteStorage(db)
	taskSvc := service.NewTaskService(store, nil, logger)
	authSvc := auth.NewService(db, auth.Options{
		SecureCookie: cfg.SecureCookie,
		Logger:       logger,
	})

	webSrv, err := web.NewServer(web.Options{
		TaskService:   taskSvc,
		AuthService:   authSvc,
		TrustProxy:    cfg.TrustProxy,
		SecureCookie:  cfg.SecureCookie,
		Logger:        logger,
		ExportHandler: export.NewHTTPHandler(nil),
	})
	if err != nil {
		return fmt.Errorf("không thể khởi tạo giao diện web: %w", err)
	}

	rootHandler := buildRootHandler(db, webSrv, logger, defaultMaxBodyBytes)
	httpSrv := newHTTPServer(cfg.Addr(), rootHandler)

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("máy chủ đang khởi động", "addr", cfg.Addr(), "config", cfg)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			return err
		}
		return nil
	case <-sigCtx.Done():
		logger.Info("nhận tín hiệu dừng, đang tắt máy chủ an toàn...")
		// Đóng các kết nối SSE đang mở trước khi Shutdown để không chờ hết 10s.
		webSrv.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), gracefulShutdownLimit)
		defer cancel()
		if err := httpSrv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("tắt máy chủ gặp lỗi: %w", err)
		}
		logger.Info("máy chủ đã tắt an toàn")
		return nil
	}
}

// newHTTPServer tạo http.Server kèm đầy đủ timeout chống Slowloris và kết nối treo.
func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

// buildRootHandler ghép /healthz (chạy SELECT 1) với webHandler, bọc bởi security headers,
// recovery chống lộ stack trace và giới hạn kích thước body (1 MiB mặc định, 26 MiB riêng cho route upload multipart).
func buildRootHandler(db *sql.DB, webHandler http.Handler, logger *slog.Logger, maxBodyBytes int64) http.Handler {
	return buildRootHandlerWithLimits(db, webHandler, logger, maxBodyBytes, uploadMaxBodyBytes)
}

func buildRootHandlerWithLimits(db *sql.DB, webHandler http.Handler, logger *slog.Logger, maxBodyBytes, uploadLimit int64) http.Handler {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if maxBodyBytes <= 0 {
		maxBodyBytes = defaultMaxBodyBytes
	}
	if uploadLimit <= 0 {
		uploadLimit = uploadMaxBodyBytes
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", handleHealthz(db, logger))
	mux.Handle("/", webHandler)

	var h http.Handler = mux
	h = maxBodyBytesMiddleware(maxBodyBytes, uploadLimit, h)
	h = gzipMiddleware(h)
	h = serverTimingMiddleware(h)
	h = recoverMiddleware(logger, h)
	h = securityHeadersMiddleware(h)
	return h
}

// handleHealthz kiểm tra kết nối cơ sở dữ liệu thật bằng SELECT 1 (không dùng PingContext
// vì driver libSQL có thể không chạm tới server Turso). Thành công trả 200, lỗi trả 503.
func handleHealthz(db *sql.DB, logger *slog.Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), healthCheckTimeout)
		defer cancel()

		var one int
		if err := db.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
			logger.Error("kiểm tra sức khỏe cơ sở dữ liệu thất bại", "error", err)
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("database unavailable\n"))
			return
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	}
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	const csp = "default-src 'self'; img-src 'self' blob:; form-action 'self'; frame-ancestors 'none'; base-uri 'self'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Content-Security-Policy", csp)
		next.ServeHTTP(w, r)
	})
}

func isMultipartUploadRequest(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if !strings.HasPrefix(ct, "multipart/form-data") {
		return false
	}
	p := r.URL.Path
	if p == "/tasks" {
		return true
	}
	if strings.HasPrefix(p, "/tasks/") && strings.HasSuffix(p, "/edit") {
		id := strings.TrimSuffix(strings.TrimPrefix(p, "/tasks/"), "/edit")
		return id != "" && !strings.Contains(id, "/")
	}
	return false
}

func maxBodyBytesMiddleware(defaultLimit, uploadLimit int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil {
			limit := defaultLimit
			if isMultipartUploadRequest(r) {
				limit = uploadLimit
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func recoverMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				// Theo tài liệu net/http, phải re-panic http.ErrAbortHandler để server hủy kết nối im lặng.
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				logger.Error("phát hiện panic trong HTTP handler", "method", r.Method, "path", r.URL.Path, "panic", rec)
				http.Error(w, "Đã xảy ra lỗi hệ thống, vui lòng thử lại sau.", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
