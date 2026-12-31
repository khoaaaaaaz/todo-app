# Cấu trúc dự án (Project Structure)

Tài liệu này phản ánh cấu trúc thực tế hiện có trong repository và vai trò của từng thành phần. Được cập nhật sau mỗi bước.

## Luồng phụ thuộc kiến trúc (mục tiêu)

```text
web (HTML/CSS + PRG + CSRF) → service (quyền, nghiệp vụ, audit log) → storage.Storage → SQLiteStorage (local sqlite / Turso libsql)
web → auth (rate-limit, PBKDF2, session JOIN user) → bảng users, sessions
mọi tầng → model (domain types, validation, RBAC, sentinel errors)
cmd/server → config (env vars, structured logger log/slog)
```

## Cây thư mục hiện tại

```text
todo-app/
├── .github/
│   └── workflows/
│       └── ci.yml              # GitHub Actions CI: gofmt, go vet, go test -race -cover, govulncheck
├── .dockerignore               # Chặn đưa .git, *.db, .env, binary vào Docker build context
├── .gitattributes              # Ép chuẩn xuống dòng LF cho *.go và *.sh (tránh lỗi gofmt trên CI Linux)
├── .gitignore                  # Chặn commit *.db, .env, file binary build
├── Dockerfile                  # Multi-stage build (golang:1.27-alpine CGO_ENABLED=0 -> alpine:3.21 + ca-certificates + non-root)
├── README.md                   # Tổng quan, chạy local, backup local/Turso, và hướng dẫn deploy Render + Turso
├── final_go_plan.md            # Kế hoạch tổng thể (Phần 1–9 v1.0.0 + Phần 10–13 v2.0.0)
├── go.mod                      # Module todo-app (Go 1.27.5, ghim modernc.org/sqlite & libsql-client-go)
├── go.sum                      # Checksum khóa phiên bản các thư viện phụ thuộc
├── cmd/
│   └── server/
│       ├── main.go             # Entry point: HTTP timeouts, MaxBytesReader, security headers, /healthz, graceful shutdown, -create-admin, -backup
│       ├── middleware.go       # Middleware hiệu năng: gzipMiddleware (sync.Pool + BestSpeed, bỏ qua SSE/tệp nén) và serverTimingMiddleware
│       └── main_test.go        # Unit test /healthz (200/503), security headers, panic recovery, giới hạn body, gzip/Server-Timing, backup & khôi phục
├── docs/
│   ├── progress.md             # Theo dõi tiến độ từng bước và lịch sử GitHub Checkpoint
│   └── structure.md            # Tài liệu cấu trúc thư mục và trách nhiệm từng package (file này)
└── internal/
    ├── auth/
    │   ├── auth.go             # Service xác thực lõi: Login, phiên (rand.Text + JOIN users), cookie flags, Logout, ChangePassword
    │   ├── users.go            # Quản lý người dùng cho admin: ListUsers, CreateUser, CreateAdminFromEnv, UpdateUserRole, SetUserDisabled, ResetPassword (kèm ensureNotLastActiveAdminTx)
    │   ├── auth_test.go        # Unit test phiên, cookie, rate-limit, JOIN tức thì, bảo vệ admin cuối, đổi/reset mật khẩu
    │   ├── password.go         # Băm/xác thực mật khẩu PBKDF2-SHA256 (600.000 vòng, salt 16B, ConstantTimeCompare) & HashToken
    │   ├── password_test.go    # Unit test HashPassword, VerifyPassword, HashToken
    │   ├── ratelimit.go        # LoginLimiter (IP + username + dọn bộ nhớ) & ClientIP chống giả mạo X-Forwarded-For
    │   └── ratelimit_test.go   # Unit test rate-limit IP/username, tự mở khóa, dọn RAM, giả mạo XFF, concurrency
    ├── config/
    │   ├── config.go           # Đọc & kiểm tra biến môi trường, khởi tạo log/slog ẩn secret
    │   └── config_test.go      # Unit test mặc định, ghi đè qua t.Setenv, kiểm tra ẩn token/password trong log
    ├── export/
    │   ├── xlsx.go             # Xuất .xlsx chuẩn OOXML thuần Go (archive/zip, inlineStr, SanitizeXML10, HTTP handler)
    │   └── xlsx_test.go        # Unit test zip.NewReader, xml.Unmarshal, tiếng Việt, ký tự điều khiển, header tải file
    ├── model/
    │   ├── attachment.go       # Struct Attachment (json:"-" cho Data), MaxAttachmentSize (5 MiB), MaxAttachmentsPerTask (5), SanitizeFilename, ValidateAttachment (magic bytes)
    │   ├── attachment_test.go  # Unit test đủ định dạng hợp lệ, chống giả mạo đuôi, giới hạn 5 MiB, sanitize tên tệp
    │   ├── dashboard.go        # Struct DashboardStats, StatusSummary, ModuleStatusRow và hàm thuần túy BuildDashboardStats
    │   ├── dashboard_test.go   # Unit test thống kê 0 việc, tiếng Việt, gom nhóm "Chưa phân loại" và tỷ lệ %
    │   ├── errors.go           # 8 sentinel errors tiếng Việt (thêm ErrFileTooLarge, ErrUnsupportedFileType, ErrTooManyAttachments)
    │   ├── filter.go           # Bộ lọc Task (Date, Requester, Department, Status, Module tiếng Việt không phân biệt hoa thường)
    │   ├── filter_test.go      # Unit test Filter.Validate và Filter.Match
    │   ├── task.go             # Struct Task (gồm Requester, Department), Status (6 giá trị), DateLayout, Validate, NewID
    │   ├── task_test.go        # Unit test Status, Task.Validate, NewID
    │   ├── user.go             # Role, User, chuẩn hóa/kiểm tra username & password, hàm phân quyền thuần túy
    │   └── user_test.go        # Unit test bảng phân quyền 3 vai trò và validation tài khoản
    ├── service/
    │   ├── task_service.go     # Tầng nghiệp vụ: phân quyền theo actor, múi giờ VN (time/tzdata), mặc định, audit log
    │   └── task_service_test.go# Unit test bằng mockStorage trong RAM (RBAC, UTC+7, lỗi, concurrency)
    └── storage/
        ├── attachment_storage.go      # Lưu/đọc đính kèm nguyên tử 1 transaction (AddWithAttachments, UpdateWithAttachments, ListAttachments không đọc data, GetAttachment, CountAttachmentsByTask)
        ├── attachment_storage_test.go # Unit test rollback, giới hạn 5 tệp, chống xóa chéo, Optimistic Locking, ON DELETE CASCADE
        ├── db.go                      # OpenDB (rẽ nhánh SQLite local / Turso libSQL) & Migrate dùng embed.FS
        ├── db_test.go                 # Unit test OpenDB, PRAGMA, idempotent migration, nâng cấp 001 -> 002 không mất dữ liệu
        ├── storage.go                 # Interface Storage & AttachmentStorage
        ├── sqlite_storage.go          # Triển khai SQLiteStorage (uỷ quyền Add/Update cho hàm nguyên tử, Filter VN)
        ├── sqlite_storage_test.go     # Unit test đầy đủ 5 hàm trên SQLite cục bộ (t.TempDir)
        ├── turso_test.go              # Test tích hợp trên Turso thật gồm tệp đúng 5 MiB (tự t.Skip khi không có APP_TEST_DB_URL/TOKEN)
        └── migrations/
            ├── 001_init.sql                              # Khởi tạo bảng tasks, counters, users, sessions và index
            └── 002_requester_department_attachments.sql  # Thêm cột requester, department và bảng task_attachments (ON DELETE CASCADE)
    └── web/
        ├── events.go               # eventBroker + SSE (GET /tasks/events) cập nhật danh sách trực tiếp không cần F5
        ├── handlers.go             # Helper dùng chung: flash cookie 1 lần, activeNavForPath, basePage, renderError/renderServiceError, parseForm
        ├── handlers_auth.go        # Handler xác thực: đăng nhập, đăng xuất, đổi mật khẩu
        ├── handlers_tasks.go       # Handler công việc: danh sách + lọc, xuất Excel, chi tiết, thêm/sửa/xóa (PRG 303, 403/404/409)
        ├── handlers_attachments.go # Phân tích form multipart/urlencoded (taskFromValues, readMultipartAttachments) & phục vụ GET /attachments/{id}
        ├── handlers_admin.go       # Handler riêng admin: Dashboard (/admin/dashboard) & quản lý người dùng (/admin/users)
        ├── middleware.go           # Context user, requireAuth, requireAdmin, http.CrossOriginProtection (CSRF)
        ├── middleware_test.go      # Unit test truncateRunes, render toàn bộ template + chống XSS, middleware, CSRF
        ├── server.go               # web.Server, đăng ký route theo method trên http.ServeMux, gắn lớp CSRF
        ├── server_test.go          # Test tích hợp httptest: login, 403/404/409, PRG 303, flash 1 lần, SSE, CSRF, đủ 3 vai trò
        ├── templates.go            # Nhúng embed.FS (templates/*.html, static/*), buffered render, FuncMap
        ├── static/
        │   ├── app.js              # Client SSE cập nhật danh sách công việc trực tiếp không cần F5 (CSP 'self')
        │   ├── attachments.js      # Modal tải tệp kiểu Google Drive, cộng dồn DataTransfer, thẻ tệp Teams & hoàn tác xóa
        │   ├── lightbox.js         # Hộp thoại phóng to ảnh cỡ lớn + nút phóng to 100%
        │   ├── datepicker.js       # Bộ chọn lịch tiếng Việt (hiển thị DD / MM / YYYY, gửi YYYY-MM-DD)
        │   ├── style.css           # CSS lõi: biến màu, bố cục, topbar, nút, form, thanh lọc, bảng danh sách, chi tiết, đăng nhập, users
        │   ├── components.css      # CSS thành phần tương tác: bộ chọn lịch, thẻ tệp Teams gọn gàng, modal upload & Lightbox
        │   └── dashboard.css       # CSS trang Dashboard admin: thẻ KPI, thanh tiến độ thuần CSS, ma trận Module × Status
        └── templates/              # 10 template HTML (layout, login, tasks_list, detail, form, delete, password, users, dashboard, error)
```

