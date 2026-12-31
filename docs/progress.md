# Tiến độ dự án (Progress Tracker)

Cập nhật sau mỗi bước hoàn thành.

## Tổng quan Giai đoạn 1 (`v1.0.0` — Phần 1 → 9)

| Phần | Nội dung | Trạng thái | Ghi chú / Checkpoint |
| :--- | :--- | :---: | :--- |
| **Phần 1** | Hoàn thiện tầng Model (`internal/model`) | **Hoàn thành** | Đã push lên `main` (`coverage: 100.0%`) |
| **Phần 2** | Nền tảng dự án, Cấu hình, Docs & GitHub CI (`internal/config`, `.github`) | **Hoàn thành** | Đã push lên `main` — GitHub Actions CI Xanh (PASS) |
| **Phần 3** | Storage — SQLite Local & Turso Cloud (`internal/storage`) | **Hoàn thành** | Đã merge PR `#1` (`feat/storage` → `main`), CI xanh, `TestTursoIntegration` PASS (3.51s) |
| **Phần 4** | Tầng Service (`internal/service`) | **Hoàn thành** | Đã merge `feat/service` → `main`, CI xanh (`coverage: 97.4%`) |
| **Phần 5** | Đăng nhập, Phiên & Quản lý người dùng (`internal/auth`) | **Hoàn thành** | Đã merge PR `#3` (`feat/auth` → `main`), CI xanh |
| **Phần 6** | Giao diện Web (`internal/web`) | **Hoàn thành** | Đã merge PR `#4` (`feat/web` → `main`), CI xanh |
| **Phần 7** | Export Excel `.xlsx` (`internal/export`) | **Hoàn thành** | Đã merge PR `#5` (`feat/export` → `main`), CI xanh |
| **Phần 8** | Sẵn sàng vận hành (`cmd/server/main.go`) | **Hoàn thành** | Đã push `main`, CI xanh, gắn tag `v1.0.0-rc1` |
| **Phần 9** | Deploy lên Render Free + Turso Free | **Hoàn thành** | Live tại `https://todo-maker.onrender.com` + Turso Singapore; bổ sung flash cookie 1 lần, SSE live update, tối ưu mobile |

## Tổng quan Giai đoạn 2 (`v2.0.0` — Phần 10 → 13, phát triển trên nhánh `v2`)

> **Quy tắc nhánh & deploy:** Tắt auto-deploy trên Render trước khi bắt đầu; dọn các nhánh cũ đã merge vào `main`, làm toàn bộ Phần 10 → 13 trên **1 nhánh `v2` duy nhất** (mỗi bước commit + push `v2` kiểm tra CI xanh); chỉ merge `v2` → `main` và deploy thủ công ở Phần 13 sau khi test migration `002` trên bản sao lưu Turso.

| Phần | Nội dung | Trạng thái | Ghi chú / Checkpoint |
| :--- | :--- | :---: | :--- |
| **Phần 10** | Thêm trường `Người yêu cầu` & `Phòng ban` (cạnh cột `Date`) | **Hoàn thành** | Nhánh `v2`: Xong Bước 10.1 (Model, Migration `002`, Storage, Service) & Bước 10.2 (Web 10 cột + lọc + Export `.xlsx` 10 cột) |
| **Phần 11** | `File đính kèm` kiểu Microsoft Teams (≤5 MiB/tệp, ≤5 tệp/việc) | **Hoàn thành** | Nhánh `v2`: Xong **11.1** (Model/Validator + lưu nguyên tử 1-tx + Turso 5 MiB PASS 5.83s), **11.2** (Service RBAC + `26 MiB` multipart + timeout + `GET /attachments/{id}`), & **11.3** (UI thẻ Teams, `DataTransfer`, đánh dấu xóa hoàn tác, Lightbox) |
| **Phần 12** | Dashboard thống kê theo `Module` & `Status` (riêng `admin`) | **Hoàn thành** | Nhánh `v2`: Xong **12.1** (`DashboardStats` + Service RBAC) & **12.2** (`/admin/dashboard` KPI, thanh tiến độ thuần CSS, ma trận `Module × Status` + `httptest`) |
| **Phần 13** | Nâng cấp UI Business Task App & Deploy `v2.0.0` | **Hoàn thành** | Đã test migration `002` trên bản sao Turso (`V2-06`), merge PR `#9` (`v2` → `main`), deploy thủ công lên Render Free + Turso Singapore và kiểm chứng live (`V2-07`, `FILE-06`, `V2-08`); gắn tag `v2.0.0` |
| **Tối ưu (`v2.0.1`)** | Tăng tốc `Danh sách` & Tạo/Sửa việc trên Render + Turso | **Hoàn thành** | 1 truy vấn `LEFT JOIN`, session cache 15s xóa tức thì, gộp lô đính kèm, tải song song, `?v=<hash>` + `ETag`/`immutable`, `gzip` & `Server-Timing` |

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

