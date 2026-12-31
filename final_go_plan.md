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

* **Sản phẩm:** Ứng dụng web quản lý công việc doanh nghiệp (phong cách gọn gàng, hiện đại như Todoist / ClickUp / Google Tasks), hỗ trợ nhiều người dùng, đăng nhập, phiên, phân quyền, theo dõi `Người yêu cầu` & `Phòng ban`, đính kèm tệp/ảnh kiểu Microsoft Teams, Dashboard thống kê cho `admin`, cập nhật danh sách trực tiếp (SSE), xuất Excel `.xlsx`, deploy miễn phí không cần thẻ ngân hàng trên **Render Free + Turso Free**.
* **Thư viện sử dụng:**
  * Thư viện chuẩn của Go (Standard Library).
  * `modernc.org/sqlite`: Driver SQLite thuần Go (`CGO_ENABLED=0`) dùng cho môi trường dev cục bộ và chạy Unit Test.
  * `github.com/tursodatabase/libsql-client-go/libsql`: Driver thuần Go cắm vào `database/sql` để kết nối **Turso** (SQLite cloud) khi deploy lên Render.
* **Để sau:** Giao diện CLI và lưu file JSON (xem Phụ lục).

---

## 2. Quy tắc nghiệp vụ & Bảo mật (đã chốt & vá lỗi)

| Hạng mục | Quy tắc chính thức |
| :--- | :--- |
| **Ngôn ngữ & Cột** | Giao diện, thông báo lỗi bằng tiếng Việt có dấu; giữ nguyên 8 tên cột tiếng Anh (`ID`, `Date`, `Module`, `Summary`, `Detail`, `Status`, `PIC`, `Updated Date`) và bổ sung 2 cột **`Người yêu cầu`**, **`Phòng ban`** nằm **ngay sau cột `Date`** (thứ tự hiển thị & Excel: `ID`, `Date`, `Người yêu cầu`, `Phòng ban`, `Module`, `Summary`, `Detail`, `Status`, `PIC`, `Updated Date`) |
| **`Date` & Múi giờ** | Định dạng `YYYY-MM-DD`; để trống tự lấy ngày hôm nay theo múi giờ **`Asia/Ho_Chi_Minh`** (nhúng `time/tzdata` ngay từ tầng Service) |
| **`Updated Date`** | Định dạng `YYYY-MM-DD` (giờ Việt Nam); tự động gán khi thêm mới hoặc sửa |
| **`ID`** | `YYYY.MM.DD.NNN` theo `Date` của việc; `NNN` từ `001` đến `999`; không dùng lại sau khi xóa; vượt `999`/ngày trả `ErrLimit` và **không** tăng bộ đếm |
| **Sửa `Date`** | Cho phép sửa nhưng giữ nguyên `ID` ban đầu |
| **Bắt buộc** | `Summary` không rỗng; `Status` thuộc 6 giá trị (`New`, `In Progress`, `Waiting`, `Pending`, `Done`, `Cancel`), mặc định `New`; `Người yêu cầu`, `Phòng ban`, `Module`, `Detail`, `PIC` cho phép trống |
| **Lọc (`Filter`)** | Kết hợp `AND`; tiêu chí trống thì bỏ qua; `Date`/`Status` sai định dạng thì báo lỗi; `Module` (và `Phòng ban`, `Người yêu cầu` nếu có) khớp **chuỗi con, không phân biệt hoa thường** (hỗ trợ tiếng Việt có dấu) |
| **Sắp xếp** | Giảm dần theo `ID` (`ORDER BY id DESC`) cả trên Web lẫn Excel |
| **Chống sửa trùng** | Optimistic Locking dựa trên cột `version`; người lưu sau nhận `ErrConflict` (HTTP 409) |
| **An toàn Web** | Mọi thao tác thay đổi dữ liệu (Thêm, Sửa, Xóa, Đính kèm/Xóa file, Đăng xuất, Đổi MK, Quản lý user) **bắt buộc dùng `POST`**, bảo vệ bằng `http.CrossOriginProtection`, phản hồi theo mẫu **PRG (`303 See Other`)**, flash cookie 1 lần (`todo_flash`) chỉ hiện cho người vừa thao tác, cập nhật trực tiếp qua SSE (`GET /tasks/events`) |
| **File đính kèm** | Hỗ trợ tải lên nhiều tệp ở cả trang **Thêm** và **Sửa** với thẻ đính kèm kiểu **Microsoft Teams**; tối đa **5 MiB/tệp**, tối đa **5 tệp/việc**; chỉ cho phép **PDF, DOC/DOCX, XLS/XLSX, PNG, JPEG** (kiểm tra cả phần mở rộng lẫn nội dung magic bytes, cấm tuyệt đối SVG/HTML/JS/EXE); lưu trong bảng `task_attachments` (bền vững trên cả SQLite cục bộ và Turso Cloud vì Render Free không có ổ đĩa bền vững); **ảnh và PDF** bấm vào để xem trực tiếp, **Word và Excel** chỉ tải xuống (không nối Google Docs/Sheets); mọi tệp có nút **tải xuống** |
| **Dashboard (`admin`)** | Chỉ vai trò `admin` được xem (`/admin/dashboard`); hiển thị tóm tắt KPI tổng quan, thống kê số yêu cầu theo **Status** và ma trận theo **Module × Status** kèm liên kết lọc nhanh sang danh sách |
| **Export Excel** | Xuất `.xlsx` đúng theo bộ lọc đang xem (đủ 10 cột gồm `Người yêu cầu` và `Phòng ban` ngay sau `Date`), tên `tasks_YYYYMMDD_HHMMSS.xlsx`; lọc bỏ ký tự điều khiển XML 1.0 trước khi escape |

