# Kế hoạch thực thi cho Agent: Ứng dụng Todo Web bằng Go

> **Mục tiêu kép:** Xây dựng ứng dụng web quản lý công việc theo chuẩn chuyên nghiệp (triển khai miễn phí trên **Render Free + Turso Free**, phù hợp để demo hoặc cho nhóm nhỏ dùng nhẹ) đồng thời giúp người dùng **học sâu ngôn ngữ Go** thông qua giải thích lý thuyết và kiểm thử nghiêm ngặt ở từng chặng.

---

> **Lưu ý trước khi dùng cho công việc thật:** tài liệu của Render khuyên không dùng gói Free cho production, dịch vụ sẽ ngủ sau 15 phút không có truy cập. Dữ liệu nằm ở nhà cung cấp bên ngoài, nên cần được người có thẩm quyền đồng ý.

---

## 0. Quy tắc làm việc bắt buộc dành cho Agent

Agent **phải** tuân thủ đúng quy trình sau cho **từng phần** (không làm gộp nhiều phần cùng lúc):

1. **Môi trường:** `go1.27.5` (Windows/amd64 ở máy cục bộ, Linux/amd64 khi build lên Render).
2. **Làm đúng 1 phần mỗi lượt:** Chỉ code phạm vi của phần hiện tại, không tự ý nhảy sang phần sau.
3. **Viết & chạy Unit Test nghiêm ngặt:**
   * Mọi hàm logic mới đều phải có Unit Test đi kèm (ưu tiên Table-Driven Test).
   * Trước khi báo hoàn thành phần, bắt buộc chạy và đảm bảo **PASS 100%**:
     ```bash
     gofmt -l .
     go vet ./...
     go test -v -cover ./...
     ```
   * `-race` cần CGO và trình biên dịch C, nên chạy trên GitHub Actions (Linux). CI phải xanh thì phần đó mới được coi là xong. Muốn chạy `-race` trên Windows thì cài MinGW-w64.
4. **Bắt buộc viết phần "Giải thích & Học sâu" sau khi code xong:**
   * Sau khi hoàn tất code và test xanh cho mỗi phần, Agent phải viết một bản giải thích rõ ràng bằng tiếng Việt cho người dùng đọc, gồm:
     * **Vai trò của phần này trong kiến trúc tổng thể** (tại sao cần làm và nó kết nối với các tầng khác thế nào).
     * **Các khái niệm Go & thư viện chuẩn vừa sử dụng** (giải thích bản chất, *tại sao* viết như vậy, các lỗi hay gặp).
     * **Giải thích các quyết định thiết kế/bảo mật** quan trọng trong code vừa viết.
     * **2–3 câu hỏi review ngắn** để người dùng tự kiểm tra mức độ hiểu.
5. **GitHub Checkpoint cuối mỗi phần:**
   * Hướng dẫn (hoặc thực hiện theo yêu cầu) kiểm tra `git status`, `git diff`, tạo commit rõ nghĩa và `git push` lên GitHub.
   * **Tuyệt đối không commit** file `*.db`, `*.db-wal`, `*.db-shm`, `.env`, mật khẩu, token hay file binary build.
   * Dừng lại chờ người dùng đọc bài giải thích và xác nhận rồi mới sang phần tiếp theo.

---

## 1. Phạm vi & Thư viện

* **Sản phẩm:** Ứng dụng web quản lý công việc, hỗ trợ nhiều người dùng, đăng nhập, phiên, phân quyền, xuất Excel `.xlsx`, deploy miễn phí không cần thẻ ngân hàng trên **Render Free + Turso Free**.
* **Thư viện sử dụng:**
  * Thư viện chuẩn của Go (Standard Library).
  * `modernc.org/sqlite`: Driver SQLite thuần Go (`CGO_ENABLED=0`) dùng cho môi trường dev cục bộ và chạy Unit Test.
  * `github.com/tursodatabase/libsql-client-go/libsql`: Driver thuần Go cắm vào `database/sql` để kết nối **Turso** (SQLite cloud) khi deploy lên Render.