## Chi tiết trách nhiệm các package đã xây dựng

### `internal/model`
* **Không phụ thuộc** vào bất kỳ package nội bộ hay thư viện ngoài nào (chỉ dùng Standard Library).
* Chứa toàn bộ kiểu dữ liệu miền (`Task`, `Status`, `Filter`, `Role`, `User`), quy tắc kiểm tra dữ liệu, hàm phân quyền thuần túy (`CanAdd`, `CanModify`, `CanManageUsers`) và các lỗi chuẩn dùng chung toàn hệ thống.

### `internal/config`
* Đọc cấu hình ứng dụng theo nguyên tắc **12-Factor App** từ biến môi trường (`os.Getenv`), có giá trị mặc định an toàn cho môi trường phát triển cục bộ và báo lỗi sớm khi cấu hình sai định dạng.
* Cung cấp `NewLogger` dựa trên `log/slog` (định dạng JSON) kèm hai lớp bảo vệ chống rò rỉ bí mật: `Config.LogValue()` và bộ lọc `ReplaceAttr` tự che các trường chứa `password`, `token`, `secret`, `cookie`, `authorization` (giữ nguyên cờ boolean `secure_cookie`).

### `.github/workflows/ci.yml`
* Chạy tự động trên `ubuntu-latest` mỗi khi push hoặc mở Pull Request vào nhánh `main`.
* Kiểm tra đủ 4 lớp chất lượng: định dạng code (`gofmt -l .`), phân tích tĩnh (`go vet ./...`), kiểm thử có phát hiện data race (`go test -v -race -cover ./...`), và quét lỗ hổng bảo mật (`govulncheck ./...`).

