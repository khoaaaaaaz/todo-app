package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"todo-app/internal/model"
)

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

	renderCreateErr := func(status int, msg string) {
		base := s.basePage(w, r, "Thêm công việc", false)
		base.Error = msg
		s.renderer.render(w, status, "task_form.html", taskFormPageData{
			pageBase: base,
			Task:     sub.Task,
			Statuses: model.AllStatus(),
			IsEdit:   false,
		})
	}

	if fileErr != nil {
		status, ok := isFormSubmissionError(fileErr)
		if !ok {
			status = http.StatusBadRequest
		}
		renderCreateErr(status, fileErr.Error())
		return
	}

	if _, err := s.tasks.AddWithAttachments(r.Context(), actor, sub.Task, sub.Uploads); err != nil {
		if status, ok := isFormSubmissionError(err); ok {
			renderCreateErr(status, err.Error())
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

	// Kiểm tra tồn tại và quyền sở hữu trước khi đọc multipart upload (tránh người không có quyền đẩy 26 MiB lên server).
	existing, err := s.tasks.Get(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}
	if !model.CanModify(actor, existing) {
		s.renderError(w, r, http.StatusForbidden, "Không có quyền sửa công việc", model.ErrForbidden.Error(), "/tasks/"+existing.ID)
		return
	}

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