* **Để sau:** Giao diện CLI và lưu file JSON (xem Phụ lục).

---

## 2. Quy tắc nghiệp vụ & Bảo mật (đã chốt & vá lỗi)

| Hạng mục | Quy tắc chính thức |
| :--- | :--- |
| **Ngôn ngữ & Cột** | Giao diện, thông báo lỗi bằng tiếng Việt có dấu; giữ nguyên 8 tên cột tiếng Anh (`ID`, `Date`, `Module`, `Summary`, `Detail`, `Status`, `PIC`, `Updated Date`) |
| **`Date` & Múi giờ** | Định dạng `YYYY-MM-DD`; để trống tự lấy ngày hôm nay theo múi giờ **`Asia/Ho_Chi_Minh`** (nhúng `time/tzdata` ngay từ tầng Service) |
| **`Updated Date`** | Định dạng `YYYY-MM-DD` (giờ Việt Nam); tự động gán khi thêm mới hoặc sửa |
| **`ID`** | `YYYY.MM.DD.NNN` theo `Date` của việc; `NNN` từ `001` đến `999`; không dùng lại sau khi xóa; vượt `999`/ngày trả `ErrLimit` và **không** tăng bộ đếm |
| **Sửa `Date`** | Cho phép sửa nhưng giữ nguyên `ID` ban đầu |
| **Bắt buộc** | `Summary` không rỗng; `Status` thuộc 6 giá trị (`New`, `In Progress`, `Waiting`, `Pending`, `Done`, `Cancel`), mặc định `New` |
| **Lọc (`Filter`)** | Kết hợp `AND`; tiêu chí trống thì bỏ qua; `Date`/`Status` sai định dạng thì báo lỗi; `Module` khớp **chuỗi con, không phân biệt hoa thường** (hỗ trợ tiếng Việt có dấu) |
| **Sắp xếp** | Giảm dần theo `ID` (`ORDER BY id DESC`) cả trên Web lẫn Excel |
| **Chống sửa trùng** | Optimistic Locking dựa trên cột `version`; người lưu sau nhận `ErrConflict` (HTTP 409) |
| **An toàn Web** | Mọi thao tác thay đổi dữ liệu (Thêm, Sửa, Xóa, Đăng xuất, Đổi MK, Quản lý user) **bắt buộc dùng `POST`**, bảo vệ bằng `http.CrossOriginProtection`, phản hồi theo mẫu **PRG (`303 See Other`)** để bấm F5 không gửi trùng form |
| **Export Excel** | Xuất `.xlsx` đúng theo bộ lọc đang xem, tên `tasks_YYYYMMDD_HHMMSS.xlsx`; lọc bỏ ký tự điều khiển XML 1.0 trước khi escape |

---

## 3. Phân quyền & Quản lý tài khoản

| Hành động | `viewer` | `member` | `admin` |
| :--- | :---: | :---: | :---: |
| Xem danh sách, lọc, chi tiết, export `.xlsx` | Có | Có | Có |
| Đổi mật khẩu của chính mình | Có | Có | Có |
| Thêm việc mới | Không | Có | Có |
| Sửa, xóa việc do chính mình tạo | Không | Có | Có |
| Sửa, xóa việc của người khác | Không | Không | Có |
| Quản lý người dùng (tạo, đổi quyền, khóa/mở, đặt lại mật khẩu) | Không | Không | Có |

**Quy tắc tài khoản bắt buộc:**
* Chuẩn hóa `username`: cắt khoảng trắng, chuyển chữ thường, chỉ cho phép `a-z`, `0-9`, `_`, `-` (độ dài 3–32 ký tự) để tránh trùng `Khoa` và `khoa`.
* Mật khẩu tối thiểu **8 ký tự**.
* Không cho khóa hoặc hạ quyền `admin` đang hoạt động cuối cùng — bước đếm và cập nhật phải nằm trong **cùng một transaction**.
* Xác thực phiên luôn `JOIN` bảng `sessions` và `users` để việc khóa tài khoản hoặc đổi `role` có hiệu lực **ngay lập tức**.