### `internal/storage`
* Cô lập duy nhất import của 2 driver (`modernc.org/sqlite` và `libsql-client-go`) trong `db.go` để dễ thay đổi về sau.
* `OpenDB` tự chọn kết nối SQLite cục bộ (bật `foreign_keys`, `WAL`, `busy_timeout`, `SetMaxOpenConns(1)`) hoặc Turso cloud (tối ưu pool kết nối & `http.DefaultTransport` keep-alive `MaxIdleConnsPerHost=16`).
* `Migrate` nhúng file SQL bằng `embed.FS` vào thẳng binary và chạy tuần tự trong transaction, ghi nhận vào bảng `schema_migrations`.
* `Storage` interface tách biệt tầng nghiệp vụ (`service`) khỏi DB thật; `SQLiteStorage` triển khai 5 hàm CRUD kèm đường dẫn nhanh `ListWithAttachmentCounts` (1 truy vấn `LEFT JOIN` duy nhất cho trang Danh sách), gộp lô `INSERT`/`DELETE` tệp đính kèm theo ngưỡng 4 MiB, tham số hóa `?`, transaction ACID cho bộ đếm `001..999`, Optimistic Locking (`version`), và lọc tiếng Việt có dấu trong Go.
* `turso_test.go` xác minh migration và toàn bộ 5 hàm chạy đúng trên Turso cloud thật, đồng thời tự `t.Skip` khi chạy cục bộ/CI không có secret.

