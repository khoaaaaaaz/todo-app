# Tiến độ dự án (Progress Tracker)

Cập nhật sau mỗi bước hoàn thành.

## Tổng quan 9 phần

| Phần | Nội dung | Trạng thái | Ghi chú / Checkpoint |
| :--- | :--- | :---: | :--- |
| **Phần 1** | Hoàn thiện tầng Model (`internal/model`) | **Hoàn thành** | Đã push lên `main` (`coverage: 100.0%`) |
| **Phần 2** | Nền tảng dự án, Cấu hình, Docs & GitHub CI (`internal/config`, `.github`) | **Hoàn thành (chờ push CI)** | Xong Bước 2.1 & 2.2 (`coverage: 100.0%`); sẵn sàng push kiểm tra GitHub Actions |
| **Phần 3** | Storage — SQLite Local & Turso Cloud (`internal/storage`) | Chưa làm | Gồm test cục bộ `t.TempDir()` + test tích hợp Turso thật |
| **Phần 4** | Tầng Service (`internal/service`) | Chưa làm | Nghiệp vụ, múi giờ `Asia/Ho_Chi_Minh`, audit log |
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

### Phần 2: Nền tảng dự án, Cấu hình & GitHub CI — Hoàn thành (chờ xác nhận CI)
* **Bước 2.1 (Hoàn thành):**
  * Tạo `README.md`, `docs/progress.md`, `docs/structure.md`.
  * Tạo `internal/config/config.go` & `config_test.go`: đọc cấu hình từ biến môi trường (`PORT`, `APP_DB_PATH`, `APP_DB_URL`, `APP_DB_AUTH_TOKEN`, `APP_SECURE_COOKIE`, `APP_TRUST_PROXY`, `APP_LOG_LEVEL`), thiết lập `log/slog` JSON handler kèm cơ chế ẩn bí mật (`LogValue()` + `ReplaceAttr`).
* **Bước 2.2 (Hoàn thành):**
  * Tạo `.github/workflows/ci.yml` tự động chạy trên `ubuntu-latest` khi push/PR vào `main`: `gofmt -l .`, `go vet ./...`, `go test -v -race -cover ./...`, và `govulncheck ./...` (với quyền tối thiểu `contents: read` và `concurrency` hủy run cũ).
* **GitHub Checkpoint:** Push Phần 2 lên `main` và xác nhận tab **Actions** trên GitHub báo **Xanh (PASS)** trước khi sang Phần 3.
