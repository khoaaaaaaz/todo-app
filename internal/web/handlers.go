package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"todo-app/internal/auth"
	"todo-app/internal/model"
)

// flashMessages ánh xạ mã thông báo cố định sang chuỗi tiếng Việt (chặn content spoofing từ query URL).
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

func flashFromRequest(r *http.Request) string {
	return flashMessages[r.URL.Query().Get("msg")]
}

func (s *Server) basePage(r *http.Request, title string, compact bool) pageBase {
	u, ok := currentUser(r.Context())
	return pageBase{
		Title:   title,
		User:    u,
		HasUser: ok,
		Compact: compact,
		Flash:   flashFromRequest(r),
	}
}

func (s *Server) renderError(w http.ResponseWriter, r *http.Request, status int, heading, msg, backURL string) {
	data := errorPageData{
		pageBase:   s.basePage(r, heading, true),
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
	case errors.Is(err, model.ErrInvalidInput), errors.Is(err, model.ErrLimit):
		s.renderError(w, r, http.StatusBadRequest, "Dữ liệu không hợp lệ", err.Error(), backURL)
	default:
		s.logger.Error("lỗi nội bộ khi xử lý request", "method", r.Method, "path", r.URL.Path, "error", err)
		s.renderError(w, r, http.StatusInternalServerError, "Lỗi hệ thống", "Đã xảy ra lỗi không mong muốn, vui lòng thử lại sau.", "/tasks")
	}
}

// --- Đăng nhập / Đăng xuất ---

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	// Nếu đã đăng nhập hợp lệ, đưa thẳng vào /tasks.
	if _, err := s.auth.AuthenticateRequest(r.Context(), r); err == nil {
		http.Redirect(w, r, "/tasks", http.StatusSeeOther)
		return
	}

	s.renderer.render(w, http.StatusOK, "login.html", loginPageData{
		pageBase: s.basePage(r, "Đăng nhập", true),
	})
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