### Phần 4: Tầng Service (`internal/service`) — Hoàn thành
* **Bước 4.1 (Hoàn thành):**
  * Tạo `internal/service/task_service.go`: `TaskService` nhận `storage.Storage`, `now func() time.Time` (nhúng `time/tzdata`, mặc định `Asia/Ho_Chi_Minh`), và `*slog.Logger`. Truyền `actor model.User` theo từng lời gọi hàm (không lưu field) để an toàn đồng thời; gán mặc định `Date`, `Status=New`, `UpdatedDate`, `CreatedBy`, kiểm tra quyền bằng `model.CanAdd`/`CanModify`, chặn sửa `ID`/`CreatedBy`, ghi audit log.
  * Tạo `internal/service/task_service_test.go`: viết `mockStorage` trong RAM (an toàn `-race`), test đủ 3 vai trò (`viewer`/`member`/`admin` + user bị khóa), test đổi ngày UTC → giờ Việt Nam (UTC+7), test đầy đủ lỗi (`ErrForbidden`, `ErrInvalidInput`, `ErrNotFound`, `ErrConflict`, `ErrLimit`) và test gọi đồng thời nhiều goroutine.
* **GitHub Checkpoint:** Đã merge vào `main` và CI xanh.

### Phần 5: Đăng nhập, Phiên & Quản lý người dùng (`internal/auth`) — Hoàn thành
* **Bước 5.1 (Hoàn thành):**
  * Tạo `internal/auth/password.go` & `password_test.go`: băm mật khẩu bằng `crypto/pbkdf2` (PBKDF2-SHA256, 600.000 vòng, salt 16 byte từ `crypto/rand`), kiểm tra bằng `subtle.ConstantTimeCompare`, và `HashToken` dùng SHA-256 để chỉ lưu hash của session token vào DB.
* **Bước 5.2 (Hoàn thành):**
  * Tạo `internal/auth/ratelimit.go` & `ratelimit_test.go`: `LoginLimiter` chống brute-force & treo CPU PBKDF2 theo cả IP (`AllowIP`) và `username` (`IsUsernameBlocked`/`RecordLoginFailure`/`ResetUsername`, tự mở khóa sau `UserLockWindow`), có cơ chế dọn bộ nhớ định kỳ; `ClientIP`/`ClientIPWithHops` chống giả mạo `X-Forwarded-For` bằng cách đọc từ phải sang (chỉ khi `APP_TRUST_PROXY=true`).
* **Bước 5.3 (Hoàn thành):**
  * Tạo `internal/auth/auth.go` & `auth_test.go`: quản lý phiên bằng `rand.Text()` (DB chỉ lưu SHA-256), cookie `HttpOnly`/`Secure`/`SameSite=Lax`, xác thực luôn `JOIN` `sessions` + `users` (hiệu lực ngay khi đổi quyền/khóa), tự dọn phiên hết hạn, xóa phiên khi đăng xuất/đổi mật khẩu/khóa/reset mật khẩu, quản lý user cho `admin` (chống khóa/hạ quyền `admin` cuối cùng trong cùng 1 transaction), và `CreateAdminFromEnv` đọc `APP_ADMIN_USERNAME`/`APP_ADMIN_PASSWORD` không in/log mật khẩu.
