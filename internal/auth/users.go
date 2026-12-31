package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"todo-app/internal/model"
)

// ListUsers trả danh sách toàn bộ tài khoản (chỉ dành cho admin).
func (s *Service) ListUsers(ctx context.Context, actor model.User) ([]model.User, error) {
	if !model.CanManageUsers(actor) {
		return nil, model.ErrForbidden
	}

	rows, err := s.db.QueryContext(ctx, `SELECT username, role, disabled FROM users ORDER BY username ASC`)
	if err != nil {
		return nil, fmt.Errorf("không thể truy vấn danh sách người dùng: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	users := make([]model.User, 0)
	for rows.Next() {
		var (
			u           model.User
			roleStr     string
			disabledInt int
		)
		if err := rows.Scan(&u.Username, &roleStr, &disabledInt); err != nil {
			return nil, fmt.Errorf("không thể đọc dòng người dùng: %w", err)
		}
		u.Role = model.Role(roleStr)
		u.Disabled = disabledInt != 0
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lỗi khi duyệt danh sách người dùng: %w", err)
	}
	return users, nil
}

// CreateUser tạo người dùng mới (chỉ dành cho admin).
func (s *Service) CreateUser(ctx context.Context, actor model.User, rawUsername, password string, role model.Role) (model.User, error) {
	if !model.CanManageUsers(actor) {
		return model.User{}, model.ErrForbidden
	}

	user, err := s.createUserInternal(ctx, rawUsername, password, role)
	if err != nil {
		return model.User{}, err
	}

	s.logger.Info("quản trị viên đã tạo tài khoản",
		"action", "user.create",
		"actor", actor.Username,
		"target", user.Username,
		"role", string(user.Role),
	)
	return user, nil
}

// CreateAdminFromEnv khởi tạo tài khoản admin từ biến môi trường APP_ADMIN_USERNAME và APP_ADMIN_PASSWORD
// (dùng cho lệnh `server -create-admin`). Tuyệt đối không in hay log mật khẩu.
func (s *Service) CreateAdminFromEnv(ctx context.Context) (model.User, error) {
	username := os.Getenv("APP_ADMIN_USERNAME")
	password := os.Getenv("APP_ADMIN_PASSWORD")
	if strings.TrimSpace(username) == "" || password == "" {
		return model.User{}, fmt.Errorf("%w: cần đặt đầy đủ APP_ADMIN_USERNAME và APP_ADMIN_PASSWORD", model.ErrInvalidInput)
	}

	user, err := s.createUserInternal(ctx, username, password, model.RoleAdmin)
	if err != nil {
		return model.User{}, err
	}

	s.logger.Info("đã khởi tạo tài khoản quản trị viên",
		"action", "user.bootstrap_admin",
		"username", user.Username,
	)
	return user, nil
}

func (s *Service) createUserInternal(ctx context.Context, rawUsername, password string, role model.Role) (model.User, error) {
	username, err := model.ValidateUsername(rawUsername)
	if err != nil {
		return model.User{}, err
	}
	if err := model.ValidatePassword(password); err != nil {
		return model.User{}, err
	}
	if !role.IsValid() {
		return model.User{}, fmt.Errorf("%w: vai trò %q không hợp lệ", model.ErrInvalidInput, role)
	}

	hashHex, saltHex, err := hashPasswordWithIterations(password, s.iterations)
	if err != nil {
		return model.User{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.User{}, fmt.Errorf("không thể bắt đầu transaction tạo tài khoản: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1 FROM users WHERE username = ?`, username).Scan(&exists)
	if err == nil {
		return model.User{}, ErrUserExists
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return model.User{}, fmt.Errorf("không thể kiểm tra tài khoản tồn tại: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO users (username, password_hash, salt, role, disabled)
		VALUES (?, ?, ?, ?, 0)`,
		username, hashHex, saltHex, string(role),
	); err != nil {
		return model.User{}, fmt.Errorf("không thể lưu tài khoản mới: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return model.User{}, fmt.Errorf("không thể commit tài khoản mới: %w", err)
	}

	return model.User{
		Username: username,
		Role:     role,
		Disabled: false,
	}, nil
}

// UpdateUserRole đổi vai trò của một người dùng (chỉ dành cho admin).
// Bước đếm và cập nhật nằm trong cùng 1 transaction để chặn hạ quyền admin đang hoạt động cuối cùng.
func (s *Service) UpdateUserRole(ctx context.Context, actor model.User, rawUsername string, newRole model.Role) error {
	if !model.CanManageUsers(actor) {
		return model.ErrForbidden
	}
	if !newRole.IsValid() {
		return fmt.Errorf("%w: vai trò %q không hợp lệ", model.ErrInvalidInput, newRole)
	}

	username := model.NormalizeUsername(rawUsername)
	if username == "" {
		return fmt.Errorf("%w: tên đăng nhập không được để trống", model.ErrInvalidInput)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction đổi quyền: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if err := ensureNotLastActiveAdminTx(ctx, tx, username, newRole != model.RoleAdmin); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE username = ?`, string(newRole), username); err != nil {
		return fmt.Errorf("không thể cập nhật vai trò: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit đổi vai trò: %w", err)
	}

	s.evictUserSessions(username)
	s.logger.Info("quản trị viên đã đổi vai trò tài khoản",
		"action", "user.update_role",
		"actor", actor.Username,
		"target", username,
		"role", string(newRole),
	)
	return nil
}

// SetUserDisabled khóa hoặc mở khóa tài khoản (chỉ dành cho admin).
// Chặn khóa admin đang hoạt động cuối cùng trong cùng 1 transaction; khi khóa sẽ xóa ngay toàn bộ phiên của user đó.
func (s *Service) SetUserDisabled(ctx context.Context, actor model.User, rawUsername string, disabled bool) error {
	if !model.CanManageUsers(actor) {
		return model.ErrForbidden
	}

	username := model.NormalizeUsername(rawUsername)
	if username == "" {
		return fmt.Errorf("%w: tên đăng nhập không được để trống", model.ErrInvalidInput)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction khóa/mở tài khoản: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if err := ensureNotLastActiveAdminTx(ctx, tx, username, disabled); err != nil {
		return err
	}

	disabledVal := 0
	if disabled {
		disabledVal = 1
	}
	if _, err := tx.ExecContext(ctx, `UPDATE users SET disabled = ? WHERE username = ?`, disabledVal, username); err != nil {
		return fmt.Errorf("không thể cập nhật trạng thái khóa: %w", err)
	}
	if disabled {
		if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE username = ?`, username); err != nil {
			return fmt.Errorf("không thể xóa phiên của tài khoản bị khóa: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit khóa/mở tài khoản: %w", err)
	}

	s.evictUserSessions(username)
	s.logger.Info("quản trị viên đã thay đổi trạng thái tài khoản",
		"action", "user.set_disabled",
		"actor", actor.Username,
		"target", username,
		"disabled", disabled,
	)
	return nil
}

// ResetPassword đặt lại mật khẩu cho người dùng (chỉ dành cho admin) và hủy toàn bộ phiên cũ của người đó.
func (s *Service) ResetPassword(ctx context.Context, actor model.User, rawUsername, newPassword string) error {
	if !model.CanManageUsers(actor) {
		return model.ErrForbidden
	}
	if err := model.ValidatePassword(newPassword); err != nil {
		return err
	}

	username := model.NormalizeUsername(rawUsername)
	if username == "" {
		return fmt.Errorf("%w: tên đăng nhập không được để trống", model.ErrInvalidInput)
	}

	hashHex, saltHex, err := hashPasswordWithIterations(newPassword, s.iterations)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction đặt lại mật khẩu: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	res, err := tx.ExecContext(ctx, `
		UPDATE users SET password_hash = ?, salt = ? WHERE username = ?`,
		hashHex, saltHex, username,
	)
	if err != nil {
		return fmt.Errorf("không thể đặt lại mật khẩu: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("không thể kiểm tra kết quả đặt lại mật khẩu: %w", err)
	}
	if affected == 0 {
		return ErrUserNotFound
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE username = ?`, username); err != nil {
		return fmt.Errorf("không thể xóa phiên cũ khi đặt lại mật khẩu: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit đặt lại mật khẩu: %w", err)
	}

	s.evictUserSessions(username)
	s.limiter.ResetUsername(username)
	s.logger.Info("quản trị viên đã đặt lại mật khẩu",
		"action", "user.reset_password",
		"actor", actor.Username,
		"target", username,
	)
	return nil
}

// ensureNotLastActiveAdminTx xác nhận tài khoản tồn tại và nếu thao tác làm mất quyền admin
// của một admin đang hoạt động thì phải còn ít nhất một admin hoạt động khác trong cùng transaction.
func ensureNotLastActiveAdminTx(ctx context.Context, tx *sql.Tx, username string, removesAdmin bool) error {
	var (
		curRoleStr  string
		curDisabled int
	)
	err := tx.QueryRowContext(ctx, `SELECT role, disabled FROM users WHERE username = ?`, username).Scan(&curRoleStr, &curDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("không thể đọc thông tin tài khoản: %w", err)
	}

	if removesAdmin && model.Role(curRoleStr) == model.RoleAdmin && curDisabled == 0 {
		activeAdmins, err := countActiveAdminsTx(ctx, tx)
		if err != nil {
			return err
		}
		if activeAdmins <= 1 {
			return ErrLastAdmin
		}
	}
	return nil
}

func countActiveAdminsTx(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&count); err != nil {
		return 0, fmt.Errorf("không thể đếm số quản trị viên đang hoạt động: %w", err)
	}
	return count, nil
}
