package web

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"

	"todo-app/internal/auth"
	"todo-app/internal/export"
	"todo-app/internal/model"
	"todo-app/internal/service"
)

// ExportHandler là hook cho Phần 7 (internal/export) gắn chức năng xuất .xlsx vào GET /tasks/export.
type ExportHandler func(w http.ResponseWriter, r *http.Request, tasks []model.Task)

// Options chứa các phụ thuộc được tiêm vào web.Server.
type Options struct {
	TaskService   *service.TaskService
	AuthService   *auth.Service
	TrustProxy    bool
	SecureCookie  bool
	Logger        *slog.Logger
	ExportHandler ExportHandler
}

// Server triển khai http.Handler phục vụ toàn bộ giao diện web, định tuyến theo method
// và bọc lớp bảo vệ CSRF (http.CrossOriginProtection).
type Server struct {
	tasks         *service.TaskService
	auth          *auth.Service
	trustProxy    bool
	secureCookie  bool
	logger        *slog.Logger
	renderer      *templateRenderer
	exportHandler ExportHandler
	events        *eventBroker
	handler       http.Handler
}

// NewServer khởi tạo web.Server, nạp toàn bộ template nhúng và đăng ký bảng định tuyến.
func NewServer(opts Options) (*Server, error) {
	if opts.TaskService == nil {
		return nil, errors.New("TaskService không được nil")
	}
	if opts.AuthService == nil {
		return nil, errors.New("AuthService không được nil")
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.ExportHandler == nil {
		opts.ExportHandler = export.NewHTTPHandler(nil)
	}

	renderer, err := newTemplateRenderer(opts.Logger)
	if err != nil {
		return nil, err
	}

	s := &Server{
		tasks:         opts.TaskService,
		auth:          opts.AuthService,
		trustProxy:    opts.TrustProxy,
		secureCookie:  opts.SecureCookie,
		logger:        opts.Logger,
		renderer:      renderer,
		exportHandler: opts.ExportHandler,
		events:        newEventBroker(),
	}

	mux := http.NewServeMux()
	s.registerRoutes(mux)

	csrf := newCSRFProtection(s.renderError)
	s.handler = csrf.Handler(mux)

	return s, nil
}

// Close đóng mọi kết nối SSE đang mở để hỗ trợ tắt máy chủ êm (Graceful Shutdown).
func (s *Server) Close() {
	if s.events != nil {
		s.events.Close()
	}
}

// ServeHTTP ủy quyền request cho chuỗi middleware CSRF -> ServeMux.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) registerRoutes(mux *http.ServeMux) {
	withAuth := func(h http.HandlerFunc) http.Handler {
		return requireAuth(s.auth, h)
	}
	withAdmin := func(h http.HandlerFunc) http.Handler {
		return requireAuth(s.auth, requireAdmin(s.renderError, h))
	}

	// Tài nguyên tĩnh nhúng trong binary (/static/*) kèm ETag và Cache-Control immutable theo ?v=<hash>
	mux.Handle("GET /static/", s.staticHandler())

	// Trang chủ & xác thực
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tasks", http.StatusSeeOther)
	})
	mux.HandleFunc("GET /login", s.handleLoginPage)
	mux.HandleFunc("POST /login", s.handleLoginSubmit)
	// POST /logout không bọc requireAuth để vẫn xóa được cookie trình duyệt ngay cả khi phiên đã hết hạn.
	mux.HandleFunc("POST /logout", s.handleLogout)

	// Quản lý công việc (Task CRUD + Export + SSE cập nhật trực tiếp)
	mux.Handle("GET /tasks", withAuth(s.handleListTasks))
	mux.Handle("GET /tasks/events", withAuth(s.handleTaskEvents))
	mux.Handle("GET /tasks/new", withAuth(s.handleNewTaskPage))
	mux.Handle("POST /tasks", withAuth(s.handleCreateTask))
	mux.Handle("GET /tasks/export", withAuth(s.handleExportTasks))
	mux.Handle("GET /tasks/{id}", withAuth(s.handleTaskDetail))
	mux.Handle("GET /tasks/{id}/edit", withAuth(s.handleEditTaskPage))
	mux.Handle("POST /tasks/{id}/edit", withAuth(s.handleUpdateTask))
	mux.Handle("GET /tasks/{id}/delete", withAuth(s.handleDeleteTaskPage))
	mux.Handle("POST /tasks/{id}/delete", withAuth(s.handleDeleteTask))

	// Xem trực tiếp (ảnh/PDF) hoặc tải xuống tệp đính kèm (không có route xóa riêng; xóa đi cùng Lưu ở /tasks/{id}/edit)
	mux.Handle("GET /attachments/{id}", withAuth(s.handleGetAttachment))

	// Đổi mật khẩu của chính mình (mọi vai trò đang hoạt động)
	mux.Handle("GET /account/password", withAuth(s.handleChangePasswordPage))
	mux.Handle("POST /account/password", withAuth(s.handleChangePasswordSubmit))

	// Quản lý người dùng & Dashboard thống kê (chỉ dành cho admin)
	mux.Handle("GET /admin/dashboard", withAdmin(s.handleDashboard))
	mux.Handle("GET /admin/users", withAdmin(s.handleListUsers))
	mux.Handle("POST /admin/users", withAdmin(s.handleCreateUser))
	mux.Handle("POST /admin/users/{username}/role", withAdmin(s.handleUpdateUserRole))
	mux.Handle("POST /admin/users/{username}/status", withAdmin(s.handleUpdateUserStatus))
	mux.Handle("POST /admin/users/{username}/reset-password", withAdmin(s.handleResetUserPassword))
}

func (s *Server) staticHandler() http.Handler {
	fileServer := http.FileServerFS(staticFS)
	ver := s.renderer.staticVersion
	etag := `"` + ver + `"`

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		info, err := fs.Stat(staticFS, relPath)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}

		if ver != "" {
			w.Header().Set("ETag", etag)
			if r.URL.Query().Get("v") == ver {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=3600")
			}
			if match := strings.TrimSpace(r.Header.Get("If-None-Match")); match != "" && (match == etag || match == "W/"+etag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}

		fileServer.ServeHTTP(w, r)
	})
}
