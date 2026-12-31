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
	"strings"
	"sync"
	"time"

	"todo-app/internal/model"
)

const (
	SessionCookieName      = "todo_session"
	DefaultSessionTTL      = 7 * 24 * time.Hour
	DefaultSessionCacheTTL = 15 * time.Second
	maxSessionCacheEntries = 2048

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
	SessionTTL      time.Duration
	SessionCacheTTL time.Duration // <= 0 dùng DefaultSessionCacheTTL (15s); đặt < 0 để tắt bộ đệm phiên
	SecureCookie    bool
	Limiter         *LoginLimiter
	Now             func() time.Time
	Logger          *slog.Logger

	// iterations dùng nội bộ trong Unit Test để chạy nhanh; mặc định luôn là DefaultPBKDF2Iterations (600.000).
	iterations int
}

type cachedSession struct {
	user        model.User
	expiresAt   int64
	cachedUntil time.Time
}

// Service xử lý đăng nhập, xác thực phiên (JOIN sessions + users) và quản lý người dùng.
type Service struct {
	db              *sql.DB
	sessionTTL      time.Duration
	sessionCacheTTL time.Duration
	secureCookie    bool
	limiter         *LoginLimiter
	now             func() time.Time
	logger          *slog.Logger
	iterations      int

	cacheMu      sync.RWMutex
	sessionCache map[string]cachedSession
	cacheEpoch   uint64
}

// NewService khởi tạo auth.Service gắn với kết nối *sql.DB (SQLite cục bộ hoặc Turso).
func NewService(db *sql.DB, opts Options) *Service {
	if opts.SessionTTL <= 0 {
		opts.SessionTTL = DefaultSessionTTL
	}
	cacheTTL := opts.SessionCacheTTL
	if cacheTTL == 0 {
		cacheTTL = DefaultSessionCacheTTL
	} else if cacheTTL < 0 {
		cacheTTL = 0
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
		db:              db,
		sessionTTL:      opts.SessionTTL,
		sessionCacheTTL: cacheTTL,
		secureCookie:    opts.SecureCookie,
		limiter:         opts.Limiter,
		now:             opts.Now,
		logger:          opts.Logger,
		iterations:      opts.iterations,
		sessionCache:    make(map[string]cachedSession),
	}
}

func (s *Service) readCachedSession(tokenHash string, now time.Time) (model.User, bool, uint64) {
	if s.sessionCacheTTL <= 0 {
		return model.User{}, false, 0
	}
	s.cacheMu.RLock()
	epoch := s.cacheEpoch
	entry, ok := s.sessionCache[tokenHash]
	s.cacheMu.RUnlock()
	if !ok {
		return model.User{}, false, epoch
	}
	if !now.Before(entry.cachedUntil) || entry.expiresAt <= now.Unix() {
		return model.User{}, false, epoch
	}
	return entry.user, true, epoch
}

func (s *Service) storeCachedSession(tokenHash string, user model.User, expiresAt int64, expectedEpoch uint64, checkEpoch bool) {
	if s.sessionCacheTTL <= 0 {
		return
	}
	now := s.now()
	if expiresAt <= now.Unix() {
		return
	}
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if checkEpoch && s.cacheEpoch != expectedEpoch {
		return
	}
	if len(s.sessionCache) >= maxSessionCacheEntries {
		nowUnix := now.Unix()
		for k, v := range s.sessionCache {
			if !now.Before(v.cachedUntil) || v.expiresAt <= nowUnix {
				delete(s.sessionCache, k)
			}
		}
		if len(s.sessionCache) >= maxSessionCacheEntries {
			clear(s.sessionCache)
		}
	}
	s.sessionCache[tokenHash] = cachedSession{
		user:        user,
		expiresAt:   expiresAt,
		cachedUntil: now.Add(s.sessionCacheTTL),
	}
}

func (s *Service) evictSessionToken(tokenHash string) {
	s.cacheMu.Lock()
	s.cacheEpoch++
	delete(s.sessionCache, tokenHash)
	s.cacheMu.Unlock()
}

func (s *Service) evictUserSessions(username string) {
	norm := model.NormalizeUsername(username)
	s.cacheMu.Lock()
	s.cacheEpoch++
	for k, v := range s.sessionCache {
		if v.user.Username == norm {
			delete(s.sessionCache, k)
		}
	}
	s.cacheMu.Unlock()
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

	s.storeCachedSession(tokenHash, user, expiresAt, 0, false)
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
	now := s.now()
	cachedUser, ok, epoch := s.readCachedSession(tokenHash, now)
	if ok {
		return cachedUser, nil
	}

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
		s.evictSessionToken(tokenHash)
		return model.User{}, ErrUnauthenticated
	}
	if err != nil {
		return model.User{}, fmt.Errorf("không thể xác thực phiên đăng nhập: %w", err)
	}

	if expiresAt <= s.now().Unix() {
		s.evictSessionToken(tokenHash)
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash)
		return model.User{}, ErrUnauthenticated
	}

	if disabledInt != 0 {
		s.evictUserSessions(username)
		_, _ = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE username = ?`, username)
		return model.User{}, ErrUnauthenticated
	}

	role := model.Role(roleStr)
	if !role.IsValid() {
		s.evictSessionToken(tokenHash)
		return model.User{}, ErrUnauthenticated
	}

	user := model.User{
		Username: username,
		Role:     role,
		Disabled: false,
	}
	s.storeCachedSession(tokenHash, user, expiresAt, epoch, true)
	return user, nil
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

// Logout xóa phiên hiện tại khỏi bảng sessions và bộ đệm phiên.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return nil
	}
	tokenHash := HashToken(rawToken)
	s.evictSessionToken(tokenHash)
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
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

	s.evictUserSessions(username)
	s.logger.Info("người dùng đã đổi mật khẩu và hủy phiên cũ", "action", "auth.change_password", "actor", username)
	return nil
}
