package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"todo-app/internal/auth"
	"todo-app/internal/model"
)

const (
	flashCookieName      = "todo_flash"
	multipartMemoryLimit = 8 << 20 // 8 MiB trong RAM, phần dư xả ra file tạm và tự dọn ngay sau request
	attachmentIOTimeout  = 2 * time.Minute
)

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
	case errors.Is(err, model.ErrInvalidInput), errors.Is(err, model.ErrLimit), errors.Is(err, model.ErrUnsupportedFileType), errors.Is(err, model.ErrTooManyAttachments):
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
		pageBase: s.basePage(w, r, "Đăng nhập", true),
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

		base := s.basePage(w, r, "Đăng nhập", true)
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
	s.setFlash(w, "logged_out")
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Danh sách, Lọc & Export công việc ---

func filterFromRequest(r *http.Request) model.Filter {
	q := r.URL.Query()
	return model.Filter{
		Date:       strings.TrimSpace(q.Get("date")),
		Requester:  strings.TrimSpace(q.Get("requester")),
		Department: strings.TrimSpace(q.Get("department")),
		Status:     model.Status(strings.TrimSpace(q.Get("status"))),
		Module:     strings.TrimSpace(q.Get("module")),
	}
}

func buildExportURL(f model.Filter) string {
	v := url.Values{}
	if f.Date != "" {
		v.Set("date", f.Date)
	}
	if f.Requester != "" {
		v.Set("requester", f.Requester)
	}
	if f.Department != "" {
		v.Set("department", f.Department)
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

	base := s.basePage(w, r, "Danh sách công việc", false)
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
	if len(tasks) > 0 {
		ids := make([]string, len(tasks))
		for i, t := range tasks {
			ids[i] = t.ID
		}
		if counts, err := s.tasks.CountAttachmentsByTask(r.Context(), actor, ids); err == nil {
			data.AttachmentCounts = counts
		} else {
			s.logger.Warn("không thể đếm số tệp đính kèm trên danh sách", "error", err)
		}
	}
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
		base := s.basePage(w, r, "Danh sách công việc", false)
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

	attachments, err := s.tasks.ListAttachments(r.Context(), actor, task.ID)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	s.renderer.render(w, http.StatusOK, "task_detail.html", taskDetailPageData{
		pageBase:    s.basePage(w, r, "Chi tiết "+task.ID, false),
		Task:        task,
		Attachments: attachments,
	})
}

func (s *Server) handleNewTaskPage(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !model.CanAdd(actor) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền thêm công việc", model.ErrForbidden.Error(), "/tasks")
		return
	}

	s.renderer.render(w, http.StatusOK, "task_form.html", taskFormPageData{
		pageBase: s.basePage(w, r, "Thêm công việc", false),
		Task:     model.Task{Status: model.StatusNew},
		Statuses: model.AllStatus(),
		IsEdit:   false,
	})
}

type taskSubmission struct {
	Task      model.Task
	Uploads   []model.Attachment
	RemoveIDs []string
	Version   string
}

func isFormSubmissionError(err error) (int, bool) {
	switch {
	case errors.Is(err, model.ErrFileTooLarge):
		return http.StatusRequestEntityTooLarge, true
	case errors.Is(err, model.ErrInvalidInput),
		errors.Is(err, model.ErrLimit),
		errors.Is(err, model.ErrUnsupportedFileType),
		errors.Is(err, model.ErrTooManyAttachments):
		return http.StatusBadRequest, true
	default:
		return 0, false
	}
}

