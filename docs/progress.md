# Tiến độ dự án (Progress Tracker)

Cập nhật sau mỗi bước hoàn thành.

## Tổng quan 9 phần

| Phần | Nội dung | Trạng thái | Ghi chú / Checkpoint |
| :--- | :--- | :---: | :--- |
| **Phần 1** | Hoàn thiện tầng Model (`internal/model`) | **Hoàn thành** | Đã push lên `main` (`coverage: 100.0%`) |
| **Phần 2** | Nền tảng dự án, Cấu hình, Docs & GitHub CI (`internal/config`, `.github`) | **Hoàn thành** | Đã push lên `main` — GitHub Actions CI Xanh (PASS) |
| **Phần 3** | Storage — SQLite Local & Turso Cloud (`internal/storage`) | **Hoàn thành** | Đã merge PR `#1` (`feat/storage` → `main`), CI xanh, `TestTursoIntegration` PASS (3.51s) |
| **Phần 4** | Tầng Service (`internal/service`) | **Hoàn thành (chờ push CI)** | Xong `TaskService` + Mock Storage + test phân quyền, múi giờ VN, concurrency |
| **Phần 5** | Đăng nhập, Phiên & Quản lý người dùng (`internal/auth`) | Chưa làm | PBKDF2, rate-limit theo IP & username, session JOIN user |
| **Phần 6** | Giao diện Web (`internal/web`) | Chưa làm | `html/template`, PRG `303`, CSRF `http.CrossOriginProtection` |
| **Phần 7** | Export Excel `.xlsx` (`internal/export`) | Chưa làm | OOXML thuần Go với `archive/zip` & lọc ký tự điều khiển XML 1.0 |
| **Phần 8** | Sẵn sàng vận hành (`cmd/server/main.go`) | Chưa làm | Timeouts, security headers, `/healthz` (`SELECT 1`), `-backup` |
| **Phần 9** | Deploy lên Render Free + Turso Free | Chưa làm | Multi-stage `Dockerfile`, Turso Singapore, Render Singapore |

---

## Nhật ký chi tiết từng bước

### Phần 1: Tầng Model (`internal/model`) — Hoàn thành
* **Bước 1.1:** Khởi tạo Git (`main`), tạo `.gitignore`, đổi module `go.mod` sang `todo-app`; sửa lỗi chính tả `Waiting`/`Cancel`, đổi `UpdatedDate`, thêm `CreatedBy` & `Version` vào `Task`; bổ sung 5 sentinel errors tiếng Việt (`ErrNotFound`, `ErrForbidden`, `ErrConflict`, `ErrLimit`, `ErrInvalidInput`) và bọc lỗi với `%w`.
* **Bước 1.2:** Tạo `internal/model/user.go` & `user_test.go` (`Role`, `User`, `NormalizeUsername`, `ValidateUsername`, `ValidatePassword`, `CanAdd`, `CanModify`, `CanManageUsers`); thêm `.gitattributes` ép `LF` cho file `.go`.
* **GitHub Checkpoint:** Đã push lên `https://github.com/khoaaaaaaz/todo-app.git` (`main`).

### Phần 2: Nền tảng dự án, Cấu hình & GitHub CI — Hoàn thành
* **Bước 2.1 (Hoàn thành):**
  * Tạo `README.md`, `docs/progress.md`, `docs/structure.md`.
  * Tạo `internal/config/config.go` & `config_test.go`: đọc cấu hình từ biến môi trường (`PORT`, `APP_DB_PATH`, `APP_DB_URL`, `APP_DB_AUTH_TOKEN`, `APP_SECURE_COOKIE`, `APP_TRUST_PROXY`, `APP_LOG_LEVEL`), thiết lập `log/slog` JSON handler kèm cơ chế ẩn bí mật (`LogValue()` + `ReplaceAttr`).
* **Bước 2.2 (Hoàn thành):**
  * Tạo `.github/workflows/ci.yml` tự động chạy trên `ubuntu-latest` khi push/PR vào `main`: `gofmt -l .`, `go vet ./...`, `go test -v -race -cover ./...`, và `govulncheck ./...` (với quyền tối thiểu `contents: read` và `concurrency` hủy run cũ).