### `internal/service`
* Phụ thuộc vào `storage.Storage` (interface), `now func() time.Time` và `*slog.Logger` qua Dependency Injection — hoàn toàn độc lập với SQLite/Turso hay HTTP.
* Nhúng `time/tzdata` để quy đổi múi giờ `Asia/Ho_Chi_Minh` chạy đúng trên mọi môi trường (Windows, Alpine Docker).
* Nhận `actor model.User` theo từng lời gọi hàm (không lưu trạng thái user trên struct dùng chung) để tránh data race khi nhiều người dùng thao tác đồng thời.
* Kiểm tra quyền dựa trên bản ghi thật từ Storage, khóa bất biến `ID` và `CreatedBy`, và ghi audit log bằng `log/slog`.

### `internal/auth`
* `password.go`: Sử dụng `crypto/pbkdf2` (chuẩn Go, PBKDF2-HMAC-SHA256, 600.000 vòng, salt 16 byte ngẫu nhiên từ `crypto/rand`) và `subtle.ConstantTimeCompare` chống timing attack; `HashToken` dùng SHA-256 để DB không bao giờ chứa session token gốc.
* `ratelimit.go`: `LoginLimiter` giới hạn số lượt thử theo IP (chạy trước PBKDF2) và số lần đăng nhập sai theo `username` (tự động mở khóa sau thời hạn), tự dọn map hết hạn tránh tràn RAM; `ClientIP`/`ClientIPWithHops` chỉ tin proxy header khi `APP_TRUST_PROXY=true` (ưu tiên `CF-Connecting-IP`/`True-Client-IP` trên Render+Cloudflare, fallback sang `X-Forwarded-For` từ phải sang).
* `auth.go` & `users.go`: Quản lý phiên bằng `rand.Text()` (lưu SHA-256 trong `sessions`), cookie `HttpOnly`/`Secure`/`SameSite=Lax`, xác thực luôn `JOIN` `sessions` + `users` kết hợp bộ đệm phiên ngắn hạn 15s (kèm `cacheEpoch` chống race, xóa cache tức thì khi đăng xuất/đổi MK/đổi quyền/khóa tài khoản), và tách riêng nhóm quản lý user cho `admin` (`users.go`) với helper `ensureNotLastActiveAdminTx` chống khóa/hạ quyền `admin` cuối cùng trong 1 transaction, kèm `CreateAdminFromEnv` khởi tạo admin đầu tiên không lộ mật khẩu.