// parseTaskSubmission hỗ trợ cả multipart/form-data (kèm nhiều tệp đính kèm) lẫn application/x-www-form-urlencoded.
// Trả về (sub, fileErr, handled): nếu handled == true thì response lỗi (400/413) đã được ghi xong.
func (s *Server) parseTaskSubmission(w http.ResponseWriter, r *http.Request, backURL string) (taskSubmission, error, bool) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	isMultipart := strings.HasPrefix(ct, "multipart/form-data")

	var (
		sub     taskSubmission
		fileErr error
	)

	if isMultipart {
		// Nới ReadTimeout/WriteTimeout riêng cho upload nhiều tệp lớn lên Turso.
		rc := http.NewResponseController(w)
		deadline := time.Now().Add(attachmentIOTimeout)
		_ = rc.SetReadDeadline(deadline)
		_ = rc.SetWriteDeadline(deadline)

		if err := r.ParseMultipartForm(multipartMemoryLimit); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				s.renderError(w, r, http.StatusRequestEntityTooLarge, "Dữ liệu quá lớn (413)", "Tổng dung lượng tải lên vượt quá giới hạn cho phép (tối đa 5 tệp × 5 MB).", backURL)
				return taskSubmission{}, nil, true
			}
			s.renderError(w, r, http.StatusBadRequest, "Yêu cầu không hợp lệ", "Không thể đọc dữ liệu biểu mẫu đính kèm.", backURL)
			return taskSubmission{}, nil, true
		}
		if r.MultipartForm != nil {
			defer func() {
				_ = r.MultipartForm.RemoveAll()
			}()
		}

		sub.Task = model.Task{
			Date:       strings.TrimSpace(r.FormValue("date")),
			Requester:  strings.TrimSpace(r.FormValue("requester")),
			Department: strings.TrimSpace(r.FormValue("department")),
			Module:     strings.TrimSpace(r.FormValue("module")),
			Summary:    strings.TrimSpace(r.FormValue("summary")),
			Detail:     r.FormValue("detail"),
			Status:     model.Status(strings.TrimSpace(r.FormValue("status"))),
			PIC:        strings.TrimSpace(r.FormValue("pic")),
		}
		sub.Version = strings.TrimSpace(r.FormValue("version"))
		if r.MultipartForm != nil {
			sub.RemoveIDs = append([]string(nil), r.MultipartForm.Value["remove_attachment"]...)
			headers := r.MultipartForm.File["attachments"]
			if len(headers) > model.MaxAttachmentsPerTask {
				fileErr = model.ErrTooManyAttachments
			} else {
				uploads := make([]model.Attachment, 0, len(headers))
				for _, fh := range headers {
					if fh == nil || (fh.Filename == "" && fh.Size == 0) {
						continue
					}
					if fh.Size > model.MaxAttachmentSize {
						fileErr = fmt.Errorf("%w: tệp %q vượt quá 5 MB", model.ErrFileTooLarge, model.SanitizeFilename(fh.Filename))
						break
					}
					f, err := fh.Open()
					if err != nil {
						fileErr = fmt.Errorf("%w: không thể đọc tệp %q", model.ErrInvalidInput, model.SanitizeFilename(fh.Filename))
						break
					}
					data, readErr := io.ReadAll(io.LimitReader(f, model.MaxAttachmentSize+1))
					_ = f.Close()
					if readErr != nil {
						fileErr = fmt.Errorf("%w: lỗi khi đọc tệp %q", model.ErrInvalidInput, model.SanitizeFilename(fh.Filename))
						break
					}
					if len(data) > model.MaxAttachmentSize {
						fileErr = fmt.Errorf("%w: tệp %q vượt quá 5 MB", model.ErrFileTooLarge, model.SanitizeFilename(fh.Filename))
						break
					}
					uploads = append(uploads, model.Attachment{
						Filename: fh.Filename,
						Data:     data,
					})
				}
				sub.Uploads = uploads
			}
		}
		return sub, fileErr, false
	}

	if !s.parseForm(w, r, backURL) {
		return taskSubmission{}, nil, true
	}
	sub.Task = model.Task{
		Date:       strings.TrimSpace(r.PostFormValue("date")),
		Requester:  strings.TrimSpace(r.PostFormValue("requester")),
		Department: strings.TrimSpace(r.PostFormValue("department")),
		Module:     strings.TrimSpace(r.PostFormValue("module")),
		Summary:    strings.TrimSpace(r.PostFormValue("summary")),
		Detail:     r.PostFormValue("detail"),
		Status:     model.Status(strings.TrimSpace(r.PostFormValue("status"))),
		PIC:        strings.TrimSpace(r.PostFormValue("pic")),
	}
	sub.Version = strings.TrimSpace(r.PostFormValue("version"))
	sub.RemoveIDs = append([]string(nil), r.PostForm["remove_attachment"]...)
	return sub, nil, false
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	if !model.CanAdd(actor) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền thêm công việc", model.ErrForbidden.Error(), "/tasks")
		return
	}

	sub, fileErr, handled := s.parseTaskSubmission(w, r, "/tasks/new")
	if handled {
		return
	}
	if fileErr != nil {
		status, ok := isFormSubmissionError(fileErr)
		if !ok {
			status = http.StatusBadRequest
		}
		base := s.basePage(w, r, "Thêm công việc", false)
		base.Error = fileErr.Error()
		s.renderer.render(w, status, "task_form.html", taskFormPageData{
			pageBase: base,
			Task:     sub.Task,
			Statuses: model.AllStatus(),
			IsEdit:   false,
		})
		return
	}

	if _, err := s.tasks.AddWithAttachments(r.Context(), actor, sub.Task, sub.Uploads); err != nil {
		if status, ok := isFormSubmissionError(err); ok {
			base := s.basePage(w, r, "Thêm công việc", false)
			base.Error = err.Error()
			s.renderer.render(w, status, "task_form.html", taskFormPageData{
				pageBase: base,
				Task:     sub.Task,
				Statuses: model.AllStatus(),
				IsEdit:   false,
			})
			return
		}
		s.renderServiceError(w, r, err, "/tasks/new")
		return
	}

	s.events.Publish()
	s.setFlash(w, "created")
	http.Redirect(w, r, "/tasks", http.StatusSeeOther)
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

	attachments, err := s.tasks.ListAttachments(r.Context(), actor, task.ID)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks/"+task.ID)
		return
	}

	s.renderer.render(w, http.StatusOK, "task_form.html", taskFormPageData{
		pageBase:    s.basePage(w, r, "Sửa "+task.ID, false),
		Task:        task,
		Attachments: attachments,
		Statuses:    model.AllStatus(),
		IsEdit:      true,
	})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	sub, fileErr, handled := s.parseTaskSubmission(w, r, "/tasks/"+id+"/edit")
	if handled {
		return
	}

	version, err := strconv.Atoi(sub.Version)
	if err != nil || version < 1 {
		s.renderError(w, r, http.StatusBadRequest, "Thiếu thông tin phiên bản", "Trường version không hợp lệ, vui lòng tải lại trang sửa.", "/tasks/"+id+"/edit")
		return
	}

	input := sub.Task
	input.ID = id
	input.Version = version

	renderEditFormErr := func(status int, msg string) {
		attachments, _ := s.tasks.ListAttachments(r.Context(), actor, id)
		base := s.basePage(w, r, "Sửa "+id, false)
		base.Error = msg
		s.renderer.render(w, status, "task_form.html", taskFormPageData{
			pageBase:    base,
			Task:        input,
			Attachments: attachments,
			Statuses:    model.AllStatus(),
			IsEdit:      true,
		})
	}

	if fileErr != nil {
		status, ok := isFormSubmissionError(fileErr)
		if !ok {
			status = http.StatusBadRequest
		}
		renderEditFormErr(status, fileErr.Error())
		return
	}

	if err := s.tasks.UpdateWithAttachments(r.Context(), actor, input, sub.Uploads, sub.RemoveIDs); err != nil {
		if status, ok := isFormSubmissionError(err); ok {
			renderEditFormErr(status, err.Error())
			return
		}
		s.renderServiceError(w, r, err, "/tasks/"+id+"/edit")
		return
	}

	s.events.Publish()
	s.setFlash(w, "updated")
	http.Redirect(w, r, "/tasks/"+url.PathEscape(id), http.StatusSeeOther)
}