---

## 4. Kiến trúc, Cấu trúc thư mục & Database

```text
web (HTML/CSS + PRG + CSRF) → service (quyền, quy tắc, log) → storage.Storage → SQLiteStorage (local sqlite / cloud libsql)
web → auth (rate-limit, PBKDF2, session JOIN user) → bảng users, sessions
```

```text
todo-app/
├── go.mod
├── plan.md
├── README.md
├── Dockerfile
├── .gitignore
├── .github/workflows/ci.yml
├── cmd/server/main.go
└── internal/
    ├── config/     config.go
    ├── model/      task.go, filter.go, user.go, errors.go
    ├── storage/    storage.go, db.go, sqlite_storage.go, migrations/
    ├── service/    task_service.go
    ├── auth/       auth.go, password.go, ratelimit.go
    ├── export/     xlsx.go
    └── web/        server.go, handlers.go, middleware.go, templates/, static/
```

### Interface `Storage`
```go
type Storage interface {
    Add(ctx context.Context, t model.Task) (model.Task, error)
    Get(ctx context.Context, id string) (model.Task, error)
    Update(ctx context.Context, t model.Task) error
    Delete(ctx context.Context, id string) error
    List(ctx context.Context, f model.Filter) ([]model.Task, error)
}
```

### 5 bảng Database (SQLite / Turso libSQL)
| Bảng | Cột chính |
| :--- | :--- |
| `tasks` | `id` (PK), `date`, `module`, `summary`, `detail`, `status`, `pic`, `updated_date`, `created_by`, `version` |
| `counters` | `date` (PK), `seq` |
| `users` | `username` (PK), `password_hash`, `salt`, `role`, `disabled` |
| `sessions` | `token_hash` (PK), `username` (FK), `expires_at` |
| `schema_migrations` | `version` (PK) |

---

## 5. Lộ trình 9 phần (kèm Unit Test & GitHub Checkpoint)

### Phần 1: Hoàn thiện tầng Model (`internal/model`)
* **Làm:**
  * Kiểm tra và sửa `DateLayout = "2006-01-02"` trong `task.go` (đảm bảo test cũ PASS 100%); đồng bộ module `todo-app` trong `go.mod` nếu cần.
  * Bổ sung `Task.CreatedBy` (`string`) và `Task.Version` (`int`).
  * Tạo `user.go`: `Role` (`viewer`, `member`, `admin`), `User`, hàm chuẩn hóa & kiểm tra `username`, kiểm tra mật khẩu tối thiểu 8 ký tự, và các hàm phân quyền `CanAdd(u)`, `CanModify(u, task)`, `CanManageUsers(u)`.
  * Bổ sung vào `errors.go`: `ErrForbidden`, `ErrConflict`, `ErrLimit`, `ErrInvalidInput`.
* **Kiểm tra (Unit Test):** Test phủ 100% bảng phân quyền 3 vai trò, test `username`/mật khẩu hợp lệ & không hợp lệ, toàn bộ test cũ PASS.
* **Học sâu (Agent giải thích sau khi xong):** Phân tách domain model, cách thiết kế hàm phân quyền thuần túy (pure function) để dễ test.
* **GitHub Checkpoint:** (Chuẩn bị commit ở Phần 2 sau khi khởi tạo repo Git).

---

### Phần 2: Nền tảng dự án, Cấu hình & GitHub CI (`internal/config`, `.github`)
* **Làm:**
  * Khởi tạo repo Git (private trên GitHub), tạo `.gitignore` (bỏ `*.db`, `*.db-wal`, `*.db-shm`, `.env`, `todo-server*`, `*.exe`), tạo `README.md` cơ bản.
  * Tạo `internal/config`: đọc biến môi trường `PORT` (mặc định `8080`, tương thích Render), `APP_DB_PATH` (mặc định `./tasks.db` cho local), `APP_DB_URL` và `APP_DB_AUTH_TOKEN` (cho Turso), `APP_SECURE_COOKIE`, `APP_TRUST_PROXY`.
  * Thiết lập `log/slog` chuẩn hóa logging (không log mật khẩu/token).
  * Tạo `.github/workflows/ci.yml` tự động chạy khi push/PR: `gofmt -l`, `go vet ./...`, `go test -race ./...`, `govulncheck ./...`.
