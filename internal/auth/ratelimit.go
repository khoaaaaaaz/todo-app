package auth

import (
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"todo-app/internal/model"
)

// ErrRateLimited được trả về khi IP hoặc tài khoản vượt ngưỡng thử đăng nhập cho phép.
var ErrRateLimited = errors.New("bạn đã thử đăng nhập quá nhiều lần, vui lòng thử lại sau")

const (
	DefaultIPMaxAttempts   = 10
	DefaultIPWindow        = 1 * time.Minute
	DefaultUserMaxFailures = 5
	DefaultUserLockWindow  = 15 * time.Minute
	DefaultCleanupInterval = 5 * time.Minute
	defaultMaxMapEntries   = 10_000
)

// LimiterConfig cấu hình ngưỡng giới hạn cho LoginLimiter.
type LimiterConfig struct {
	IPMaxAttempts   int
	IPWindow        time.Duration
	UserMaxFailures int
	UserLockWindow  time.Duration
	CleanupInterval time.Duration
	Now             func() time.Time
}

type attemptBucket struct {
	count     int
	expiresAt time.Time
}

// LoginLimiter chống brute-force và treo CPU (PBKDF2) bằng 2 lớp giới hạn:
// 1) Theo địa chỉ IP (kiểm tra trước khi băm PBKDF2).
// 2) Theo username khi đăng nhập sai nhiều lần (tự động mở khóa sau UserLockWindow).
// An toàn đồng thời với sync.Mutex và có cơ chế dọn dẹp bộ nhớ định kỳ.
type LoginLimiter struct {
	mu              sync.Mutex
	ipMaxAttempts   int
	ipWindow        time.Duration
	userMaxFailures int
	userLockWindow  time.Duration
	cleanupInterval time.Duration
	now             func() time.Time

	lastCleanup  time.Time
	ipBuckets    map[string]attemptBucket
	userFailures map[string]attemptBucket
}