* **GitHub Checkpoint:** Đã merge PR `#3` (`feat/auth` → `main`), CI xanh.

### Phần 6: Giao diện Web (`internal/web`) — Hoàn thành
* **Bước 6.1 (Hoàn thành):**
  * Tạo bộ giao diện `html/template` nhúng qua `embed` (`layout.html`, `login.html`, `tasks_list.html`, `task_detail.html`, `task_form.html`, `task_delete.html`, `change_password.html`, `users.html`, `error.html`) và CSS responsive (`static/style.css`).
  * Tạo `internal/web/templates.go` (`truncateRunes` cắt `Detail` theo `rune` không hỏng tiếng Việt, buffered render) và `internal/web/middleware.go` (`requireAuth`, `requireAdmin`, `http.CrossOriginProtection` chống CSRF) kèm `middleware_test.go`.
* **Bước 6.2 (Hoàn thành):**
  * Tạo `internal/web/server.go` & `handlers.go`: đăng ký đầy đủ route theo method trên `http.ServeMux` (Go 1.22+), bọc toàn bộ bằng `http.CrossOriginProtection`, xử lý Đăng nhập/Đăng xuất, Task CRUD + lọc + `version` ẩn chống sửa trùng `409`, Đổi mật khẩu, Quản lý user cho `admin`, ánh xạ mã thông báo flash cố định chống content spoofing, mọi `POST` thành công trả PRG `303 See Other`.
* **Bước 6.3 (Hoàn thành):**
  * Tạo `internal/web/server_test.go` dùng `net/http/httptest` test toàn diện: tài nguyên tĩnh, chặn chưa đăng nhập, đăng nhập/đăng xuất, PRG `303`, lọc tiếng Việt, lỗi `400`/`401`/`403`/`404`/`409`, đủ 3 vai trò (`viewer`/`member`/`admin`), quản lý user + chặn khóa admin cuối (`409`), CSRF cross-site (`403`), đổi mật khẩu hủy phiên cũ, và hook Export.
* **GitHub Checkpoint:** Đã merge PR `#4` (`feat/web` → `main`), CI xanh.

### Phần 7: Export Excel `.xlsx` (`internal/export`) — Hoàn thành
* **Bước 7.1 (Hoàn thành):**
  * Tạo `internal/export/xlsx.go`: `WriteXLSX(w io.Writer, tasks []model.Task)` xuất đủ 5 file chuẩn OOXML bằng `archive/zip`, 8 cột tiếng Anh (`A1`..`H1`), ô `inlineStr` có `xml:space="preserve"` khi có khoảng trắng đầu/cuối, `SanitizeXML10` lọc bỏ ký tự điều khiển XML 1.0 trước khi gọi `xml.EscapeText`, kiểm tra lỗi `zip.Writer.Close()`, và `NewHTTPHandler` gắn tên tệp `tasks_YYYYMMDD_HHMMSS.xlsx` theo giờ Việt Nam.
  * Tạo `internal/export/xlsx_test.go`: đọc lại bằng `zip.NewReader` & `xml.Unmarshal` xác minh đủ 5 file, tiếng Việt có dấu, `&`/`<`/`>`, ký tự điều khiển và lỗi `io.Writer`.
  * Gắn mặc định `export.NewHTTPHandler(nil)` vào route `GET /tasks/export` trong `internal/web/server.go` và thêm test end-to-end `TestWeb_DefaultXLSXExportEndToEnd`.
* **GitHub Checkpoint:** Đã merge PR `#5` (`feat/export` → `main`), CI xanh.