* **Kiểm tra (Unit Test):** Test đọc config mặc định và ghi đè qua `t.Setenv(...)`.
* **Học sâu:** Git workflow (nhánh, PR), CI/CD với GitHub Actions, 12-Factor App (biến môi trường), structured logging với `log/slog`.
* **GitHub Checkpoint:** Push nhánh `main` đầu tiên (gồm Phần 1 + Phần 2), kiểm tra tab **Actions** trên GitHub báo **Xanh (PASS)**.

---

### Phần 3: Storage — SQLite Local & Turso Cloud (`internal/storage`)
* **Làm:**
  * Cài `modernc.org/sqlite` và `github.com/tursodatabase/libsql-client-go/libsql`.
  * Ghim phiên bản `libsql-client-go` trong `go.mod`. Repo của driver ghi là đã ngừng phát triển (deprecated) nhưng tài liệu Turso vẫn hướng dẫn dùng cho kết nối từ xa, nên chỉ import driver trong `db.go` để dễ thay.
  * Tạo `db.go`: hàm `OpenDB(cfg)` tự rẽ nhánh:
    * Nếu có `APP_DB_URL` → mở kết nối `libsql` tới Turso (không chạy PRAGMA cục bộ).
    * Nếu không → mở file SQLite cục bộ bằng `modernc.org/sqlite` kèm DSN PRAGMA (`_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)`) và `SetMaxOpenConns(1)`.
  * Nhúng file SQL migration bằng `embed.FS`, chạy tự động khi khởi động và ghi nhận vào `schema_migrations`.
  * Triển khai đủ 5 hàm của `SQLiteStorage` (dùng tham số `?` chống SQL Injection):
    * `Add`: trong 1 transaction, kiểm tra `seq <= 999` (vượt thì trả `model.ErrLimit`, không tăng counter), cấp `ID`, chèn `tasks` với `version = 1`.
    * `Get`: không tìm thấy trả `model.ErrNotFound`.
    * `Update`: trong 1 transaction, chạy `UPDATE ... SET ..., version = version + 1 WHERE id = ? AND version = ?`; nếu `RowsAffected() == 0`, truy vấn `SELECT 1 FROM tasks WHERE id = ?` để phân biệt chính xác **`model.ErrConflict`** (đã có người sửa) và **`model.ErrNotFound`** (không tồn tại).
    * `Delete`: `RowsAffected() == 0` trả `model.ErrNotFound`.
    * `List`: lọc `Date`/`Status` bằng SQL, lọc `Module` bằng `model.Filter.Match` trong Go (để hỗ trợ tiếng Việt có dấu), sắp xếp `ORDER BY id DESC`.
* **Kiểm tra trên Turso thật:** tạo một database Turso riêng để thử, viết test chạy migration và đủ 5 hàm. Test tự bỏ qua (`t.Skip`) khi không có `APP_TEST_DB_URL` và `APP_TEST_DB_AUTH_TOKEN`. Phải PASS ít nhất một lần trước khi sang Phần 4.
* **Kiểm tra (Unit Test):** Dùng `t.TempDir()` test đủ 5 hàm: thêm → mở lại DB vẫn còn; xóa việc cuối rồi thêm mới không trùng `ID`; vượt `999` trả `ErrLimit` và giữ nguyên `counters`; sửa sai `version` trả `ErrConflict`; sửa `ID` không tồn tại trả `ErrNotFound`; lọc tiếng Việt có dấu.
* **Học sâu:** `database/sql`, `context.Context`, transaction ACID, Optimistic Locking (`version`), `embed.FS`, sự khác biệt giữa SQLite cục bộ và Turso libSQL.
* **GitHub Checkpoint:** Tạo nhánh `feat/storage`, commit + push, mở PR (hoặc merge vào `main`) khi CI xanh.

