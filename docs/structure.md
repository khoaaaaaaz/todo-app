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
├── .gitattributes              # Ép chuẩn xuống dòng LF cho *.go và *.sh (tránh lỗi gofmt trên CI Linux)
├── .gitignore                  # Chặn commit *.db, .env, file binary build
├── README.md                   # Tổng quan dự án, bảng biến môi trường và lệnh chạy test
├── final_go_plan.md            # Kế hoạch tổng thể 9 phần
├── go.mod                      # Module todo-app (Go 1.27.5)
├── docs/
│   ├── progress.md             # Theo dõi tiến độ từng bước và lịch sử GitHub Checkpoint
│   └── structure.md            # Tài liệu cấu trúc thư mục và trách nhiệm từng package (file này)
└── internal/
    ├── config/
    │   ├── config.go           # Đọc & kiểm tra biến môi trường, khởi tạo log/slog ẩn secret
    │   └── config_test.go      # Unit test mặc định, ghi đè qua t.Setenv, kiểm tra ẩn token/password trong log
    └── model/
        ├── errors.go           # 5 sentinel errors tiếng Việt (ErrNotFound, ErrForbidden, ErrConflict, ErrLimit, ErrInvalidInput)
        ├── filter.go           # Bộ lọc Task (Date, Status, Module tiếng Việt không phân biệt hoa thường)
        ├── filter_test.go      # Unit test Filter.Validate và Filter.Match
        ├── task.go             # Struct Task, Status (6 giá trị), DateLayout, Validate, NewID
        ├── task_test.go        # Unit test Status, Task.Validate, NewID
        ├── user.go             # Role, User, chuẩn hóa/kiểm tra username & password, hàm phân quyền thuần túy
        └── user_test.go        # Unit test bảng phân quyền 3 vai trò và validation tài khoản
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