func (s *Server) handleLoginSubmit(w http.ResponseWriter, r *http.Request) {
	if !s.parseForm(w, r, "/login") {
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	clientIP := auth.ClientIP(r, s.trustProxy)

	token, _, err := s.auth.Login(r.Context(), clientIP, username, password)
	if err != nil {
		status := http.StatusUnauthorized
		msg := auth.ErrInvalidCredentials.Error()
		switch {
		case errors.Is(err, auth.ErrRateLimited):
			status = http.StatusTooManyRequests
			msg = auth.ErrRateLimited.Error()
		case errors.Is(err, auth.ErrAccountDisabled):
			status = http.StatusForbidden
			msg = auth.ErrAccountDisabled.Error()
		case errors.Is(err, auth.ErrInvalidCredentials):
			status = http.StatusUnauthorized
			msg = auth.ErrInvalidCredentials.Error()
		default:
			s.logger.Error("lỗi hệ thống khi đăng nhập", "error", err)
			status = http.StatusInternalServerError
			msg = "Không thể đăng nhập lúc này, vui lòng thử lại sau."
		}

		base := s.basePage(r, "Đăng nhập", true)
		base.Error = msg
		s.renderer.render(w, status, "login.html", loginPageData{
			pageBase: base,
			Username: username,
		})
		return
	}

	http.SetCookie(w, s.auth.NewSessionCookie(token))
	http.Redirect(w, r, "/tasks", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
		if err := s.auth.Logout(r.Context(), c.Value); err != nil {
			s.logger.Error("lỗi khi xóa phiên đăng xuất", "error", err)
		}
	}
	http.SetCookie(w, s.auth.ClearSessionCookie())
	http.Redirect(w, r, "/login?msg=logged_out", http.StatusSeeOther)
}

// --- Danh sách, Lọc & Export công việc ---

func filterFromRequest(r *http.Request) model.Filter {
	q := r.URL.Query()
	return model.Filter{
		Date:   strings.TrimSpace(q.Get("date")),
		Status: model.Status(strings.TrimSpace(q.Get("status"))),
		Module: strings.TrimSpace(q.Get("module")),
	}
}

func buildExportURL(f model.Filter) string {
	v := url.Values{}
	if f.Date != "" {
		v.Set("date", f.Date)
	}
	if f.Status != "" {
		v.Set("status", string(f.Status))
	}
	if f.Module != "" {
		v.Set("module", f.Module)
	}
	if encoded := v.Encode(); encoded != "" {
		return "/tasks/export?" + encoded
	}
	return "/tasks/export"
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	filter := filterFromRequest(r)

	base := s.basePage(r, "Danh sách công việc", false)
	data := tasksListPageData{
		pageBase: base,
		Filter:   filter,
		Statuses: model.AllStatus(),
	}
	if s.exportHandler != nil {
		data.ExportURL = buildExportURL(filter)
	}

	tasks, err := s.tasks.List(r.Context(), actor, filter)
	if err != nil {
		if errors.Is(err, model.ErrInvalidInput) {
			data.Error = err.Error()
			s.renderer.render(w, http.StatusBadRequest, "tasks_list.html", data)
			return
		}
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	data.Tasks = tasks
	s.renderer.render(w, http.StatusOK, "tasks_list.html", data)
}

func (s *Server) handleExportTasks(w http.ResponseWriter, r *http.Request) {
	if s.exportHandler == nil {
		s.renderError(w, r, http.StatusNotFound, "Chưa kích hoạt xuất Excel", "Chức năng xuất Excel chưa được cấu hình.", "/tasks")
		return
	}

	actor, _ := currentUser(r.Context())
	filter := filterFromRequest(r)
	tasks, err := s.tasks.List(r.Context(), actor, filter)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	if len(tasks) == 0 {
		base := s.basePage(r, "Danh sách công việc", false)
		base.Error = "Không có công việc nào phù hợp để xuất Excel."
		s.renderer.render(w, http.StatusBadRequest, "tasks_list.html", tasksListPageData{
			pageBase:  base,
			Filter:    filter,
			Statuses:  model.AllStatus(),
			ExportURL: buildExportURL(filter),
		})
		return
	}
	s.exportHandler(w, r, tasks)
}

// --- Chi tiết, Thêm, Sửa, Xóa công việc ---

func (s *Server) handleTaskDetail(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	task, err := s.tasks.Get(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	s.renderer.render(w, http.StatusOK, "task_detail.html", taskDetailPageData{
		pageBase: s.basePage(r, "Chi tiết "+task.ID, false),
		Task:     task,
	})
}

func (s *Server) handleNewTaskPage(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !model.CanAdd(actor) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền thêm công việc", model.ErrForbidden.Error(), "/tasks")
		return
	}

	s.renderer.render(w, http.StatusOK, "task_form.html", taskFormPageData{
		pageBase: s.basePage(r, "Thêm công việc", false),
		Task:     model.Task{Status: model.StatusNew},
		Statuses: model.AllStatus(),
		IsEdit:   false,
	})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !model.CanAdd(actor) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền thêm công việc", model.ErrForbidden.Error(), "/tasks")
		return
	}
	if !s.parseForm(w, r, "/tasks/new") {
		return
	}

	input := model.Task{
		Date:    strings.TrimSpace(r.PostFormValue("date")),
		Module:  strings.TrimSpace(r.PostFormValue("module")),
		Summary: strings.TrimSpace(r.PostFormValue("summary")),
		Detail:  r.PostFormValue("detail"),
		Status:  model.Status(strings.TrimSpace(r.PostFormValue("status"))),
		PIC:     strings.TrimSpace(r.PostFormValue("pic")),
	}

	if _, err := s.tasks.Add(r.Context(), actor, input); err != nil {
		if errors.Is(err, model.ErrInvalidInput) || errors.Is(err, model.ErrLimit) {
			base := s.basePage(r, "Thêm công việc", false)
			base.Error = err.Error()
			s.renderer.render(w, http.StatusBadRequest, "task_form.html", taskFormPageData{
				pageBase: base,
				Task:     input,
				Statuses: model.AllStatus(),
				IsEdit:   false,
			})
			return
		}
		s.renderServiceError(w, r, err, "/tasks/new")
		return
	}

	http.Redirect(w, r, "/tasks?msg=created", http.StatusSeeOther)
}

func (s *Server) handleEditTaskPage(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	task, err := s.tasks.Get(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	if !model.CanModify(actor, task) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền sửa công việc", model.ErrForbidden.Error(), "/tasks/"+task.ID)
		return
	}

	s.renderer.render(w, http.StatusOK, "task_form.html", taskFormPageData{
		pageBase: s.basePage(r, "Sửa "+task.ID, false),
		Task:     task,
		Statuses: model.AllStatus(),
		IsEdit:   true,
	})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")
	if !s.parseForm(w, r, "/tasks/"+id+"/edit") {
		return
	}

	version, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("version")))
	if err != nil || version < 1 {
		s.renderError(w, r, http.StatusBadRequest, "Thiếu thông tin phiên bản", "Trường version không hợp lệ, vui lòng tải lại trang sửa.", "/tasks/"+id+"/edit")
		return
	}

	input := model.Task{
		ID:      id,
		Date:    strings.TrimSpace(r.PostFormValue("date")),
		Module:  strings.TrimSpace(r.PostFormValue("module")),
		Summary: strings.TrimSpace(r.PostFormValue("summary")),
		Detail:  r.PostFormValue("detail"),
		Status:  model.Status(strings.TrimSpace(r.PostFormValue("status"))),
		PIC:     strings.TrimSpace(r.PostFormValue("pic")),
		Version: version,
	}

	if err := s.tasks.Update(r.Context(), actor, input); err != nil {
		if errors.Is(err, model.ErrInvalidInput) {
			base := s.basePage(r, "Sửa "+id, false)
			base.Error = err.Error()
			s.renderer.render(w, http.StatusBadRequest, "task_form.html", taskFormPageData{
				pageBase: base,
				Task:     input,
				Statuses: model.AllStatus(),
				IsEdit:   true,
			})
			return
		}
		s.renderServiceError(w, r, err, "/tasks/"+id+"/edit")
		return
	}

	http.Redirect(w, r, "/tasks/"+url.PathEscape(id)+"?msg=updated", http.StatusSeeOther)
}