---

### Phần 4: Tầng Service (`internal/service`)
* **Làm:**
  * Tạo `TaskService` nhận `storage.Storage`, `now func() time.Time` (mặc định trả thời gian theo `Asia/Ho_Chi_Minh`, nhớ `import _ "time/tzdata"`), và `*slog.Logger`.
  * **Quy tắc đồng thời:** Tuyệt đối **không** lưu `actor` làm field của `TaskService`; truyền `actor model.User` làm tham số của từng hàm (`Add(ctx, actor, t)`, `Get(ctx, actor, id)`, `List(ctx, actor, f)`, `Update(ctx, actor, t)`, `Delete(ctx, actor, id)`).
  * Gán `Date` mặc định nếu trống, gán `UpdatedDate`, gán `CreatedBy = actor.Username`, gọi `Validate()`, kiểm tra quyền bằng `model.CanAdd`/`CanModify`, chặn sửa `ID` và `CreatedBy`, ghi audit log (ai làm gì với việc nào).
* **Kiểm tra (Unit Test):** Viết Mock Storage trong bộ nhớ; test toàn bộ phân quyền (`viewer`/`member`/`admin`), test gán ngày theo múi giờ VN (giả lập hàm `now`), test `ErrForbidden`, `ErrNotFound`, `ErrConflict`, `ErrLimit`.
* **Học sâu:** Dependency Injection, Mock test không cần DB, vì sao không lưu user vào struct dùng chung trên web server (tránh data race), `time/tzdata`.
* **GitHub Checkpoint:** Commit + push lên GitHub, xác nhận CI xanh.

---

### Phần 5: Đăng nhập, Phiên & Quản lý người dùng (`internal/auth`)
* **Làm:**
  * Mật khẩu (`password.go`): dùng `crypto/pbkdf2` (PBKDF2-SHA256, 600.000 vòng, salt 16 byte ngẫu nhiên từ `crypto/rand`), so sánh bằng `subtle.ConstantTimeCompare`.
  * Chống brute-force & treo CPU (`ratelimit.go`): rate-limiter theo IP chạy **trước** bước băm PBKDF2, có cơ chế dọn dẹp bộ nhớ định kỳ; chỉ đọc `X-Forwarded-For` khi `APP_TRUST_PROXY=true`, và **không lấy mặc định mục đầu tiên** vì client có thể giả mạo. Ở Phần 9 kiểm tra header thực tế Render gửi để chọn đúng mục.
  * Giới hạn số lần đăng nhập sai **theo cả `username`**, có thời hạn tự mở lại.
  * Phiên (`auth.go`): sinh token bằng `rand.Text()`, DB chỉ lưu SHA-256 của token, cookie `HttpOnly`, `Secure` (theo `APP_SECURE_COOKIE`), `SameSite=Lax`.
  * Xác thực cookie luôn `JOIN` bảng `sessions` và `users` để lấy `role` và `disabled` mới nhất; tự động dọn phiên hết hạn; xóa phiên khi đăng xuất, đổi mật khẩu, khóa tài khoản.
  * Quản lý user cho `admin`: tạo user, đổi quyền, khóa/mở, đặt lại mật khẩu; chống hạ quyền/khóa `admin` cuối cùng trong **cùng 1 transaction**.
  * Hỗ trợ lệnh khởi tạo admin đầu tiên: `server -create-admin`, đọc `APP_ADMIN_USERNAME` và `APP_ADMIN_PASSWORD` từ biến môi trường; không in và không log mật khẩu.