---

## 3. Phân quyền & Quản lý tài khoản

| Hành động | `viewer` | `member` | `admin` |
| :--- | :---: | :---: | :---: |
| Xem danh sách, lọc, chi tiết, xem/tải file đính kèm, export `.xlsx` | Có | Có | Có |
| Đổi mật khẩu của chính mình | Có | Có | Có |
| Thêm việc mới (kèm tải lên file đính kèm) | Không | Có | Có |
| Sửa, xóa việc và file đính kèm của việc do chính mình tạo | Không | Có | Có |
| Sửa, xóa việc và file đính kèm của người khác | Không | Không | Có |
| Xem Dashboard thống kê theo Module & Status (`/admin/dashboard`) | Không | Không | Có |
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

### 6 bảng Database (SQLite / Turso libSQL)
| Bảng | Cột chính |
| :--- | :--- |
| `tasks` | `id` (PK), `date`, `requester`, `department`, `module`, `summary`, `detail`, `status`, `pic`, `updated_date`, `created_by`, `version` |
| `task_attachments` | `id` (PK), `task_id` (FK → `tasks.id ON DELETE CASCADE`), `filename`, `content_type`, `size_bytes`, `data` (`BLOB`), `uploaded_by`, `created_at` |
| `counters` | `date` (PK), `seq` |
| `users` | `username` (PK), `password_hash`, `salt`, `role`, `disabled` |
| `sessions` | `token_hash` (PK), `username` (FK), `expires_at` |
| `schema_migrations` | `version` (PK) |

---

## 5. Lộ trình thực thi — Giai đoạn 1 (`v1.0.0`: Phần 1 → 9, ĐÃ HOÀN THÀNH)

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

## 6. Lộ trình nâng cấp — Giai đoạn 2 (`v2.0.0`: Phần 10 → 13)

> Giữ nguyên 100% các quy tắc nghiệp vụ, phân quyền, bảo mật và bài test của `v1.0.0`; mỗi phần tiếp tục chia nhỏ theo từng bước, test xanh + giải thích sâu + GitHub Checkpoint.

**Quy tắc nhánh và deploy:** tắt **auto-deploy** trên Render trước khi bắt đầu. Xóa các nhánh `feat/*` đã merge xong từ Giai đoạn 1, tạo **1 nhánh `v2` duy nhất** từ `main` để thực hiện lần lượt Phần 10 → 13 (mỗi bước commit + push lên `v2` để CI kiểm tra xanh). Chỉ merge `v2` vào `main` và deploy thủ công ở Phần 13.

---

### Phần 10: Bổ sung trường `Người yêu cầu` & `Phòng ban` (Model → Migration `002` → Storage → Service → Web → Export)
* **Bước 10.1 — Tầng Model, Migration `002`, Storage & Service:**
  * Bổ sung `Task.Requester` (`json:"requester"`) và `Task.Department` (`json:"department"`) vào `internal/model/task.go`; mở rộng `model.Filter` hỗ trợ lọc tùy chọn theo `Department` và `Requester` (chuỗi con tiếng Việt không phân biệt hoa thường, giữ nguyên lọc `Date`/`Status`/`Module`).
  * Tạo migration `internal/storage/migrations/002_requester_department_attachments.sql`:
    * `ALTER TABLE tasks ADD COLUMN requester TEXT NOT NULL DEFAULT '';`
    * `ALTER TABLE tasks ADD COLUMN department TEXT NOT NULL DEFAULT '';`
    * Tạo bảng `task_attachments` kèm khóa ngoại `ON DELETE CASCADE` và index `idx_task_attachments_task_id`.
  * Cập nhật `SQLiteStorage` (`Add`, `Get`, `Update`, `List`) và `TaskService` (bao gồm `mockStorage`).
  * **Kiểm tra (Unit Test):** Test nâng cấp migration `001 → 002` trên DB đã có dữ liệu cũ (không mất task cũ), test lưu/đọc/sửa/lọc tiếng Việt với `Requester` và `Department`.