// NewLoginLimiter khởi tạo LoginLimiter với giá trị mặc định an toàn nếu cấu hình bằng 0.
func NewLoginLimiter(cfg LimiterConfig) *LoginLimiter {
	if cfg.IPMaxAttempts <= 0 {
		cfg.IPMaxAttempts = DefaultIPMaxAttempts
	}
	if cfg.IPWindow <= 0 {
		cfg.IPWindow = DefaultIPWindow
	}
	if cfg.UserMaxFailures <= 0 {
		cfg.UserMaxFailures = DefaultUserMaxFailures
	}
	if cfg.UserLockWindow <= 0 {
		cfg.UserLockWindow = DefaultUserLockWindow
	}
	if cfg.CleanupInterval <= 0 {
		cfg.CleanupInterval = DefaultCleanupInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	return &LoginLimiter{
		ipMaxAttempts:   cfg.IPMaxAttempts,
		ipWindow:        cfg.IPWindow,
		userMaxFailures: cfg.UserMaxFailures,
		userLockWindow:  cfg.UserLockWindow,
		cleanupInterval: cfg.CleanupInterval,
		now:             cfg.Now,
		lastCleanup:     cfg.Now(),
		ipBuckets:       make(map[string]attemptBucket),
		userFailures:    make(map[string]attemptBucket),
	}
}

// AllowIP kiểm tra và ghi nhận một lượt thử đăng nhập từ địa chỉ IP (gọi TRƯỚC khi chạy PBKDF2).
// Trả về false nếu IP đã vượt ngưỡng trong cửa sổ IPWindow.
func (l *LoginLimiter) AllowIP(ip string) bool {
	ip = strings.TrimSpace(ip)
	if ip == "" {
		ip = "unknown"
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.maybeCleanupLocked(now)

	b, ok := l.ipBuckets[ip]
	if !ok || !now.Before(b.expiresAt) {
		l.ipBuckets[ip] = attemptBucket{
			count:     1,
			expiresAt: now.Add(l.ipWindow),
		}
		return true
	}

	if b.count >= l.ipMaxAttempts {
		return false
	}

	b.count++
	l.ipBuckets[ip] = b
	return true
}

// IsUsernameBlocked trả về true nếu username đang bị tạm khóa do đăng nhập sai quá số lần cho phép.
// Sau khi hết thời hạn UserLockWindow, tài khoản tự động được mở khóa.
func (l *LoginLimiter) IsUsernameBlocked(username string) bool {
	u := model.NormalizeUsername(username)
	if u == "" {
		return false
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.maybeCleanupLocked(now)

	b, ok := l.userFailures[u]
	if !ok {
		return false
	}
	if !now.Before(b.expiresAt) {
		delete(l.userFailures, u)
		return false
	}
	return b.count >= l.userMaxFailures
}

// RecordLoginFailure ghi nhận một lần đăng nhập sai cho username.
func (l *LoginLimiter) RecordLoginFailure(username string) {
	u := model.NormalizeUsername(username)
	if u == "" {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	l.maybeCleanupLocked(now)

	b, ok := l.userFailures[u]
	if !ok || !now.Before(b.expiresAt) {
		l.userFailures[u] = attemptBucket{
			count:     1,
			expiresAt: now.Add(l.userLockWindow),
		}
		return
	}

	b.count++
	b.expiresAt = now.Add(l.userLockWindow)
	l.userFailures[u] = b
}

// ResetUsername xóa bộ đếm sai của username sau khi đăng nhập thành công.
func (l *LoginLimiter) ResetUsername(username string) {
	u := model.NormalizeUsername(username)
	if u == "" {
		return
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.userFailures, u)
}

// Cleanup chủ động dọn toàn bộ các mục đã hết hạn khỏi bộ nhớ.
func (l *LoginLimiter) Cleanup() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.cleanupLocked(l.now())
}

func (l *LoginLimiter) maybeCleanupLocked(now time.Time) {
	if now.Sub(l.lastCleanup) >= l.cleanupInterval ||
		len(l.ipBuckets) >= defaultMaxMapEntries ||
		len(l.userFailures) >= defaultMaxMapEntries {
		l.cleanupLocked(now)
	}
}

func (l *LoginLimiter) cleanupLocked(now time.Time) {
	for k, b := range l.ipBuckets {
		if !now.Before(b.expiresAt) {
			delete(l.ipBuckets, k)
		}
	}
	for k, b := range l.userFailures {
		if !now.Before(b.expiresAt) {
			delete(l.userFailures, k)
		}
	}
	l.lastCleanup = now
}

// ClientIP trích xuất IP thật của client.
// Khi trustProxy == false: bỏ qua hoàn toàn X-Forwarded-For, chỉ dùng RemoteAddr.
// Khi trustProxy == true: lấy mục IP hợp lệ tính từ PHẢI sang (mặc định 1 lớp proxy),
// tuyệt đối KHÔNG lấy mục đầu tiên vì client có thể tự chèn IP giả vào đầu X-Forwarded-For.
func ClientIP(r *http.Request, trustProxy bool) string {
	return ClientIPWithHops(r, trustProxy, 1)
}

// ClientIPWithHops cho phép chọn số lớp reverse proxy tin cậy (trustedHops >= 1) tính từ bên phải X-Forwarded-For.
func ClientIPWithHops(r *http.Request, trustProxy bool, trustedHops int) string {
	if r == nil {
		return ""
	}
	if trustedHops < 1 {
		trustedHops = 1
	}

	if trustProxy {
		// Trên Render (chạy sau Cloudflare), edge proxy ghi đè CF-Connecting-IP và True-Client-IP
		// bằng đúng 1 IP thật của client, không bị ảnh hưởng bởi X-Forwarded-For giả mạo hay
		// IP load balancer nội bộ xoay vòng ở cuối chuỗi X-Forwarded-For.
		for _, headerName := range []string{"CF-Connecting-IP", "True-Client-IP"} {
			if ip, ok := parseSingleIP(r.Header.Get(headerName)); ok {
				return ip
			}
		}

		ips := parseForwardedIPs(r.Header.Values("X-Forwarded-For"))
		if len(ips) > 0 {
			idx := len(ips) - trustedHops
			if idx < 0 {
				idx = 0
			}
			return ips[idx]
		}
	}

	return extractRemoteIP(r.RemoteAddr)
}

func parseSingleIP(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	addr, err := netip.ParseAddr(raw)
	if err != nil {
		return "", false
	}
	return addr.Unmap().String(), true
}

func parseForwardedIPs(headerValues []string) []string {
	var ips []string
	for _, header := range headerValues {
		for _, part := range strings.Split(header, ",") {
			raw := strings.TrimSpace(part)
			if raw == "" {
				continue
			}
			if addr, err := netip.ParseAddr(raw); err == nil {
				ips = append(ips, addr.Unmap().String())
			}
		}
	}
	return ips
}

func extractRemoteIP(remoteAddr string) string {
	remoteAddr = strings.TrimSpace(remoteAddr)
	if remoteAddr == "" {
		return ""
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	if addr, err := netip.ParseAddr(strings.TrimSpace(host)); err == nil {
		return addr.Unmap().String()
	}
	return host
}