### Phần 8: Sẵn sàng vận hành (`cmd/server/main.go`) — Hoàn thành (chờ push CI & tag `v1.0.0-rc1`)
* **Bước 8.1 (Hoàn thành):**
  * Tạo `cmd/server/main.go`: cấu hình `http.Server` đủ 4 timeout (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`), giới hạn kích thước request `1 MiB` (`http.MaxBytesReader`), `recoverMiddleware` chống lộ stack trace (re-panic `http.ErrAbortHandler`), `securityHeadersMiddleware` (`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, CSP chặt `default-src 'self'`), graceful shutdown bằng `signal.NotifyContext` + `server.Shutdown`, endpoint `GET /healthz` chạy `SELECT 1` với timeout (`200` / `503`), cờ `-create-admin` và `-backup <file>` (`VACUUM INTO`, kiểm tra file nguồn tồn tại và từ chối ghi đè).
  * Tạo `cmd/server/main_test.go`: test `/healthz` (`200` & `503`), security headers, panic recovery, giới hạn kích thước body (`413` trên route web thật), timeouts, `-backup` + khôi phục dữ liệu thật, và `-create-admin`.
  * Cập nhật `README.md` hướng dẫn chạy local, tạo admin, backup local & Turso.
* **Bước 8.2 — Hoàn thiện review, UI & kiểm thử cục bộ (Hoàn thành):**
  * Vá toàn bộ 8 điểm review (trả `413` trên form quá lớn, chặn `-backup` với nguồn không tồn tại, `go mod tidy`, tăng `counters` nguyên tử với `RETURNING seq`, `POST /logout` xóa cookie ngay cả khi phiên hết hạn, chống dò `username` theo thời gian bằng dummy PBKDF2, thông báo lỗi ngày thuần tiếng Việt).
  * Thiết kế lại giao diện responsive (`style.css` + 9 template, cỡ chữ dễ đọc, vô hiệu hóa xuất Excel khi 0 việc, thông báo xanh tự mờ bằng pure CSS, sửa lỗi UTF-8 mojibake ở `layout.html`).
  * Bổ sung đủ 100% test tự động từ bảng kiểm thử QA (gồm `DB-04` concurrent `-race`, `WEB-03` SQLi, `AUTH-03`, `AUTH-08`, `ROLE-01..09`, `XLS-05`) và hoàn thành toàn bộ kiểm thử thủ công cục bộ.
* **GitHub Checkpoint:** Đã push lên `main`, CI xanh và gắn tag `v1.0.0-rc1`.

### Phần 9: Deploy lên Render Free + Turso Free — Hoàn thành
* **Bước 9.1 (Hoàn thành):**
  * Tạo `Dockerfile` multi-stage (`golang:1.27-alpine` build `CGO_ENABLED=0` → `alpine:3.21` kèm `ca-certificates` cho kết nối TLS tới Turso, `WORKDIR /data` và chạy dưới user không phải root `appuser`).
  * Tạo `.dockerignore` loại bỏ `.git`, `*.db*`, `.env*`, file binary khỏi Docker build context.
  * Cập nhật `README.md` hướng dẫn build Docker cục bộ (`BLD-04` PASS) và triển khai chi tiết lên Turso Free + Render Free (Singapore).
* **Bước 9.2 (Hoàn thành):**
  * Tạo DB Turso production (`todo-prod`, Singapore) và triển khai Web Service trên Render Free (Singapore) tại `https://todo-maker.onrender.com`, tạo `admin` qua `-create-admin`.
  * Kiểm tra thực tế **PROD-05** (giả mạo `X-Forwarded-For` trên Render) phát hiện Render xoay vòng IP load balancer nội bộ ở cuối `X-Forwarded-For` → nâng cấp `auth.ClientIP` ưu tiên `CF-Connecting-IP` / `True-Client-IP` khi `APP_TRUST_PROXY=true` và kiểm chứng trực tiếp trên Render trả `HTTP 429` trong ~600ms (chặn trước PBKDF2!).
* **GitHub Checkpoint:** Push cập nhật `docs/` lên `main`, xác nhận CI xanh và gắn tag phát hành chính thức **`v1.0.0`**.

---

## Nhật ký Giai đoạn 2 (`v2.0.0` — nhánh `v2`)