* **Bước 10.2 — Tầng Web & Export Excel `.xlsx`:**
  * Cập nhật `tasks_list.html` hiển thị 2 cột **`Người yêu cầu`** và **`Phòng ban`** nằm **ngay sau cột `Date`** (`ID | Date | Người yêu cầu | Phòng ban | Module | Summary | Detail | Status | PIC | Updated Date`).
  * Cập nhật `task_form.html` (Thêm & Sửa), `task_detail.html`, `handlers.go`.
  * Cập nhật `internal/export/xlsx.go` xuất đủ 10 cột (`A`..`J`, có `Người yêu cầu` và `Phòng ban` ngay sau `Date`).
  * **Kiểm tra (Unit Test):** Cập nhật & bổ sung test `httptest` và `xlsx_test.go` xác nhận đủ 10 cột theo đúng thứ tự.
* **Học sâu:** Schema evolution (viết SQL migration `002` an toàn không làm mất dữ liệu production), backward compatibility khi thêm cột mới.
* **GitHub Checkpoint:** Commit + push lên nhánh `v2`, xác nhận GitHub Actions CI xanh.

---

### Phần 11: File đính kèm (`File đính kèm`) kiểu Microsoft Teams (Upload, Bảo mật 5MB, Xem & Tải xuống)
* **Bước 11.1 — Model, Kiểm tra bảo mật tệp & Lưu trữ `task_attachments`:**
  * Tạo `internal/model/attachment.go`: struct `Attachment` (`ID`, `TaskID`, `Filename`, `ContentType`, `SizeBytes`, `Data`, `UploadedBy`, `CreatedAt`), hằng số `MaxAttachmentSize = 5 * 1024 * 1024` (5 MiB), lỗi `ErrFileTooLarge`, `ErrUnsupportedFileType`.
  * Viết bộ kiểm tra tệp nghiêm ngặt (`ValidateAttachment`):
    * Kiểm tra kích thước `1 byte .. 5 MiB`.
    * Kiểm tra **cả phần mở rộng lẫn nội dung thực (magic bytes)** — chỉ cho phép: `.pdf` (`%PDF-`), `.png` (`image/png`), `.jpg`/`.jpeg` (`image/jpeg`), `.doc`/`.xls` (chữ ký OLE2 `D0 CF 11 E0`), `.docx` (ZIP chứa `word/document.xml`), `.xlsx` (ZIP chứa `xl/workbook.xml`). Tuyệt đối từ chối `.svg`, `.html`, `.js`, `.exe`, `.sh`...
    * Chuẩn hóa tên file (`SanitizeFilename`): cắt đường dẫn, bỏ ký tự điều khiển & dấu ngoặc kép chống header injection.
  * Mở rộng `internal/storage`: bổ sung hàm lưu nguyên tử kèm tệp đính kèm (`AddWithAttachments`, `UpdateWithAttachments` — nhận việc, danh sách tệp thêm và danh sách `ID` tệp xóa trong **cùng 1 transaction**; `Add`/`Update` cũ gọi lại hàm này để tương thích ngược) cùng `ListAttachments`, `GetAttachment`, `CountAttachmentsByTask` trên bảng `task_attachments` (tương thích 100% cả SQLite cục bộ lẫn Turso Cloud, tự động xóa khi xóa task nhờ `ON DELETE CASCADE`).
  * **Lưu nguyên tử:** kiểm tra hợp lệ **tất cả** tệp trước khi ghi; giới hạn tối đa **5 tệp/việc** (tính cả tệp đã lưu). Nếu có lỗi validate hoặc `ErrConflict` thì rollback toàn bộ, không ghi gì.
  * Mọi thay đổi đính kèm đều tăng `version` và cập nhật `Updated Date`.
  * `ListAttachments` và danh sách việc **không đọc cột `data`**; chỉ `GetAttachment` đọc.
  * **Kiểm tra (Unit Test):** Test từng định dạng hợp lệ (PDF, PNG, JPEG, DOC, DOCX, XLS, XLSX), test giả mạo đuôi file (ví dụ file HTML/EXE đổi tên thành `.png` hoặc `.pdf` phải bị chặn!), test vượt quá 5 MiB, test giới hạn 5 tệp/việc (tính cả tệp đã lưu), test rollback khi một tệp không hợp lệ hoặc `version` cũ, test xóa task tự động xóa đính kèm, và test tệp đúng **5 MiB** trên **Turso thật** (`turso_test.go`).