* **Kiểm tra (Unit Test):** Test băm/xác thực mật khẩu, sai mật khẩu, bị chặn rate-limit theo IP và theo `username`, giả mạo `X-Forwarded-For`, phiên hết hạn, tài khoản bị khóa mất quyền ngay lập tức, chặn khóa/hạ quyền `admin` cuối cùng, đổi mật khẩu hủy phiên cũ.
* **Học sâu:** Hashing vs Encryption, Salt & PBKDF2, Timing Attack (`ConstantTimeCompare`), Session Hijacking & Cookie flags, Rate Limiting.
* **GitHub Checkpoint:** Commit + push lên GitHub, xác nhận CI xanh.

---

### Phần 6: Giao diện Web (`internal/web`)
* **Làm:**
  * Routing theo method (`GET /tasks`, `POST /tasks`, `GET /tasks/{id}`, `POST /tasks/{id}/delete`...) bằng `http.ServeMux` chuẩn Go.
  * Giao diện `html/template` + CSS nhúng qua `embed` (responsive dùng tốt trên điện thoại và máy tính):
    * Trang Đăng nhập, Danh sách + bộ lọc (cắt `Detail` theo `rune`), Chi tiết, Thêm, Sửa (gửi kèm `version` ẩn), Trang xác nhận xóa (`POST`), Quản lý user, Đổi mật khẩu, Trang lỗi 403/404/409.
  * Áp dụng mẫu **PRG (`303 See Other`)** sau mọi thao tác `POST` thành công.
  * Bật `http.CrossOriginProtection` bảo vệ CSRF cho mọi request ghi.
* **Kiểm tra (Unit Test):** Dùng `net/http/httptest` test luồng đăng nhập, chặn người chưa đăng nhập, chặn sai quyền (`403`), test PRG trả `303`, test xung đột sửa (`409`), test đủ 3 vai trò.
* **Học sâu:** `net/http`, `html/template` (tự động chống XSS), Middleware pattern, PRG pattern, CSRF & `http.CrossOriginProtection`, `httptest`.
* **GitHub Checkpoint:** Commit + push lên GitHub, xác nhận CI xanh.

---

### Phần 7: Export Excel `.xlsx` (`internal/export`)
* **Làm:**
  * Viết `WriteXLSX(w io.Writer, tasks []model.Task) error` tạo 5 file OOXML trong gói `archive/zip`: `[Content_Types].xml`, `_rels/.rels`, `xl/workbook.xml`, `xl/_rels/workbook.xml.rels`, `xl/worksheets/sheet1.xml`.
  * Xuất đúng 8 cột tiếng Anh, ô dạng `inlineStr` có tọa độ ô (`A1`..`H1`), thuộc tính `xml:space="preserve"` khi có khoảng trắng đầu/cuối.
  * Viết hàm **lọc bỏ ký tự điều khiển XML 1.0 không hợp lệ** (`0x00–0x08`, `0x0B`, `0x0C`, `0x0E–0x1F`) trước khi gọi `xml.EscapeText`; kiểm tra lỗi của `zip.Writer.Close()`.
  * Gắn route `GET /tasks/export` xuất đúng theo bộ lọc hiện tại với header `Content-Disposition: attachment; filename="tasks_YYYYMMDD_HHMMSS.xlsx"`.
* **Kiểm tra (Unit Test):** Đọc lại output bằng `zip.NewReader`, kiểm tra đủ 5 file, kiểm tra tiếng Việt có dấu, ký tự đặc biệt XML (`&`, `<`, `>`), ký tự điều khiển không làm hỏng XML.
* **Học sâu:** `io.Writer`, `archive/zip`, `encoding/xml`, cấu trúc chuẩn OOXML và vì sao `inlineStr` tránh được lỗi công thức Excel.
* **GitHub Checkpoint:** Commit + push lên GitHub, xác nhận CI xanh.

---

