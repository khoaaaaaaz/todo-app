package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"todo-app/internal/model"
)

const (
	SessionCookieName = "todo_session"
	DefaultSessionTTL = 7 * 24 * time.Hour

	// Giá trị băm giả hợp lệ (32 byte hash, 16 byte salt) dùng khi username không tồn tại
	// để thời gian phản hồi ngang bằng với sai mật khẩu, chống dò tài khoản theo thời gian.
	dummyPasswordHashHex = "0000000000000000000000000000000000000000000000000000000000000000"
	dummyPasswordSaltHex = "00000000000000000000000000000000"
)

var (
	ErrInvalidCredentials = errors.New("tên đăng nhập hoặc mật khẩu không đúng")
	ErrAccountDisabled    = errors.New("tài khoản đã bị khóa")
	ErrUnauthenticated    = errors.New("phiên đăng nhập không hợp lệ hoặc đã hết hạn")
	ErrUserExists         = errors.New("tên đăng nhập đã tồn tại")
	ErrUserNotFound       = errors.New("không tìm thấy tài khoản")
	ErrLastAdmin          = errors.New("không thể khóa hoặc hạ quyền quản trị viên đang hoạt động cuối cùng")
)

// Options cấu hình cho dịch vụ xác thực & quản lý người dùng.
type Options struct {
	SessionTTL   time.Duration
	SecureCookie bool
	Limiter      *LoginLimiter
	Now          func() time.Time
	Logger       *slog.Logger

	// iterations dùng nội bộ trong Unit Test để chạy nhanh; mặc định luôn là DefaultPBKDF2Iterations (600.000).
	iterations int
}

// Service xử lý đăng nhập, xác thực phiên (JOIN sessions + users) và quản lý người dùng.
type Service struct {
	db           *sql.DB
	sessionTTL   time.Duration
	secureCookie bool
	limiter      *LoginLimiter
	now          func() time.Time
	logger       *slog.Logger
	iterations   int
}

