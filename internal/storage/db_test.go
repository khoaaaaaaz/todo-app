package storage

import (
	"context"
	"database/sql"
	"io/fs"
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

	// Kiểm tra đủ 6 bảng theo thiết kế (v2.0.0 gồm thêm task_attachments).
	wantTables := []string{"tasks", "task_attachments", "counters", "users", "sessions", "schema_migrations"}
	for _, table := range wantTables {
		var name string
		err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&name)
		if err != nil {
			t.Errorf("không tìm thấy bảng %q sau migration: %v", table, err)
		}
	}

	// Kiểm tra index idx_task_attachments_task_id đã được tạo.
	var idxName string
	if err := db.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='idx_task_attachments_task_id'`).Scan(&idxName); err != nil {
		t.Errorf("không tìm thấy index idx_task_attachments_task_id sau migration: %v", err)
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
	if count != 2 {
		t.Errorf("số dòng schema_migrations = %d; mong muốn 2", count)
	}
}

func TestMigrate_Upgrade001To002PreservesExistingTasks(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "upgrade_v1_to_v2.db")

	// Mở DB thô và chỉ chạy 001_init.sql để mô phỏng database v1.0.0 đã có dữ liệu thật.
	db, err := sql.Open("sqlite", buildLocalDSN(dbPath))
	if err != nil {
		t.Fatalf("sql.Open() lỗi = %v", err)
	}
	defer func() {
		_ = db.Close()
	}()
	db.SetMaxOpenConns(1)

	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (version TEXT PRIMARY KEY)`); err != nil {
		t.Fatalf("tạo schema_migrations lỗi = %v", err)
	}
	script001, err := fs.ReadFile(migrationsFS, "migrations/001_init.sql")
	if err != nil {
		t.Fatalf("đọc 001_init.sql lỗi = %v", err)
	}
	if err := applyMigration(ctx, db, "001_init.sql", string(script001)); err != nil {
		t.Fatalf("chạy 001_init.sql lỗi = %v", err)
	}

	// Chèn 1 công việc theo lược đồ cũ v1.0.0 (chưa có cột requester, department).
	if _, err := db.ExecContext(ctx, `
		INSERT INTO tasks (id, date, module, summary, detail, status, pic, updated_date, created_by, version)
		VALUES ('2026.12.29.001', '2026-12-29', 'Kế Toán', 'Dữ liệu cũ v1', 'Không được mất', 'Done', 'Khoa', '2026-12-29', 'admin', 3)
	`); err != nil {
		t.Fatalf("chèn task v1 lỗi = %v", err)
	}

	// Chạy Migrate() nâng cấp từ 001 -> 002.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() nâng cấp 001 -> 002 lỗi = %v", err)
	}

	// Kiểm tra đủ 2 migration đã được ghi nhận và gọi lần nữa vẫn lũy đẳng.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() lần 2 sau nâng cấp lỗi = %v", err)
	}
	var migCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&migCount); err != nil {
		t.Fatalf("đếm schema_migrations lỗi = %v", err)
	}
	if migCount != 2 {
		t.Fatalf("số dòng schema_migrations = %d; mong muốn 2", migCount)
	}

	// Đọc lại công việc cũ qua SQLiteStorage: không mất dữ liệu, requester/department mặc định rỗng.
	store := NewSQLiteStorage(db)
	got, err := store.Get(ctx, "2026.12.29.001")
	if err != nil {
		t.Fatalf("Get() task cũ sau nâng cấp lỗi = %v", err)
	}
	if got.Summary != "Dữ liệu cũ v1" || got.Version != 3 || got.CreatedBy != "admin" {
		t.Errorf("dữ liệu task cũ bị sai lệch sau migration 002: %+v", got)
	}
	if got.Requester != "" || got.Department != "" {
		t.Errorf("Requester/Department mặc định = (%q, %q); mong muốn rỗng", got.Requester, got.Department)
	}

	// Cập nhật bổ sung Requester & Department trên chính task cũ đó.
	got.Requester = "Chị Lan"
	got.Department = "Phòng Tài Chính"
	if err := store.Update(ctx, got); err != nil {
		t.Fatalf("Update() task cũ sau nâng cấp lỗi = %v", err)
	}
	updated, err := store.Get(ctx, got.ID)
	if err != nil {
		t.Fatalf("Get() sau Update lỗi = %v", err)
	}
	if updated.Requester != "Chị Lan" || updated.Department != "Phòng Tài Chính" || updated.Version != 4 {
		t.Errorf("task cũ sau khi cập nhật không khớp: %+v", updated)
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