### Phần 8: Sẵn sàng vận hành (`cmd/server/main.go`)
* **Làm:**
  * Cấu hình `http.Server` với đầy đủ timeout (`ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout`), giới hạn kích thước request (`http.MaxBytesReader`), tắt êm bằng `signal.NotifyContext` + `server.Shutdown`.
  * Middleware gắn security headers (`X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: strict-origin-when-cross-origin`, CSP cơ bản); không lộ stack trace hay lỗi SQL ra trình duyệt.
  * Endpoint `GET /healthz` (chạy `SELECT 1` với context có timeout, thành công trả `200`, lỗi trả `503`; không dùng `PingContext` vì với driver libSQL có thể không chạm tới server) để Render health-check và ping giữ ấm giờ hành chính.
  * Hỗ trợ lệnh `server -backup <file>` cho môi trường SQLite cục bộ (kiểm tra file đích chưa tồn tại, chạy `VACUUM INTO`).
  * Cập nhật `README.md`: hướng dẫn chạy local, tạo admin, backup local & backup Turso (`turso db shell <db> .dump`).
* **Kiểm tra (Unit Test):** Test `/healthz` (cả trường hợp database lỗi trả `503`), test security headers, test giới hạn kích thước body, test `-backup` cục bộ và khôi phục thành công.
* **Học sâu:** Graceful Shutdown, `context` cancellation, HTTP timeouts chống Slowloris, Security Headers.
* **GitHub Checkpoint:** Commit + push lên GitHub, gắn tag phiên bản `v1.0.0-rc1`, xác nhận toàn bộ CI xanh.

---

### Phần 9: Deploy lên Render Free + Turso Free
* **Làm:**
  * Tạo `Dockerfile` multi-stage gọn nhẹ (`golang:1.27-alpine` build `CGO_ENABLED=0` → image `alpine` chỉ chứa binary `todo-server`).
  * Tạo database trên **Turso** (chọn region **Singapore**), lấy `APP_DB_URL` và `APP_DB_AUTH_TOKEN`.
  * Tạo Web Service trên **Render Free** (region **Singapore**), nối thẳng tới repo GitHub:
    * Cấu hình Environment Variables: `APP_DB_URL`, `APP_DB_AUTH_TOKEN`, `APP_SECURE_COOKIE=true`, `APP_TRUST_PROXY=true`.
    * Đặt Health Check Path là `/healthz`.
  * Tạo tài khoản `admin` đầu tiên trên Turso (chạy `go run ./cmd/server -create-admin` từ máy cục bộ, đặt `APP_DB_URL`, `APP_DB_AUTH_TOKEN`, `APP_ADMIN_USERNAME`, `APP_ADMIN_PASSWORD`; xong thì xóa các biến này).
  * Kiểm tra header `X-Forwarded-For` thực tế trên Render, thử gửi header giả và xác nhận rate-limit vẫn chặn.
  * *(Tùy chọn)* Dùng dịch vụ cron bên ngoài (đọc điều khoản gói miễn phí trước) ping `/healthz` mỗi 14 phút trong giờ hành chính. Không dùng GitHub Actions cron vì tốn khoảng 1.300 phút chạy mỗi tháng trên repo private.
* **Kiểm tra:** Truy cập link `https://<app>.onrender.com`, đăng nhập bằng tài khoản `admin`, tạo user `member`/`viewer`, thử đủ luồng: thêm → lọc → sửa (và thử sửa trùng 409) → export `.xlsx` mở bằng Excel → xóa → khởi động lại service trên Render kiểm tra dữ liệu vẫn còn nguyên trên Turso.
* **Học sâu:** Multi-stage Docker build, Stateless Web App + Managed Cloud DB, Health check & Zero-downtime deploy.
* **GitHub Checkpoint:** Commit `Dockerfile` + tài liệu deploy cuối cùng, push lên `main`, gắn tag `v1.0.0`.

---

## 6. Phụ lục: Thêm CLI khi cần
* Vì `model` và `service` hoàn toàn độc lập với `web`, có thể bổ sung `cmd/todo` và `internal/cli` bất cứ lúc nào.
* CLI có thể dùng chung `SQLiteStorage` (local hoặc Turso), hoặc thêm `JSONStorage` nếu muốn lưu `tasks.json`.