### Phần 10: Bổ sung trường `Người yêu cầu` & `Phòng ban` — Hoàn thành
* **Bước 10.1 (Hoàn thành):**
  * Cập nhật `internal/model/task.go` & `task_test.go`: thêm `Task.Requester` (`json:"requester"`) và `Task.Department` (`json:"department"`) ngay sau `Date` (cho phép trống).
  * Cập nhật `internal/model/filter.go` & `filter_test.go`: bổ sung lọc tùy chọn `Requester` và `Department` theo chuỗi con tiếng Việt không phân biệt hoa thường kết hợp `AND` (`coverage: 100.0%`).
  * Tạo migration `internal/storage/migrations/002_requester_department_attachments.sql`: thêm cột `requester`, `department` (`TEXT NOT NULL DEFAULT ''`) vào `tasks`, tạo bảng `task_attachments` (`ON DELETE CASCADE`) và index `idx_task_attachments_task_id`.
  * Cập nhật `internal/storage/sqlite_storage.go`, `db_test.go`, `sqlite_storage_test.go`, `turso_test.go`: lưu/đọc/sửa/lọc `requester` & `department`, bổ sung test nâng cấp trực tiếp từ `001 → 002` trên DB đã có task cũ (`TestMigrate_Upgrade001To002PreservesExistingTasks`, không mất dữ liệu).
  * Cập nhật `internal/service/task_service.go` & `task_service_test.go`: cắt khoảng trắng đầu/cuối cho `Requester` & `Department` ở `Add`/`Update` và kiểm thử đầy đủ (`coverage: 97.5%`).
* **Bước 10.2 (Hoàn thành):**
  * Cập nhật `internal/web/handlers.go`, `tasks_list.html`, `task_form.html`, `task_detail.html`, `style.css`: hiển thị 2 cột **`Người yêu cầu`** và **`Phòng ban`** ngay sau cột `Date`, bổ sung 2 ô nhập trong form Thêm/Sửa (lưới 3 cột gọn gàng) và 2 ô lọc tiếng Việt (tự truyền vào link Xuất Excel).
  * Cập nhật `internal/export/xlsx.go` & `xlsx_test.go`: xuất đủ 10 cột (`A`..`J`, có `Người yêu cầu` & `Phòng ban` ngay sau `Date`, `coverage: 80.0%`).
  * Bổ sung kiểm thử `httptest` trong `middleware_test.go` & `server_test.go` kiểm tra đúng thứ tự 10 cột, CRUD + lọc tiếng Việt + xuất Excel (`coverage: 79.5%`).
* **GitHub Checkpoint:** Đã commit + push Phần 10 lên nhánh `v2` và CI xanh.

### Phần 11: File đính kèm (`File đính kèm`) kiểu Microsoft Teams — Hoàn thành
* **Bước 11.1 (Hoàn thành):**
  * Cập nhật `internal/model/errors.go`: thêm `ErrFileTooLarge`, `ErrUnsupportedFileType`, `ErrTooManyAttachments`.
  * Tạo `internal/model/attachment.go` & `attachment_test.go`: struct `Attachment` (`Data` gắn `json:"-"`), `MaxAttachmentSize = 5 MiB`, `MaxAttachmentsPerTask = 5`, `SanitizeFilename`, và `ValidateAttachment` kiểm tra chặt cả phần mở rộng lẫn magic bytes (`PNG`, `JPEG`, `PDF`, `DOC`/`XLS` OLE2, `DOCX` chứa `word/document.xml`, `XLSX` chứa `xl/workbook.xml`; chặn mọi tệp giả mạo đuôi và cấm SVG/HTML/JS/EXE/SH; `coverage: 98.7%`).
  * Cập nhật `internal/storage/storage.go`, `sqlite_storage.go`, tạo `attachment_storage.go` & `attachment_storage_test.go`: giao diện `AttachmentStorage` với `AddWithAttachments`, `UpdateWithAttachments` (lưu nguyên tử trong 1 transaction, kiểm tra toàn bộ tệp trước khi ghi, chống xóa chéo tệp của việc khác, giữ giới hạn 5 tệp/việc, tăng `version` & rollback khi gặp lỗi/`ErrConflict`), `ListAttachments` & `CountAttachmentsByTask` (không đọc cột `data` BLOB), `GetAttachment` (`coverage: 83.1%`).
  * Mở rộng `internal/storage/turso_test.go`: đã chạy `TestTursoIntegration` **PASS (5.83s)** trên database Turso thật (`todo-test`, Singapore), xác minh migration `002`, lưu/đọc chính xác từng byte tệp PDF **đúng 5 MiB** và `ON DELETE CASCADE` hoạt động ổn định trên cloud.
