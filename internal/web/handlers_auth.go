package web

import (
	"errors"
	"net/http"
	"strings"

	"todo-app/internal/auth"
	"todo-app/internal/model"
)

func (s *Server) handleLoginPage(w http.ResponseWriter, r *http.Request) {
	if _, err := s.auth.AuthenticateRequest(r.Context(), r); err == nil {
		http.Redirect(w, r, "/tasks", http.StatusSeeOther)
		return
	}

	s.renderer.render(w, http.StatusOK, "login.html", loginPageData{
		pageBase: s.basePage(w, r, "Đăng nhập", true),
	})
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
