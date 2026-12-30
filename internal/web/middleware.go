package web

import (
	"context"
	"net/http"

	"todo-app/internal/auth"
	"todo-app/internal/model"
)

type userContextKey struct{}

func withUser(ctx context.Context, u model.User) context.Context {
	return context.WithValue(ctx, userContextKey{}, u)
}

func currentUser(ctx context.Context) (model.User, bool) {
	u, ok := ctx.Value(userContextKey{}).(model.User)
	return u, ok
}

type errorRenderer func(w http.ResponseWriter, r *http.Request, status int, heading, msg, backURL string)

// requireAuth bắt buộc người dùng phải có phiên đăng nhập hợp lệ (JOIN sessions + users).
// Nếu chưa đăng nhập hoặc phiên hết hạn/bị khóa, chuyển hướng 303 về /login.
func requireAuth(authSvc *auth.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, err := authSvc.AuthenticateRequest(r.Context(), r)
		if err != nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		ctx := withUser(r.Context(), user)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requireAdmin chỉ cho phép tài khoản admin đang hoạt động truy cập; các vai trò khác nhận 403 Forbidden.
func requireAdmin(renderErr errorRenderer, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, ok := currentUser(r.Context())
		if !ok || !model.CanManageUsers(user) {
			renderErr(w, r, http.StatusForbidden, "Không có quyền truy cập", "Chỉ quản trị viên mới được phép truy cập khu vực này.", "/tasks")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// newCSRFProtection bật bảo vệ CSRF chuẩn Go (http.CrossOriginProtection) cho mọi request ghi (POST...).
func newCSRFProtection(renderErr errorRenderer) *http.CrossOriginProtection {
	csrf := http.NewCrossOriginProtection()
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		renderErr(w, r, http.StatusForbidden, "Yêu cầu bị từ chối (CSRF)", "Yêu cầu chéo nguồn (cross-origin) không hợp lệ đã bị chặn để bảo vệ tài khoản của bạn.", "/tasks")
	}))
	return csrf
}