* **Bước 11.2 (Hoàn thành):**
  * Cập nhật `internal/service/task_service.go` & `task_service_test.go`: thêm `AddWithAttachments`, `UpdateWithAttachments`, `ListAttachments`, `GetAttachment`, `CountAttachmentsByTask` với kiểm tra RBAC (`CanAdd`, `CanModify`, `canRead`), validate tệp và audit log (`attachments_added`, `attachments_removed`; `coverage: 89.6%`).
  * Cập nhật `cmd/server/main.go` & `main_test.go`: giữ `1 MiB` cho route thường, nâng riêng `26 MiB` cho `multipart/form-data` tại `/tasks` & `/tasks/{id}/edit`, cập nhật CSP thêm `img-src 'self' blob:`, kiểm chứng SSE vẫn chạy ổn qua toàn bộ middleware & timeouts.
  * Cập nhật `internal/web/server.go`, `templates.go`, `handlers.go` & `server_test.go`: `POST /tasks` & `POST /tasks/{id}/edit` hỗ trợ cả `multipart/form-data` (kèm `io.LimitReader`, `remove_attachment`, nới timeout bằng `http.ResponseController`) lẫn `application/x-www-form-urlencoded`; thêm `GET /attachments/{id}` (`inline` cho PNG/JPEG/PDF, `attachment` cho Word/Excel & `?download=1`, `nosniff`, RFC 5987 filename tiếng Việt; `coverage: 78.5%`).
* **Bước 11.3 (Hoàn thành):**
  * Cập nhật `internal/web/templates/task_form.html`, `task_detail.html`, `tasks_list.html`, `layout.html`, `templates.go`: bổ sung form `enctype="multipart/form-data"` kèm khu vực kéo-thả & danh sách **thẻ tệp đính kèm kiểu Microsoft Teams** (biểu tượng màu theo `PDF`/`DOC`/`XLS`/`IMG`, ảnh thu nhỏ PNG/JPEG, nút `×` đánh dấu xóa có thể hoàn tác cho tệp đã lưu, xem trực tiếp PDF/ảnh & tải xuống ở trang Chi tiết, hộp thoại Lightbox phóng to ảnh, huy hiệu số tệp đính kèm trên bảng Danh sách; hoàn toàn không dùng inline style/script để tuân thủ CSP).
  * Cập nhật `internal/web/static/app.js` & `style.css`: cộng dồn tệp qua nhiều lần chọn bằng `DataTransfer`, xem trước ảnh vừa chọn qua `URL.createObjectURL` (tự giải phóng bộ nhớ `revokeObjectURL`), pre-validate định dạng/dung lượng/số lượng, hoàn tác đánh dấu xóa, và Lightbox hỗ trợ phím `Esc`/bấm nền đóng.
  * Bổ sung test giao diện & kiểm tra không vi phạm CSP trong `middleware_test.go` và `server_test.go`.
* **GitHub Checkpoint:** Đã commit + push trọn gói Phần 11 lên nhánh `v2` (`9ce6aa5`) và CI xanh.