func (s *Server) handleDeleteTaskPage(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	task, err := s.tasks.Get(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	if !model.CanModify(actor, task) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền xóa công việc", model.ErrForbidden.Error(), "/tasks/"+task.ID)
		return
	}

	s.renderer.render(w, http.StatusOK, "task_delete.html", taskDetailPageData{
		pageBase: s.basePage(r, "Xóa "+task.ID, true),
		Task:     task,
	})
}

func (s *Server) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	if err := s.tasks.Delete(r.Context(), actor, id); err != nil {
		s.renderServiceError(w, r, err, "/tasks/"+id)
		return
	}

	http.Redirect(w, r, "/tasks?msg=deleted", http.StatusSeeOther)
}

// --- Đổi mật khẩu của chính mình ---

func (s *Server) handleChangePasswordPage(w http.ResponseWriter, r *http.Request) {
	s.renderer.render(w, http.StatusOK, "change_password.html", s.basePage(r, "Đổi mật khẩu", true))
}

func (s *Server) handleChangePasswordSubmit(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !s.parseForm(w, r, "/account/password") {
		return
	}

	curPass := r.PostFormValue("current_password")
	newPass := r.PostFormValue("new_password")

	if err := s.auth.ChangePassword(r.Context(), actor, curPass, newPass); err != nil {
		status := http.StatusBadRequest
		msg := err.Error()
		switch {
		case errors.Is(err, auth.ErrInvalidCredentials):
			status = http.StatusBadRequest
			msg = "Mật khẩu hiện tại không đúng."
		case errors.Is(err, model.ErrInvalidInput):
			status = http.StatusBadRequest
		case errors.Is(err, model.ErrForbidden):
			status = http.StatusForbidden
		default:
			s.logger.Error("lỗi khi đổi mật khẩu", "actor", actor.Username, "error", err)
			status = http.StatusInternalServerError
			msg = "Không thể đổi mật khẩu lúc này, vui lòng thử lại sau."
		}

		base := s.basePage(r, "Đổi mật khẩu", true)
		base.Error = msg
		s.renderer.render(w, status, "change_password.html", base)
		return
	}

	// Phiên cũ đã bị xóa trong DB -> xóa cookie trình duyệt và chuyển về trang đăng nhập.
	http.SetCookie(w, s.auth.ClearSessionCookie())
	http.Redirect(w, r, "/login?msg=password_changed", http.StatusSeeOther)
}

