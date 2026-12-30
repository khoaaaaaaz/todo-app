package storage

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"todo-app/internal/config"
)

func TestOpenDB_LocalSQLiteAndMigrations(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "nested", "tasks.db")

	db, err := OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	defer func() {
		_ = db.Close()
	}()

	// Kiểm tra đủ 5 bảng theo thiết kế.
	wantTables := []string{"tasks", "counters", "users", "sessions", "schema_migrations"}
	for _, table := range wantTables {
		var name string
		err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("không tìm thấy bảng %q sau migration: %v", table, err)
		}
	}

	// Kiểm tra PRAGMA foreign_keys đã bật.
	var fk int
	if err := db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatalf("kiểm tra PRAGMA foreign_keys lỗi = %v", err)
	}
	if fk != 1 {
		t.Errorf("PRAGMA foreign_keys = %d; mong muốn 1", fk)
	}

	// Kiểm tra PRAGMA journal_mode là WAL.
	var journalMode string
	if err := db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("kiểm tra PRAGMA journal_mode lỗi = %v", err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Errorf("PRAGMA journal_mode = %q; mong muốn wal", journalMode)
	}

	// Kiểm tra Migrate có tính lũy đẳng (gọi lần 2 không lỗi và không chèn trùng).
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() lần 2 lỗi = %v", err)
	}
	var count int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&count); err != nil {
		t.Fatalf("đếm schema_migrations lỗi = %v", err)
	}
	if count != 1 {
		t.Errorf("số dòng schema_migrations = %d; mong muốn 1", count)
	}
}

func TestOpenDB_EmptyLocalPath(t *testing.T) {
	if _, err := OpenDB(context.Background(), config.Config{}); err == nil {
		t.Fatal("OpenDB() với DBPath rỗng phải trả lỗi")
	}
}

func TestOpenDB_InvalidRemoteURL(t *testing.T) {
	_, err := OpenDB(context.Background(), config.Config{
		DBURL: "not-a-valid-url",
	})
	if err == nil {
		t.Fatal("OpenDB() với APP_DB_URL không hợp lệ phải trả lỗi")
	}
}

func TestBuildRemoteDSN(t *testing.T) {
	tests := []struct {
		name    string
		dbURL   string
		token   string
		want    string
		wantErr bool
	}{
		{
			name:  "thêm authToken vào URL chưa có query",
			dbURL: "libsql://todo-demo.turso.io",
			token: "secret-123",
			want:  "libsql://todo-demo.turso.io?authToken=secret-123",
		},
		{
			name:  "giữ nguyên authToken nếu URL đã có sẵn",
			dbURL: "libsql://todo-demo.turso.io?authToken=existing",
			token: "ignored",
			want:  "libsql://todo-demo.turso.io?authToken=existing",
		},
		{
			name:  "không có token vẫn giữ URL sạch",
			dbURL: "libsql://todo-demo.turso.io",
			token: "",
			want:  "libsql://todo-demo.turso.io",
		},
		{
			name:    "lỗi - thiếu scheme/host",
			dbURL:   "todo-demo.turso.io",
			token:   "abc",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := buildRemoteDSN(tc.dbURL, tc.token)
			if (err != nil) != tc.wantErr {
				t.Fatalf("buildRemoteDSN() lỗi = %v; wantErr = %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("buildRemoteDSN() = %q; mong muốn %q", got, tc.want)
			}
		})
	}
}

func TestSplitSQLStatements(t *testing.T) {
	script := `
-- comment đầu file
CREATE TABLE a (id INT);

-- comment giữa
CREATE TABLE b (id INT);
`
	got := splitSQLStatements(script)
	if len(got) != 2 {
		t.Fatalf("splitSQLStatements() trả %d câu lệnh; mong muốn 2: %v", len(got), got)
	}
	if got[0] != "CREATE TABLE a (id INT)" || got[1] != "CREATE TABLE b (id INT)" {
		t.Errorf("splitSQLStatements() = %#v", got)
	}
}