### Phần 12: Dashboard thống kê cho `admin` (`/admin/dashboard`) — Hoàn thành
* **Bước 12.1 (Hoàn thành):**
  * Tạo `internal/model/dashboard.go` & `dashboard_test.go`: định nghĩa `DashboardStats`, `StatusSummary`, `ModuleStatusRow`, `UncategorizedModule` (`"Chưa phân loại"`), và hàm thuần túy `BuildDashboardStats(tasks)` tổng hợp KPI, phân bổ 6 trạng thái, gom nhóm Module tiếng Việt không phân biệt hoa thường (xếp giảm dần theo tổng, nhóm trống xếp cuối), tổng số Module & Phòng ban và tỷ lệ hoàn thành (`%`).
  * Cập nhật `internal/service/task_service.go` & `task_service_test.go`: thêm `TaskService.Dashboard(ctx, actor)` bắt buộc kiểm tra `model.CanManageUsers(actor)` (chỉ `admin`, chặn `viewer`/`member`/user bị khóa bằng `model.ErrForbidden` + ghi log cảnh báo).
* **Bước 12.2 (Hoàn thành):**
  * Đăng ký route `GET /admin/dashboard` bọc `withAdmin` trong `internal/web/server.go`, thêm `handleDashboard` trong `handlers.go`, thêm helper `queryEscape`/`formatPct` trong `templates.go` và liên kết **Dashboard** chỉ hiển thị cho `admin` trên `layout.html`.
  * Tạo `internal/web/templates/dashboard.html` & kiểu dáng trong `style.css`: hàng 5 thẻ KPI tóm tắt, khối phân bổ theo `Status` dùng `<progress>` thuần CSS (0 inline style, tuân thủ CSP chặt), và bảng ma trận **`Module × Status`** (bấm Module hoặc từng ô số liệu lọc thẳng sang `/tasks?...`).
  * Bổ sung kiểm thử `dashboard.html` trong `middleware_test.go` và `TestWeb_AdminDashboardAccessAndStats` trong `server_test.go` (`303` chưa đăng nhập, `403` cho `viewer`/`member`, `200` + số liệu & link lọc cho `admin`).
* **GitHub Checkpoint:** Đã commit + push trọn gói Phần 12 lên nhánh `v2` (`90d1442`) và CI xanh.

### Phần 13: Hoàn thiện Business Task App & Deploy `v2.0.0` — Hoàn thành
* **Bước 13.1 — Tinh chỉnh UI Business Task App, Refactor & Phủ 100% Test Case tự động `v2` (Hoàn thành):**
  * Tinh chỉnh giao diện kiểu Todoist/ClickUp + Google Drive trong `layout.html`, `tasks_list.html`, `task_form.html`, `task_detail.html`, `dashboard.html`, `templates.go`, `handlers*.go`, `static/*.js`, `static/*.css`: highlight tab đang mở (`.nav-link-active`), thay icon tệp gọn đẹp, thu gọn nút **Thêm tệp** trong form và mở hộp thoại kéo-thả giữa màn hình kiểu Google Drive (`#att-upload-modal`), bộ chọn lịch tiếng Việt `DD / MM / YYYY` (`datepicker.js`), hiển thị mọi tệp đính kèm kể cả ảnh dưới dạng thẻ icon gọn gàng (`IMG`/`PDF`/`DOC`/`XLS`, bấm vào mới mở Lightbox cỡ lớn `1320px/95vw` kèm nút zoom `100%`), tinh gọn bảng Danh sách (ẩn cột `ID` trên bảng web — vẫn giữ trong trang Chi tiết & Excel 10 cột, bỏ khung màu thừa và giảm đậm để dễ đọc) không bị cắt ngang trên Full HD, bỏ dòng phụ thừa trên Dashboard, và vá bố cục responsive cho điện thoại.
  * Tái cấu trúc mã nguồn (Refactor) cho dễ đọc và dễ bảo trì: tách `app.js` (845 dòng) → 4 module JS độc lập (`app.js`, `attachments.js`, `lightbox.js`, `datepicker.js`); tách `style.css` (2.263 dòng) → 3 stylesheet (`style.css`, `components.css`, `dashboard.css`); tách `internal/web/handlers.go` (868 dòng) → 5 file theo nghiệp vụ (`handlers.go`, `handlers_auth.go`, `handlers_tasks.go`, `handlers_attachments.go`, `handlers_admin.go`, gom trùng lặp `taskFromValues` & `readMultipartAttachments`); tách `internal/auth/auth.go` (681 dòng) → `auth.go` + `users.go` (gom trùng lặp `ensureNotLastActiveAdminTx`). Toàn bộ file Go và JS không còn file nào vượt 360 dòng.
  * Rà soát toàn bộ 42 test case `v2` trong `test_case_todo_app_v2.xlsx` và bổ sung đủ 100% test tự động + vá kiểm toán tổng thể (chuyển `README.md` về UTF-8 không BOM, kiểm tra `CanModify` trước khi đọc multipart 26 MiB, chia lô `CountAttachmentsByTask` tối đa 200 ID, giữ đồng bộ `DataTransfer` khi bấm Cancel & khóa nút Lưu khi đang upload).