// --- Xem trực tiếp (ảnh/PDF) & Tải xuống tệp đính kèm ---

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	// Nới WriteTimeout riêng cho tải tệp lớn (tới 5 MiB).
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(attachmentIOTimeout))

	att, err := s.tasks.GetAttachment(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	disposition := "attachment"
	if r.URL.Query().Get("download") != "1" && att.IsInlinePreviewable() {
		disposition = "inline"
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", att.ContentType)
	w.Header().Set("Content-Disposition", formatContentDisposition(disposition, att.Filename))
	w.Header().Set("Content-Length", strconv.Itoa(len(att.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(att.Data)
}

func formatContentDisposition(disposition, filename string) string {
	clean := model.SanitizeFilename(filename)
	if clean == "" {
		clean = "attachment"
	}
	var ascii strings.Builder
	for _, r := range clean {
		if r >= 0x20 && r <= 0x7E && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	fallback := ascii.String()
	if strings.Trim(fallback, "_") == "" {
		fallback = "attachment"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, fallback, url.PathEscape(clean))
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
		pageBase: s.basePage(w, r, "Xóa "+task.ID, true),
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

	s.events.Publish()
	s.setFlash(w, "deleted")
	http.Redirect(w, r, "/tasks", http.StatusSeeOther)
}

// --- Đổi mật khẩu của chính mình ---

func (s *Server) handleChangePasswordPage(w http.ResponseWriter, r *http.Request) {
	s.renderer.render(w, http.StatusOK, "change_password.html", s.basePage(w, r, "Đổi mật khẩu", true))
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

		base := s.basePage(w, r, "Đổi mật khẩu", true)
		base.Error = msg
		s.renderer.render(w, status, "change_password.html", base)
		return
	}

	// Phiên cũ đã bị xóa trong DB -> xóa cookie trình duyệt và chuyển về trang đăng nhập.
	http.SetCookie(w, s.auth.ClearSessionCookie())
	s.setFlash(w, "password_changed")
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

// --- Dashboard thống kê (chỉ dành cho Admin) ---

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	stats, err := s.tasks.Dashboard(r.Context(), actor)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	s.renderer.render(w, http.StatusOK, "dashboard.html", dashboardPageData{
		pageBase: s.basePage(w, r, "Dashboard thống kê", false),
		Stats:    stats,
		Statuses: model.AllStatus(),
	})
}

// --- Quản lý người dùng (Admin) ---

func (s *Server) renderUsersPage(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	actor, _ := currentUser(r.Context())
	users, err := s.auth.ListUsers(r.Context(), actor)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	base := s.basePage(w, r, "Quản lý người dùng", false)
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
	s.setFlash(w, "user_created")
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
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
	s.setFlash(w, "role_updated")
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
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
	s.setFlash(w, "status_updated")
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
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
	s.setFlash(w, "password_reset")
	http.Redirect(w, r, "/admin/users", http.StatusSeeOther)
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
