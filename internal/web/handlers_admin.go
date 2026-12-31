package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"todo-app/internal/auth"
	"todo-app/internal/model"
)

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