* **Bước 11.2 — Service phân quyền & HTTP Upload/Preview/Download:**
  * Bổ sung các hàm quản lý đính kèm trong `TaskService` (kiểm tra quyền `CanAdd` khi tạo mới, `CanModify` khi thêm/xóa tệp ở trang Sửa, `canRead` khi xem/tải tệp, ghi audit log).
  * Cập nhật `cmd/server/main.go`:
    * Giữ giới hạn `1 MiB` mặc định cho các route thường (`/login`, `/admin/users`, `/account/password`), nâng giới hạn riêng cho route `multipart/form-data` (`/tasks`, `/tasks/{id}/edit`) lên `26 MiB` (mỗi tệp `≤ 5 MiB`, tối đa 5 tệp/việc).
    * Nới `ReadTimeout`/`WriteTimeout` riêng cho route upload và tải tệp bằng `http.ResponseController`; kiểm tra SSE vẫn hoạt động.
    * Cập nhật CSP header thêm `img-src 'self' blob:` (hỗ trợ xem trước ảnh vừa chọn trong form mà vẫn chặn tuyệt đối ảnh/script ngoài).
  * Thêm handler & route trong `internal/web`:
    * `POST /tasks` và `POST /tasks/{id}/edit` hỗ trợ `enctype="multipart/form-data"` (nhận nhiều tệp đính kèm cùng lúc, đồng thời giữ tương thích `application/x-www-form-urlencoded`).
    * `GET /attachments/{id}`: yêu cầu đăng nhập; gửi `X-Content-Type-Options: nosniff`; hiển thị trực tiếp (`Content-Disposition: inline`) cho PNG/JPEG/PDF, hoặc tải xuống (`Content-Disposition: attachment`) cho DOC/DOCX/XLS/XLSX và khi có query `?download=1`.
    * Không có route xóa riêng: form Sửa gửi danh sách `remove_attachment` cùng lúc bấm **Lưu** (kiểm tra `CanModify`, tệp phải thuộc đúng việc đó, PRG `303`).
  * **Kiểm tra (Unit Test):** `httptest` test upload ảnh/PDF/XLSX, từ chối file > 5MB & file giả mạo đuôi, test phân quyền (`viewer` xem/tải được nhưng xóa bị `403`, `member` khác xóa bị `403`), test `Content-Disposition` inline vs download.
* **Bước 11.3 — Giao diện File đính kèm kiểu Microsoft Teams:**
  * Trong `task_form.html` (Thêm & Sửa): khu vực kéo-thả / chọn file, hiển thị danh sách **thẻ tệp đính kèm (attachment cards)** ngay trong form giống Microsoft Teams (biểu tượng màu theo loại `PDF`/`DOC`/`XLS`/`IMG`, ảnh thu nhỏ cho PNG/JPEG, tên file, dung lượng, nút `×` gỡ bỏ trước khi lưu; ở trang Sửa hiển thị cả các tệp đã lưu kèm nút Xem (ảnh/PDF) / Tải xuống, nút `×` chỉ **đánh dấu xóa**, có thể hoàn tác, đến khi bấm Lưu mới xóa).
    * `app.js` **cộng dồn** tệp qua nhiều lần chọn (`DataTransfer`), kiểm tra định dạng, dung lượng, số lượng trước khi gửi; server vẫn kiểm tra lại.
  * Trong `task_detail.html`: khu vực tệp đính kèm có thể bấm xem ảnh ngay trong hộp thoại phóng to (lightbox modal thuần CSS + `app.js` CSP `'self'`), bấm mở xem PDF, và nút **Tải xuống** rõ ràng cho mọi tệp.
  * Trong `tasks_list.html`: hiển thị huy hiệu số tệp đính kèm nhỏ gọn (nếu task có file).
* **Học sâu:** `multipart/form-data`, `io.LimitReader`, kiểm tra magic bytes chống giả mạo MIME, `Content-Disposition: inline` vs `attachment`, `URL.createObjectURL` với CSP `img-src 'self' blob:`, lưu file trên ứng dụng stateless (Turso vs ephemeral disk).
* **GitHub Checkpoint:** Commit + push lên nhánh `v2`, xác nhận GitHub Actions CI xanh.

