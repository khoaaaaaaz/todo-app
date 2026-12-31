package web

import (
	"errors"
	"net/http"
	"strings"

	"todo-app/internal/model"
)

const flashCookieName = "todo_flash"

// flashMessages ánh xạ mã thông báo cố định sang chuỗi tiếng Việt (chặn content spoofing).
var flashMessages = map[string]string{
	"created":          "Đã thêm công việc mới thành công.",
	"updated":          "Đã cập nhật công việc thành công.",
	"deleted":          "Đã xóa công việc thành công.",
	"logged_out":       "Bạn đã đăng xuất khỏi hệ thống.",
	"password_changed": "Đã đổi mật khẩu thành công. Vui lòng đăng nhập lại.",
	"user_created":     "Đã tạo tài khoản mới thành công.",
	"role_updated":     "Đã cập nhật vai trò người dùng.",
	"status_updated":   "Đã cập nhật trạng thái khóa/mở tài khoản.",
	"password_reset":   "Đã đặt lại mật khẩu và hủy phiên cũ của người dùng.",
}

// setFlash gắn cookie thông báo dùng 1 lần riêng cho trình duyệt của người vừa thao tác
// (không đưa lên URL nên bấm F5 hoặc chia sẻ link sẽ không lặp lại hay hiện cho người khác).
func (s *Server) setFlash(w http.ResponseWriter, code string) {
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    code,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   60,
	})
}

// popFlash đọc và xóa ngay cookie thông báo dùng 1 lần; bỏ qua mọi mã không nằm trong allow-list.
func (s *Server) popFlash(w http.ResponseWriter, r *http.Request) string {
	if r.Header.Get("X-Requested-With") == "live-refresh" {
		return ""
	}
	c, err := r.Cookie(flashCookieName)
	if err != nil || c.Value == "" {
		return ""
	}
	http.SetCookie(w, &http.Cookie{
		Name:     flashCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	return flashMessages[c.Value]
}

func activeNavForPath(p string) string {
	switch {
	case strings.HasPrefix(p, "/admin/dashboard"):
		return "dashboard"
	case strings.HasPrefix(p, "/admin/users"):
		return "users"
	case strings.HasPrefix(p, "/account/password"):
		return "password"
	case strings.HasPrefix(p, "/tasks"):
		return "tasks"
	default:
		return ""
	}
}

func (s *Server) basePage(w http.ResponseWriter, r *http.Request, title string, compact bool) pageBase {
	u, ok := currentUser(r.Context())
	return pageBase{
		Title:     title,
		ActiveNav: activeNavForPath(r.URL.Path),
		User:      u,
		HasUser:   ok,
		Compact:   compact,
		Flash:     s.popFlash(w, r),
	}
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, heading, msg, backURL string) {
	data := errorPageData{
		pageBase:   s.basePage(w, r, heading, true),
		StatusCode: status,
		Heading:    heading,
		Message:    msg,
		BackURL:    backURL,
	}
	s.renderer.render(w, status, "error.html", data)
}

func (s *Server) renderServiceError(w http.ResponseWriter, r *http.Request, err error, backURL string) {
	switch {
	case errors.Is(err, model.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden, "Không có quyền thực hiện", model.ErrForbidden.Error(), "/tasks")
	case errors.Is(err, model.ErrNotFound):
		s.renderError(w, r, http.StatusNotFound, "Không tìm thấy công việc", model.ErrNotFound.Error(), "/tasks")
	case errors.Is(err, model.ErrConflict):
		s.renderError(w, r, http.StatusConflict, "Xung đột chỉnh sửa (409)", model.ErrConflict.Error(), backURL)
	case errors.Is(err, model.ErrFileTooLarge):
		s.renderError(w, r, http.StatusRequestEntityTooLarge, "Tệp quá lớn (413)", err.Error(), backURL)
	case errors.Is(err, model.ErrInvalidInput),
		errors.Is(err, model.ErrLimit),
		errors.Is(err, model.ErrUnsupportedFileType),
		errors.Is(err, model.ErrTooManyAttachments):
		s.renderError(w, r, http.StatusBadRequest, "Dữ liệu không hợp lệ", err.Error(), backURL)
	default:
		s.logger.Error("lỗi nội bộ khi xử lý request", "method", r.Method, "path", r.URL.Path, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Lỗi hệ thống", "Đã xảy ra lỗi không mong muốn, vui lòng thử lại sau.", "/tasks")
	}
}

func (s *Server) parseForm(w http.ResponseWriter, r *http.Request, backURL string) bool {
	if err := r.ParseForm(); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			s.renderError(w, r, http.StatusRequestEntityTooLarge, "Dữ liệu quá lớn (413)", "Nội dung gửi lên vượt quá giới hạn kích thước cho phép.", backURL)
			return false
		}
		s.renderError(w, r, http.StatusBadRequest, "Yêu cầu không hợp lệ", "Không thể đọc dữ liệu biểu mẫu.", backURL)
		return false
	}
	return true
}