* **Bước 13.2 — Nâng cấp Turso, Merge & Deploy `v2.0.0` (Hoàn thành):**
  * Chạy thử migration `002` trên bản sao `todo-prod` ở Turso (`V2-06`): giữ nguyên 100% dữ liệu `v1.0.0`, không mất công việc hay tài khoản cũ.
  * Merge PR `#9` (`v2` → `main`), CI xanh, triển khai thủ công lên Render Free (`https://todo-maker.onrender.com`) + Turso Singapore (`todo-prod`) và kiểm chứng trực tiếp (`V2-07`, `FILE-06`, `V2-08`).
* **GitHub Checkpoint:** Cập nhật `README.md`, `docs/progress.md`, `docs/structure.md` trên `main` và gắn tag phát hành chính thức **`v2.0.0`**.

### Tối ưu hiệu năng sau phát hành (`v2.0.1` — Render Free + Turso Cloud) — Hoàn thành
* **Giảm số vòng gọi mạng Turso:**
  * Gộp truy vấn trang **Danh sách** (`/tasks`) thành 1 truy vấn SQL `LEFT JOIN` duy nhất (`ListWithAttachmentCounts`, chỉ quét index `idx_task_attachments_task_id`, không đọc BLOB).
  * Bổ sung bộ đệm phiên ngắn hạn 15s trong `internal/auth` (`cacheEpoch` chống race, tự nạp sau `Login`, xóa tức thì khi `Logout`/`ChangePassword`/`UpdateUserRole`/`SetUserDisabled`/`ResetPassword`), cắt 3–4 vòng gọi xác thực dư thừa khi chuyển trang, mở SSE và tạo việc mới.
  * Tải song song `Get` + `ListAttachments` trên trang Chi tiết & Sửa; bỏ truy vấn `Get` trùng lặp cho form Sửa ≤ 1 MiB (vẫn chặn `viewer` tức thì và giữ lớp bảo vệ upload > 1 MiB).
  * Gộp lô nhiều tệp đính kèm thành 1 câu lệnh `INSERT` (ngưỡng 4 MiB/lô để an toàn trên Turso) và 1 câu lệnh `DELETE ... WHERE id IN (...)`.
  * Tối ưu kết nối HTTP/2 giữ ấm cho Turso (`MaxIdleConnsPerHost=16`, `SetMaxOpenConns(10)`, `SetConnMaxIdleTime(25s)`).
* **Tối ưu truyền tải trình duyệt:**
  * Gắn mã băm nội dung `?v=<sha256-8>`, `ETag`, `304 Not Modified` và `Cache-Control: public, max-age=31536000, immutable` cho toàn bộ `/static/*` (xóa 7 lần tải CSS/JS mỗi lần chuyển trang).
  * Bổ sung `gzipMiddleware` (`gzip.BestSpeed` + `sync.Pool`, bỏ qua SSE và tệp nén sẵn) và `serverTimingMiddleware` (`Server-Timing: app;dur=...`) trong `cmd/server/middleware.go`.
  * Trì hoãn nhẹ 150ms mở `EventSource("/tasks/events")` để trình duyệt vẽ xong trang Danh sách trước.