// NewService khởi tạo auth.Service gắn với kết nối *sql.DB (SQLite cục bộ hoặc Turso).
func NewService(db *sql.DB, opts Options) *Service {
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = DefaultSessionTTL
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Limiter == nil {
		opts.Limiter = NewLoginLimiter(LimiterConfig{Now: opts.Now})
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.iterations <= 0 {
		opts.iterations = DefaultPBKDF2Iterations
	}

	return &Service{
		db:           db,
		sessionTTL:   opts.SessionTTL,
		secureCookie: opts.SecureCookie,
		limiter:      opts.Limiter,
		now:          opts.Now,
		logger:       opts.Logger,
		iterations:   opts.iterations,
	}
}

// Login kiểm tra rate-limit (IP + username) TRƯỚC khi băm PBKDF2, xác thực mật khẩu,
// và tạo phiên mới với token sinh từ crypto/rand.Text() (DB chỉ lưu SHA-256 của token).
func (s *Service) Login(ctx context.Context, clientIP, rawUsername, password string) (string, model.User, error) {
	username := model.NormalizeUsername(rawUsername)

	if !s.limiter.AllowIP(clientIP) {
		s.logger.Warn("chặn đăng nhập do vượt ngưỡng IP", "action", "auth.login", "ip", clientIP)
		return "", model.User{}, ErrRateLimited
	}
	if username != "" && s.limiter.IsUsernameBlocked(username) {
		s.logger.Warn("chặn đăng nhập do tài khoản tạm khóa vì sai nhiều lần", "action", "auth.login", "username", username)
		return "", model.User{}, ErrRateLimited
	}

	if username == "" || password == "" {
		if username != "" {
			s.limiter.RecordLoginFailure(username)
		}
		return "", model.User{}, ErrInvalidCredentials
	}

	var (
		storedUsername string
		passwordHash   string
		salt           string
		roleStr        string
		disabledInt    int
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT username, password_hash, salt, role, disabled
		FROM users
		WHERE username = ?`, username,
	).Scan(&storedUsername, &passwordHash, &salt, &roleStr, &disabledInt)
	if errors.Is(err, sql.ErrNoRows) {
		// Chạy băm giả cùng số vòng PBKDF2 để không lộ việc username có tồn tại hay không qua độ trễ.
		_ = verifyPasswordWithIterations(password, dummyPasswordHashHex, dummyPasswordSaltHex, s.iterations)
		s.limiter.RecordLoginFailure(username)
		s.logger.Warn("đăng nhập thất bại", "action", "auth.login", "username", username, "ip", clientIP)
		return "", model.User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", model.User{}, fmt.Errorf("không thể truy vấn tài khoản: %w", err)
	}

	if !verifyPasswordWithIterations(password, passwordHash, salt, s.iterations) {
		s.limiter.RecordLoginFailure(username)
		s.logger.Warn("đăng nhập thất bại do sai mật khẩu", "action", "auth.login", "username", username, "ip", clientIP)
		return "", model.User{}, ErrInvalidCredentials
	}

	if disabledInt != 0 {
		s.logger.Warn("từ chối đăng nhập do tài khoản bị khóa", "action", "auth.login", "username", storedUsername)
		return "", model.User{}, ErrAccountDisabled
	}

	user := model.User{
		Username: storedUsername,
		Role:     model.Role(roleStr),
		Disabled: false,
	}
	if !user.Role.IsValid() {
		return "", model.User{}, ErrInvalidCredentials
	}

	s.limiter.ResetUsername(storedUsername)

	rawToken := rand.Text()
	tokenHash := HashToken(rawToken)
	nowUnix := s.now().Unix()
	expiresAt := s.now().Add(s.sessionTTL).Unix()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", model.User{}, fmt.Errorf("không thể bắt đầu transaction tạo phiên: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// Tự động dọn phiên hết hạn mỗi khi có phiên mới được tạo.
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, nowUnix); err != nil {
		return "", model.User{}, fmt.Errorf("không thể dọn phiên hết hạn: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO sessions (token_hash, username, expires_at)
		VALUES (?, ?, ?)`, tokenHash, user.Username, expiresAt,
	); err != nil {
		return "", model.User{}, fmt.Errorf("không thể lưu phiên đăng nhập: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return "", model.User{}, fmt.Errorf("không thể commit phiên đăng nhập: %w", err)
	}

	s.logger.Info("đăng nhập thành công", "action", "auth.login", "actor", user.Username, "role", string(user.Role))
	return rawToken, user, nil
}

// NewSessionCookie tạo HTTP cookie an toàn (HttpOnly, SameSite=Lax, Secure theo APP_SECURE_COOKIE).
func (s *Service) NewSessionCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.sessionTTL.Seconds()),
	}
}

// ClearSessionCookie tạo cookie hết hạn ngay lập tức để xóa phiên ở trình duyệt khi đăng xuất.
func (s *Service) ClearSessionCookie() *http.Cookie {
	return &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   s.secureCookie,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	}
}

// Authenticate kiểm tra token phiên bằng cách luôn JOIN bảng sessions và users
// để mọi thay đổi về role hoặc khóa tài khoản có hiệu lực ngay lập tức.
func (s *Service) Authenticate(ctx context.Context, rawToken string) (model.User, error) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return model.User{}, ErrUnauthenticated
	}

	tokenHash := HashToken(rawToken)
	var (
		username    string
		roleStr     string
		disabledInt int
		expiresAt   int64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT u.username, u.role, u.disabled, s.expires_at
		FROM sessions s
		JOIN users u ON u.username = s.username
		WHERE s.token_hash = ?`, tokenHash,
	).Scan(&username, &roleStr, &disabledInt, &expiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return model.User{}, ErrUnauthenticated
	}
	if err != nil {
		return model.User{}, fmt.Errorf("không thể xác thực phiên đăng nhập: %w", err)
	}

	if expiresAt <= s.now().Unix() {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return model.User{}, ErrUnauthenticated
	}

	if disabledInt != 0 {
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE username = ?`, username)
		return model.User{}, ErrUnauthenticated
	}

	role := model.Role(roleStr)
	if !role.IsValid() {
		return model.User{}, ErrUnauthenticated
	}

	return model.User{
		Username: username,
		Role:     role,
		Disabled: false,
	}, nil
}

// AuthenticateRequest đọc cookie phiên từ HTTP request và xác thực người dùng.
func (s *Service) AuthenticateRequest(ctx context.Context, r *http.Request) (model.User, error) {
	if r == nil {
		return model.User{}, ErrUnauthenticated
	}
	c, err := r.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return model.User{}, ErrUnauthenticated
	}
	return s.Authenticate(ctx, c.Value)
}

