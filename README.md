# Todo Web App (Go)

Ứng dụng web quản lý công việc doanh nghiệp viết bằng **Go** (phong cách gọn gàng như Todoist / ClickUp), hỗ trợ nhiều người dùng, phân quyền theo vai trò (`viewer`, `member`, `admin`), chống sửa trùng bằng Optimistic Locking, cập nhật trực tiếp qua SSE, xuất Excel `.xlsx` thuần Go, và chạy được cả trên SQLite cục bộ lẫn Turso cloud.

## Tính năng chính

* **Phiên bản `v1.0.0` (đã hoàn thành & deploy):** Đăng nhập bảo mật (PBKDF2-SHA256 600.000 vòng, rate-limit theo IP/username chống giả mạo proxy, phiên `JOIN users`), phân quyền 3 vai trò, CRUD công việc + Optimistic Locking (`409`), bộ lọc tiếng Việt có dấu, cập nhật trực tiếp SSE không cần F5, flash cookie 1 lần, xuất `.xlsx` thuần Go, `/healthz`, `-create-admin`, `-backup`, Docker multi-stage lên Render Free + Turso Free.
* **Phiên bản `v2.0.0` (đã hoàn thành & deploy):**
  1. Bổ sung trường **`Người yêu cầu`** và **`Phòng ban`** hiển thị ngay cạnh cột `Date` (bảng web gọn gàng ẩn cột `ID` kèm bộ chọn lịch tiếng Việt & bộ lọc tiếng Việt, xuất Excel `.xlsx` đủ 10 cột `A`..`J`).
  2. Hỗ trợ **`File đính kèm`** kiểu Microsoft Teams trên cả form Thêm & Sửa (nút **Thêm tệp** mở modal kéo-thả kiểu Google Drive, cộng dồn qua `DataTransfer`, tối đa **5 MiB/tệp**, tối đa **5 tệp/việc**; định dạng **PDF, DOC/DOCX, XLS/XLSX, PNG, JPEG** kiểm tra magic bytes; lưu nguyên tử cùng việc trong 1 transaction vào bảng `task_attachments`; mọi tệp hiển thị dạng thẻ icon gọn gàng, bấm vào **ảnh mở Lightbox phóng to & PDF xem trực tiếp**, **Word/Excel tải xuống**, mọi tệp đều có nút tải xuống; nút `×` đánh dấu xóa có hoàn tác trên trang Sửa).
  3. **Dashboard thống kê dành riêng cho `admin`** (`/admin/dashboard`): 5 thẻ KPI tóm tắt, biểu đồ thanh thuần CSS theo `Status` và bảng ma trận `Module × Status` liên kết lọc thẳng sang `/tasks`.
* **Tối ưu hiệu năng `v2.0.1` (Render Free + Turso Cloud):** Gộp truy vấn Danh sách thành 1 câu lệnh `LEFT JOIN`, bộ đệm phiên ngắn hạn 15s tự xóa tức thì khi đổi quyền/khóa/đăng xuất, gộp lô `INSERT`/`DELETE` tệp đính kèm, tải song song Chi tiết/Sửa, tối ưu HTTP/2 keep-alive cho Turso, cache bất biến tài nguyên tĩnh (`?v=<sha256>` + `ETag` + `304`), nén nhanh `gzip` và gắn `Server-Timing`.

## Công nghệ sử dụng

* **Ngôn ngữ:** Go `1.27.5` (ưu tiên Standard Library: `net/http`, `html/template`, `database/sql`, `log/slog`, `crypto/pbkdf2`, `archive/zip`, `http.CrossOriginProtection`)
* **Database cục bộ & test:** `modernc.org/sqlite` (thuần Go, `CGO_ENABLED=0`)
* **Database cloud:** Turso (`github.com/tursodatabase/libsql-client-go/libsql`)
* **Triển khai mục tiêu:** Render Free + Turso Free

## Biến môi trường

| Biến | Mặc định | Mô tả |
| :--- | :--- | :--- |
| `PORT` | `8080` | Cổng HTTP server lắng nghe (tương thích Render) |
| `APP_DB_PATH` | `./tasks.db` | Đường dẫn file SQLite cục bộ (khi không dùng `APP_DB_URL`) |
| `APP_DB_URL` | *(trống)* | URL kết nối Turso libSQL (nếu đặt sẽ dùng Turso thay vì file cục bộ) |
| `APP_DB_AUTH_TOKEN` | *(trống)* | Auth token cho Turso |
| `APP_SECURE_COOKIE` | `false` | Bật cờ `Secure` cho session cookie (đặt `true` khi chạy HTTPS trên Render) |
| `APP_TRUST_PROXY` | `false` | Cho phép đọc IP thật qua reverse proxy (đặt `true` trên Render) |
| `APP_LOG_LEVEL` | `info` | Mức log (`debug`, `info`, `warn`, `error`) |
| `APP_ADMIN_USERNAME` | *(trống)* | Chỉ dùng tạm khi chạy `-create-admin` (3–32 ký tự `a-z`, `0-9`, `_`, `-`) |
| `APP_ADMIN_PASSWORD` | *(trống)* | Chỉ dùng tạm khi chạy `-create-admin` (tối thiểu 8 ký tự; xóa ngay sau khi tạo) |