* **GitHub Checkpoint:** Đã push lên `main` và GitHub Actions CI báo **Xanh (PASS)**.

### Phần 3: Storage — SQLite Local & Turso Cloud (`internal/storage`) — Hoàn thành
* **Bước 3.1 (Hoàn thành):**
  * Cài và ghim phiên bản `modernc.org/sqlite` và `github.com/tursodatabase/libsql-client-go/libsql` trong `go.mod` (chỉ import driver trong `db.go` để dễ thay thế).
  * Tạo `internal/storage/migrations/001_init.sql` định nghĩa 5 bảng (`tasks`, `counters`, `users`, `sessions`, và `schema_migrations` do migrator quản lý).
  * Tạo `internal/storage/db.go` & `db_test.go`: hàm `OpenDB(ctx, cfg)` tự rẽ nhánh SQLite cục bộ (DSN PRAGMA `foreign_keys`, `WAL`, `busy_timeout`, `SetMaxOpenConns(1)`) hoặc Turso libSQL, và `Migrate(ctx, db)` dùng `embed.FS` chạy lũy đẳng (idempotent).
* **Bước 3.2 (Hoàn thành):**
  * Tạo `internal/storage/storage.go` định nghĩa interface `Storage` (`Add`, `Get`, `Update`, `Delete`, `List`).
  * Tạo `internal/storage/sqlite_storage.go` triển khai `SQLiteStorage`: dùng tham số `?` chống SQL Injection, cấp ID theo `counters` trong transaction (chặn vượt 999 trả `ErrLimit` không tăng bộ đếm), Optimistic Locking phân biệt chính xác `ErrConflict` và `ErrNotFound`, xóa không tái sử dụng ID, lọc `Date`/`Status` bằng SQL và lọc `Module` tiếng Việt có dấu bằng `model.Filter.Match`, sắp xếp `ORDER BY id DESC`.
  * Tạo `internal/storage/sqlite_storage_test.go`: Unit Test đầy đủ bằng `t.TempDir()`.
* **Bước 3.3 (Hoàn thành):**
  * Tạo `internal/storage/turso_test.go`: đã chạy `TestTursoIntegration` **PASS (3.51s)** trên database Turso thật (`todo-test`, region Singapore), xác nhận `OpenDB`, `SELECT 1`, `Migrate` lũy đẳng và đủ 5 hàm CRUD hoạt động chính xác trên cloud.
* **GitHub Checkpoint:** Đã mở PR `#1` (`feat/storage` → `main`), CI xanh và merge vào `main`.

### Phần 4: Tầng Service (`internal/service`) — Hoàn thành (chờ push CI)
* **Bước 4.1 (Hoàn thành):**
  * Tạo `internal/service/task_service.go`: `TaskService` nhận `storage.Storage`, `now func() time.Time` (nhúng `time/tzdata`, mặc định `Asia/Ho_Chi_Minh`), và `*slog.Logger`. Truyền `actor model.User` theo từng lời gọi hàm (không lưu field) để an toàn đồng thời; gán mặc định `Date`, `Status=New`, `UpdatedDate`, `CreatedBy`, kiểm tra quyền bằng `model.CanAdd`/`CanModify`, chặn sửa `ID`/`CreatedBy`, ghi audit log.
  * Tạo `internal/service/task_service_test.go`: viết `mockStorage` trong RAM (an toàn `-race`), test đủ 3 vai trò (`viewer`/`member`/`admin` + user bị khóa), test đổi ngày UTC → giờ Việt Nam (UTC+7), test đầy đủ lỗi (`ErrForbidden`, `ErrInvalidInput`, `ErrNotFound`, `ErrConflict`, `ErrLimit`) và test gọi đồng thời nhiều goroutine.
* **GitHub Checkpoint:** Commit + push lên GitHub (nhánh `feat/service` hoặc `main`), xác nhận CI xanh trước khi sang Phần 5.