### `internal/web`
* `templates.go` + `templates/` + `static/`: Nhúng toàn bộ HTML/CSS/JS vào binary qua `embed.FS` (tách CSS thành `style.css` / `components.css` / `dashboard.css` và JS thành 4 module IIFE độc lập `app.js`, `attachments.js`, `lightbox.js`, `datepicker.js`), gắn `?v=<sha256-8>` + `ETag` + `Cache-Control: immutable` cho tài nguyên tĩnh (trả `304`), tự động chống XSS bằng `html/template`, cắt cột `Detail` theo `rune` (`truncateRunes`), hiển thị gọn 9 cột trên Danh sách (`Date`, `Người yêu cầu`, `Phòng ban`, `Module`, `Summary`, `Detail`, `Status`, `PIC`, `Updated Date`, giữ `ID` ở trang Chi tiết & Excel 10 cột), và đệm đầu ra qua `bytes.Buffer` trước khi gửi HTTP.
* `middleware.go`: Middleware `requireAuth`, `requireAdmin` và bảo vệ CSRF bằng `http.CrossOriginProtection` chuẩn Go.
* `server.go` + `handlers*.go`: Routing theo method trên `http.ServeMux`, tách handler theo nghiệp vụ (`handlers.go`, `handlers_auth.go`, `handlers_tasks.go`, `handlers_attachments.go`, `handlers_admin.go`), áp dụng PRG (`303 See Other`) sau mọi `POST` thành công, hỗ trợ `multipart/form-data` (nhiều tệp + `remove_attachment` lưu nguyên tử cùng việc, nới timeout qua `http.ResponseController`), `GET /attachments/{id}` (`inline` cho ảnh/PDF, `attachment` cho Word/Excel & `?download=1`, `nosniff`, tên tệp UTF-8 RFC 5987), trả đúng mã lỗi `400/401/403/404/409/413/429/500`, và gắn mặc định `GET /tasks/export` tới `internal/export`.
* `server_test.go`: Bộ kiểm thử tích hợp end-to-end bằng `net/http/httptest` cho cả 3 vai trò (`viewer`, `member`, `admin`), CSRF, PRG `303`, Optimistic Locking `409`, upload/preview/download/xóa tệp đính kèm, đổi mật khẩu, SSE và tải file `.xlsx`.

### `internal/export`
* Tạo tệp Excel `.xlsx` chuẩn OOXML thuần Go không cần thư viện ngoài bằng `archive/zip` + `encoding/xml` (đủ 5 file XML chuẩn, đủ 10 cột `A`..`J` gồm `Người yêu cầu` và `Phòng ban` ngay sau `Date`).
* Lọc ký tự điều khiển XML 1.0 không hợp lệ (`SanitizeXML10`), dùng ô `inlineStr` kèm `xml:space="preserve"` tránh lỗi công thức/CSV injection, và cung cấp `NewHTTPHandler` gắn tên tệp `tasks_YYYYMMDD_HHMMSS.xlsx` theo giờ Việt Nam.

### `cmd/server`
* Điểm khởi chạy duy nhất lắp ghép toàn bộ `config → storage → service + auth + export → web`.
* Bọc ngoài cùng bằng `securityHeadersMiddleware` (CSP chặt `default-src 'self'; img-src 'self' blob:`, `nosniff`, `DENY`, `Referrer-Policy`), `recoverMiddleware`, `serverTimingMiddleware` (`Server-Timing: app;dur=...`), `gzipMiddleware` (`gzip.BestSpeed` + `sync.Pool`, bỏ qua SSE, chuyển hướng `3xx`, `/attachments/` & `/tasks/export`), `maxBodyBytesMiddleware` (`1 MiB` mặc định, `26 MiB` riêng cho multipart `/tasks` & `/tasks/{id}/edit`), endpoint `GET /healthz` (`SELECT 1` với timeout, trả `200`/`503`), đầy đủ timeout `http.Server` và graceful shutdown qua `signal.NotifyContext`.
* Hỗ trợ chế độ CLI `-create-admin` (đọc env vars không in/log mật khẩu) và `-backup <file>` (`VACUUM INTO` cho SQLite cục bộ).

## Trạng thái hoàn thiện (`v2.0.1` — Live trên Render Free + Turso Singapore)
* Đã hoàn thiện toàn bộ Phần 1 → 13 (Business Task App UI gọn gàng, ẩn cột `ID` trên bảng Danh sách, bộ chọn lịch tiếng Việt, thẻ đính kèm Microsoft Teams dạng icon + modal upload Google Drive + Lightbox, Dashboard KPI + ma trận `Module × Status`, tái cấu trúc mã nguồn gọn nhẹ) kèm bản tối ưu hiệu năng `v2.0.1` cho Render Free + Turso Cloud, triển khai tại `https://todo-maker.onrender.com`.