## Chạy ứng dụng cục bộ (Windows PowerShell)

### 1. Tạo tài khoản `admin` đầu tiên

```powershell
$env:APP_ADMIN_USERNAME="admin"
$env:APP_ADMIN_PASSWORD="MatKhauManh#2026"
go run ./cmd/server -create-admin
Remove-Item Env:APP_ADMIN_USERNAME, Env:APP_ADMIN_PASSWORD
```

### 2. Khởi chạy web server

```powershell
go run ./cmd/server
```

* Mở trình duyệt tại: `http://localhost:8080`
* Kiểm tra sức khỏe server: `http://localhost:8080/healthz` (trả `200 ok` khi DB khỏe, `503` khi DB lỗi)
* Nhấn `Ctrl + C` để dừng máy chủ an toàn (Graceful Shutdown).

## Sao lưu & Khôi phục dữ liệu

### Sao lưu SQLite cục bộ (`VACUUM INTO`)
File đích phải chưa tồn tại (chương trình từ chối ghi đè):

```powershell
go run ./cmd/server -backup .\backup_tasks_20261230.db
```

Khôi phục: dừng server, đổi tên file backup thành `tasks.db` (hoặc đặt `APP_DB_PATH` trỏ tới file backup) rồi khởi chạy lại.

### Sao lưu Turso Cloud
Dùng Turso CLI để xuất toàn bộ SQL dump:

```bash
turso db shell <ten-db> .dump > backup.sql
```

## Lệnh kiểm tra chất lượng cục bộ

```powershell
gofmt -l .
go vet ./...
go test -v -cover ./...
```

## Build Docker cục bộ (`CGO_ENABLED=0`)

```powershell
docker build -t todo-app .
docker run --rm -p 8080:8080 todo-app
```

## Triển khai lên Render Free + Turso Free

> **Lưu ý:** Gói Render Free sẽ đưa dịch vụ vào chế độ ngủ sau 15 phút không có truy cập (lần mở lại đầu tiên mất ~30–60 giây). Dữ liệu được lưu trên Turso Cloud nên vẫn giữ nguyên 100% khi Render ngủ hoặc khởi động lại.

### 1. Tạo Database trên Turso Free
1. Đăng nhập https://app.turso.tech → **Create Database** → chọn tab **New Database**, đặt tên (ví dụ `todo-prod`), chọn region **AWS AP SouthEast (Singapore)** (để tắt tùy chọn TursoDB Rust rewrite).
2. Mở database vừa tạo → sao chép **Database URL** (`libsql://...`) và tạo **Auth Token** quyền **Read & Write**.

### 2. Tạo Web Service trên Render Free
1. Đăng nhập https://dashboard.render.com → **New + → Web Service** → kết nối tới repo GitHub `todo-app`.
2. Cấu hình:
   * **Runtime:** `Docker` (Render tự đọc `Dockerfile` ở thư mục gốc)
   * **Region:** `Singapore`
   * **Instance Type:** `Free`
   * **Health Check Path:** `/healthz`
3. Thêm **Environment Variables**:
   * `APP_DB_URL` = `libsql://...` (URL của Turso)
   * `APP_DB_AUTH_TOKEN` = `<token Turso>`
   * `APP_SECURE_COOKIE` = `true`
   * `APP_TRUST_PROXY` = `true`
4. Bấm **Create Web Service** và đợi deploy hoàn tất (`Live`).

### 3. Tạo tài khoản `admin` đầu tiên trên Turso
Chạy từ PowerShell máy cục bộ (trỏ tạm vào Turso rồi xóa ngay biến môi trường):

```powershell
$env:APP_DB_URL="libsql://<your-prod-db>.turso.io"
$env:APP_DB_AUTH_TOKEN="<your-prod-token>"
$env:APP_ADMIN_USERNAME="admin"
$env:APP_ADMIN_PASSWORD="<MatKhauManh#2026>"
go run ./cmd/server -create-admin
Remove-Item Env:APP_DB_URL, Env:APP_DB_AUTH_TOKEN, Env:APP_ADMIN_USERNAME, Env:APP_ADMIN_PASSWORD
```

### 4. Giữ ấm dịch vụ giờ hành chính *(tùy chọn)*
Có thể dùng dịch vụ cron/uptime bên ngoài (kiểm tra điều khoản gói miễn phí trước) gửi `GET https://<app>.onrender.com/healthz` mỗi 14 phút trong giờ hành chính. Không dùng GitHub Actions cron vì sẽ tiêu tốn ~1.300 phút chạy/tháng trên repo private.

## Tài liệu theo dõi dự án

* [docs/progress.md](docs/progress.md) — Tiến độ từng phần và các mốc GitHub Checkpoint
* [docs/structure.md](docs/structure.md) — Cấu trúc thư mục và kiến trúc hiện tại
* [final_go_plan.md](final_go_plan.md) — Kế hoạch tổng thể (Giai đoạn 1: Phần 1–9 `v1.0.0`, Giai đoạn 2: Phần 10–13 `v2.0.0`)