// Logout xóa phiên hiện tại khỏi bảng sessions.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, HashToken(rawToken)); err != nil {
		return fmt.Errorf("không thể xóa phiên đăng xuất: %w", err)
	}
	return nil
}

// CleanupExpiredSessions xóa toàn bộ phiên đã hết hạn khỏi bảng sessions.
func (s *Service) CleanupExpiredSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, s.now().Unix())
	if err != nil {
		return 0, fmt.Errorf("không thể dọn phiên hết hạn: %w", err)
	}
	return res.RowsAffected()
}

// ChangePassword cho phép người dùng đang hoạt động tự đổi mật khẩu và hủy toàn bộ phiên cũ.
func (s *Service) ChangePassword(ctx context.Context, actor model.User, currentPassword, newPassword string) error {
	if actor.Disabled || !actor.Role.IsValid() {
		return model.ErrForbidden
	}
	if err := model.ValidatePassword(newPassword); err != nil {
		return err
	}

	username := model.NormalizeUsername(actor.Username)
	var (
		passwordHash string
		salt         string
		disabledInt  int
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT password_hash, salt, disabled
		FROM users
		WHERE username = ?`, username,
	).Scan(&passwordHash, &salt, &disabledInt)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("không thể đọc thông tin tài khoản: %w", err)
	}
	if disabledInt != 0 {
		return model.ErrForbidden
	}

	if !verifyPasswordWithIterations(currentPassword, passwordHash, salt, s.iterations) {
		return ErrInvalidCredentials
	}

	newHash, newSalt, err := hashPasswordWithIterations(newPassword, s.iterations)
	if err != nil {
		return err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction đổi mật khẩu: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if _, err := tx.ExecContext(ctx, `
		UPDATE users SET password_hash = ?, salt = ? WHERE username = ?`,
		newHash, newSalt, username,
	); err != nil {
		return fmt.Errorf("không thể cập nhật mật khẩu: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE username = ?`, username); err != nil {
		return fmt.Errorf("không thể hủy phiên cũ sau khi đổi mật khẩu: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit đổi mật khẩu: %w", err)
	}

	s.logger.Info("người dùng đã đổi mật khẩu và hủy phiên cũ", "action", "auth.change_password", "actor", username)
	return nil
}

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

	var (
		curRoleStr  string
		curDisabled int
	)
	err = tx.QueryRowContext(ctx, `SELECT role, disabled FROM users WHERE username = ?`, username).Scan(&curRoleStr, &curDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("không thể đọc thông tin tài khoản: %w", err)
	}

	if model.Role(curRoleStr) == model.RoleAdmin && curDisabled == 0 && newRole != model.RoleAdmin {
		activeAdmins, err := countActiveAdminsTx(ctx, tx)
		if err != nil {
			return err
		}
		if activeAdmins <= 1 {
			return ErrLastAdmin
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE users SET role = ? WHERE username = ?`, string(newRole), username); err != nil {
		return fmt.Errorf("không thể cập nhật vai trò: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit đổi vai trò: %w", err)
	}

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

	var (
		curRoleStr  string
		curDisabled int
	)
	err = tx.QueryRowContext(ctx, `SELECT role, disabled FROM users WHERE username = ?`, username).Scan(&curRoleStr, &curDisabled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("không thể đọc thông tin tài khoản: %w", err)
	}

	if disabled && model.Role(curRoleStr) == model.RoleAdmin && curDisabled == 0 {
		activeAdmins, err := countActiveAdminsTx(ctx, tx)
		if err != nil {
			return err
		}
		if activeAdmins <= 1 {
			return ErrLastAdmin
		}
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

	s.limiter.ResetUsername(username)
	s.logger.Info("quản trị viên đã đặt lại mật khẩu",
		"action", "user.reset_password",
		"actor", actor.Username,
		"target", username,
	)
	return nil
}

func countActiveAdminsTx(ctx context.Context, tx *sql.Tx) (int, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND disabled = 0`).Scan(&count); err != nil {
		return 0, fmt.Errorf("không thể đếm số quản trị viên đang hoạt động: %w", err)
	}
	return count, nil
}