---

### Phần 12: Dashboard thống kê cho `admin` (`/admin/dashboard`)
* **Bước 12.1 — Tầng Model & Service (`DashboardStats`):**
  * Định nghĩa `DashboardStats`, `StatusSummary`, `ModuleStatusRow` (tổng số yêu cầu, phân bổ theo 6 trạng thái, bảng ma trận `Module × Status` có gom nhóm mục trống thành `"Chưa phân loại"`, tỷ lệ hoàn thành `%`, tổng số Module & Phòng ban).
  * Thêm hàm `TaskService.Dashboard(ctx, actor)` — bắt buộc kiểm tra `model.CanManageUsers(actor)` (chỉ `admin`, các vai trò khác trả `model.ErrForbidden`).
  * **Kiểm tra (Unit Test):** Test tính toán chính xác khi 0 việc, nhiều module/trạng thái, module trống, tiếng Việt, và test chặn `viewer`/`member` (`ErrForbidden`).
* **Bước 12.2 — Giao diện Web `/admin/dashboard` & Kiểm thử `httptest`:**
  * Thêm route `GET /admin/dashboard` bọc `withAdmin` (`requireAuth` + `requireAdmin`) và hiện mục **Dashboard** trên thanh điều hướng **chỉ dành cho `admin`**.
  * Tạo `internal/web/templates/dashboard.html`:
    * Hàng thẻ KPI tóm tắt (Tổng yêu cầu, Đang xử lý, Chờ/Tạm hoãn, Hoàn thành + `%`, Đã hủy).
    * Khối phân bổ theo `Status` với thanh tiến độ trực quan (pure CSS, không cần thư viện JS chart ngoài) — bấm vào lọc thẳng sang `/tasks?status=...`.
    * Bảng ma trận **Module × Status** kèm cột Tổng và thanh tỷ lệ hoàn thành — bấm vào tên Module lọc thẳng sang `/tasks?module=...`.
  * **Kiểm tra (Unit Test):** `httptest` xác minh `admin` nhận `200` với số liệu đúng, `member`/`viewer` nhận `403`, người chưa đăng nhập chuyển về `/login`.
* **Học sâu:** Thiết kế dữ liệu tổng hợp (aggregation) thuần Go dễ test, phân quyền UI kết hợp phân quyền tầng Service (Defense in Depth), trực quan hóa dữ liệu không cần thư viện nặng (pure CSS bar chart).
* **GitHub Checkpoint:** Commit + push lên nhánh `v2`, xác nhận GitHub Actions CI xanh.

---

### Phần 13: Hoàn thiện giao diện Business Task App (Todoist / ClickUp) & Deploy `v2.0.0`
* **Làm:**
  * Tinh chỉnh thẩm mỹ tổng thể mang phong cách ứng dụng quản lý công việc doanh nghiệp (Todoist / ClickUp): thứ bậc thị giác sắc nét, thẻ đính kèm đồng bộ, biểu đồ tiến độ trên Dashboard, tối ưu hiển thị bảng 10 cột gọn gàng trên cả desktop lẫn điện thoại.
  * Chạy đầy đủ kiểm thử cục bộ (`gofmt`, `go vet`, `go test -v -cover ./...`), chạy `TestTursoIntegration` trên Turso thật xác nhận migration `002` + upload/đọc file đính kèm hoạt động tốt trên cloud, và test `docker build`.
  * **Sao lưu Turso** (`turso db shell <db> .dump`) và thử khôi phục vào database thử; chạy migration `002` trên bản khôi phục trước.
  * Sau đó merge `v2` vào `main` và deploy thủ công.
  * Deploy bản `v2.0.0` lên Render Free + Turso Free; kiểm tra migration `002` tự chạy sạch trên DB hiện có, kiểm tra thực tế cả 3 tính năng mới (`Người yêu cầu` & `Phòng ban`, upload/xem/tải `File đính kèm`, Dashboard `admin`).
  * Cập nhật `README.md`, `docs/progress.md`, `docs/structure.md`.
* **GitHub Checkpoint:** Xác nhận CI xanh trên `main` và gắn tag **`v2.0.0`**.

---

## 7. Phụ lục: Thêm CLI khi cần
* Vì `model` và `service` hoàn toàn độc lập với `web`, có thể bổ sung `cmd/todo` và `internal/cli` bất cứ lúc nào.
* CLI có thể dùng chung `SQLiteStorage` (local hoặc Turso), hoặc thêm `JSONStorage` nếu muốn lưu `tasks.json`.