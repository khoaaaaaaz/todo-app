package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/tursodatabase/libsql-client-go/libsql"
	_ "modernc.org/sqlite"

	"todo-app/internal/config"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

var tuneRemoteTransportOnce sync.Once

// tuneRemoteHTTPTransport nâng giới hạn giữ kết nối HTTP/2 nhàn rỗi cho Turso
// (libsql-client-go dùng http.DefaultClient vốn mặc định MaxIdleConnsPerHost = 2).
func tuneRemoteHTTPTransport() {
	tuneRemoteTransportOnce.Do(func() {
		if tr, ok := http.DefaultTransport.(*http.Transport); ok {
			if tr.MaxIdleConns < 32 {
				tr.MaxIdleConns = 32
			}
			if tr.MaxIdleConnsPerHost < 16 {
				tr.MaxIdleConnsPerHost = 16
			}
			if tr.IdleConnTimeout == 0 || tr.IdleConnTimeout > 45*time.Second {
				tr.IdleConnTimeout = 45 * time.Second
			}
		}
	})
}

// OpenDB mở kết nối tới Turso libSQL (nếu cfg.UseRemoteDB() == true) hoặc SQLite cục bộ,
// sau đó tự động chạy toàn bộ SQL migration chưa áp dụng.
func OpenDB(ctx context.Context, cfg config.Config) (*sql.DB, error) {
	var (
		db  *sql.DB
		err error
	)

	if cfg.UseRemoteDB() {
		tuneRemoteHTTPTransport()
		dsn, err := buildRemoteDSN(cfg.DBURL, cfg.DBAuthToken)
		if err != nil {
			return nil, err
		}
		db, err = sql.Open("libsql", dsn)
		if err != nil {
			return nil, fmt.Errorf("không thể mở kết nối Turso libSQL: %w", err)
		}
		// Giữ pool kết nối vừa đủ và làm mới trước khi stream HTTP của Turso hết hạn nhàn rỗi.
		db.SetMaxOpenConns(10)
		db.SetMaxIdleConns(5)
		db.SetConnMaxIdleTime(25 * time.Second)
		db.SetConnMaxLifetime(5 * time.Minute)
	} else {
		if strings.TrimSpace(cfg.DBPath) == "" {
			return nil, errors.New("đường dẫn SQLite cục bộ (APP_DB_PATH) không được để trống")
		}
		dir := filepath.Dir(cfg.DBPath)
		if dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("không thể tạo thư mục chứa database %q: %w", dir, err)
			}
		}
		db, err = sql.Open("sqlite", buildLocalDSN(cfg.DBPath))
		if err != nil {
			return nil, fmt.Errorf("không thể mở file SQLite %q: %w", cfg.DBPath, err)
		}
		// SQLite cục bộ chỉ cho 1 writer tại một thời điểm; giới hạn 1 kết nối tránh lỗi SQLITE_BUSY.
		db.SetMaxOpenConns(1)
	}

	if err := Migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("chạy migration thất bại: %w", err)
	}

	return db, nil
}

// Migrate áp dụng tuần tự các file SQL trong thư mục migrations/ và ghi nhận vào bảng schema_migrations.
// Hàm có tính lũy đẳng (idempotent): gọi nhiều lần không chạy lại các migration đã áp dụng.
func Migrate(ctx context.Context, db *sql.DB) error {
	const createMigrationsTable = `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)`
	if _, err := db.ExecContext(ctx, createMigrationsTable); err != nil {
		return fmt.Errorf("không thể tạo bảng schema_migrations: %w", err)
	}

	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("không thể đọc thư mục migrations: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		version := entry.Name()

		applied, err := isMigrationApplied(ctx, db, version)
		if err != nil {
			return err
		}
		if applied {
			continue
		}

		content, err := fs.ReadFile(migrationsFS, "migrations/"+version)
		if err != nil {
			return fmt.Errorf("không thể đọc migration %q: %w", version, err)
		}

		if err := applyMigration(ctx, db, version, string(content)); err != nil {
			return err
		}
	}

	return nil
}

func isMigrationApplied(ctx context.Context, db *sql.DB, version string) (bool, error) {
	var found string
	err := db.QueryRowContext(ctx, `SELECT version FROM schema_migrations WHERE version = ?`, version).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("không thể kiểm tra trạng thái migration %q: %w", version, err)
	}
	return true, nil
}

func applyMigration(ctx context.Context, db *sql.DB, version, script string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction cho migration %q: %w", version, err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	for _, stmt := range splitSQLStatements(script) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("lỗi khi chạy migration %q: %w", version, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (version) VALUES (?)`, version); err != nil {
		return fmt.Errorf("không thể ghi nhận migration %q: %w", version, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit migration %q: %w", version, err)
	}
	return nil
}

func buildLocalDSN(dbPath string) string {
	slashPath := filepath.ToSlash(dbPath)
	return slashPath + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"
}

func buildRemoteDSN(dbURL, authToken string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(dbURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", errors.New("biến môi trường APP_DB_URL không phải URL hợp lệ")
	}
	if authToken != "" {
		q := parsed.Query()
		if q.Get("authToken") == "" {
			q.Set("authToken", authToken)
			parsed.RawQuery = q.Encode()
		}
	}
	return parsed.String(), nil
}

func splitSQLStatements(script string) []string {
	var cleanLines []string
	for _, line := range strings.Split(script, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "--") {
			continue
		}
		cleanLines = append(cleanLines, line)
	}

	joined := strings.Join(cleanLines, "\n")
	rawParts := strings.Split(joined, ";")
	stmts := make([]string, 0, len(rawParts))
	for _, part := range rawParts {
		if stmt := strings.TrimSpace(part); stmt != "" {
			stmts = append(stmts, stmt)
		}
	}
	return stmts
}