// --- Quản lý người dùng (Admin) ---

func (s *Server) renderUsersPage(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	actor, _ := currentUser(r.Context())
	users, err := s.auth.ListUsers(r.Context(), actor)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	base := s.basePage(r, "Quản lý người dùng", false)
	base.Error = errMsg
	s.renderer.render(w, status, "users.html", usersPageData{
		pageBase: base,
		Users:    users,
		Roles:    model.AllRoles(),
	})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	s.renderUsersPage(w, r, http.StatusOK, "")
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !s.parseForm(w, r, "/admin/users") {
		return
	}

	username := r.PostFormValue("username")
	password := r.PostFormValue("password")
	role := model.Role(strings.TrimSpace(r.PostFormValue("role")))

	if _, err := s.auth.CreateUser(r.Context(), actor, username, password, role); err != nil {
		s.renderAdminActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/users?msg=user_created", http.StatusSeeOther)
}

func (s *Server) handleUpdateUserRole(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	target := r.PathValue("username")
	if !s.parseForm(w, r, "/admin/users") {
		return
	}

	role := model.Role(strings.TrimSpace(r.PostFormValue("role")))
	if err := s.auth.UpdateUserRole(r.Context(), actor, target, role); err != nil {
		s.renderAdminActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/users?msg=role_updated", http.StatusSeeOther)
}

func (s *Server) handleUpdateUserStatus(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	target := r.PathValue("username")
	if !s.parseForm(w, r, "/admin/users") {
		return
	}

	disabled, err := strconv.ParseBool(strings.TrimSpace(r.PostFormValue("disabled")))
	if err != nil {
		s.renderUsersPage(w, r, http.StatusBadRequest, "Giá trị trạng thái khóa/mở không hợp lệ.")
		return
	}
	if err := s.auth.SetUserDisabled(r.Context(), actor, target, disabled); err != nil {
		s.renderAdminActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/users?msg=status_updated", http.StatusSeeOther)
}

func (s *Server) handleResetUserPassword(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	target := r.PathValue("username")
	if !s.parseForm(w, r, "/admin/users") {
		return
	}

	newPass := r.PostFormValue("new_password")
	if err := s.auth.ResetPassword(r.Context(), actor, target, newPass); err != nil {
		s.renderAdminActionError(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/users?msg=password_reset", http.StatusSeeOther)
}

func (s *Server) renderAdminActionError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, model.ErrInvalidInput):
		s.renderUsersPage(w, r, http.StatusBadRequest, err.Error())
	case errors.Is(err, auth.ErrUserExists), errors.Is(err, auth.ErrLastAdmin):
		s.renderUsersPage(w, r, http.StatusConflict, err.Error())
	case errors.Is(err, auth.ErrUserNotFound):
		s.renderUsersPage(w, r, http.StatusNotFound, err.Error())
	case errors.Is(err, model.ErrForbidden):
		s.renderError(w, r, http.StatusForbidden, "Không có quyền truy cập", model.ErrForbidden.Error(), "/tasks")
	default:
		s.logger.Error("lỗi quản lý người dùng", "path", r.URL.Path, "error", err)
		s.renderUsersPage(w, r, http.StatusInternalServerError, "Đã xảy ra lỗi hệ thống, vui lòng thử lại sau.")
	}
}
