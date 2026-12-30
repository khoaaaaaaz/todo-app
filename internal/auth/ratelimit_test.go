package auth

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestLoginLimiter_PerIPWindowAndReset(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	limiter := NewLoginLimiter(LimiterConfig{
		IPMaxAttempts: 3,
		IPWindow:      1 * time.Minute,
		Now:           func() time.Time { return now },
	})

	for i := 1; i <= 3; i++ {
		if !limiter.AllowIP("203.0.113.10") {
			t.Fatalf("lượt thứ %d phải được phép", i)
		}
	}
	if limiter.AllowIP("203.0.113.10") {
		t.Fatal("lượt thứ 4 từ cùng IP phải bị chặn")
	}

	// IP khác vẫn được phép bình thường.
	if !limiter.AllowIP("203.0.113.11") {
		t.Fatal("IP khác phải được phép")
	}

	// Sau khi hết cửa sổ 1 phút, IP cũ tự động được mở lại.
	now = now.Add(1 * time.Minute)
	if !limiter.AllowIP("203.0.113.10") {
		t.Fatal("IP phải được mở lại sau khi hết cửa sổ thời gian")
	}
}

func TestLoginLimiter_PerUsernameLockoutAndAutoUnlock(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	limiter := NewLoginLimiter(LimiterConfig{
		UserMaxFailures: 3,
		UserLockWindow:  15 * time.Minute,
		Now:             func() time.Time { return now },
	})

	// Nhập sai 2 lần -> chưa bị khóa (kiểm tra cả chuẩn hóa hoa thường Khoa/khoa).
	limiter.RecordLoginFailure("Khoa")
	limiter.RecordLoginFailure(" khoa ")
	if limiter.IsUsernameBlocked("khoa") {
		t.Fatal("mới sai 2 lần chưa được khóa")
	}

	// Nhập sai lần 3 -> bị khóa tài khoản khoa, nhưng lan không bị ảnh hưởng.
	limiter.RecordLoginFailure("KHOA")
	if !limiter.IsUsernameBlocked("khoa") {
		t.Fatal("sai 3 lần phải khóa username khoa")
	}
	if limiter.IsUsernameBlocked("lan") {
		t.Fatal("username lan không được bị khóa")
	}

	// Sau 14 phút vẫn còn bị khóa.
	now = now.Add(14 * time.Minute)
	if !limiter.IsUsernameBlocked("khoa") {
		t.Fatal("chưa hết 15 phút vẫn phải bị khóa")
	}

	// Sau đủ 15 phút -> tự động mở khóa.
	now = now.Add(1 * time.Minute)
	if limiter.IsUsernameBlocked("khoa") {
		t.Fatal("sau 15 phút username phải tự động mở khóa")
	}

	// Kiểm tra ResetUsername xóa bộ đếm sai khi đăng nhập thành công.
	limiter.RecordLoginFailure("khoa")
	limiter.RecordLoginFailure("khoa")
	limiter.ResetUsername("  Khoa ")
	limiter.RecordLoginFailure("khoa")
	if limiter.IsUsernameBlocked("khoa") {
		t.Fatal("sau khi ResetUsername, 1 lần sai mới không được gây khóa")
	}
}

func TestLoginLimiter_PeriodicMemoryCleanup(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	limiter := NewLoginLimiter(LimiterConfig{
		IPMaxAttempts:   5,
		IPWindow:        1 * time.Minute,
		UserMaxFailures: 3,
		UserLockWindow:  2 * time.Minute,
		CleanupInterval: 5 * time.Minute,
		Now:             func() time.Time { return now },
	})

	limiter.AllowIP("198.51.100.1")
	limiter.AllowIP("198.51.100.2")
	limiter.RecordLoginFailure("alice")

	// Tiến thời gian vượt quá thời hạn hết hạn và CleanupInterval -> lần gọi mới tự dọn map cũ.
	now = now.Add(6 * time.Minute)
	limiter.AllowIP("198.51.100.3")

	limiter.mu.Lock()
	ipCount := len(limiter.ipBuckets)
	userCount := len(limiter.userFailures)
	limiter.mu.Unlock()

	if ipCount != 1 {
		t.Errorf("ipBuckets sau khi dọn = %d mục; mong muốn chỉ còn 1 mục mới", ipCount)
	}
	if userCount != 0 {
		t.Errorf("userFailures sau khi dọn = %d mục; mong muốn 0", userCount)
	}

	// Kiểm tra gọi Cleanup() trực tiếp.
	now = now.Add(2 * time.Minute)
	limiter.Cleanup()
	limiter.mu.Lock()
	ipCountAfter := len(limiter.ipBuckets)
	limiter.mu.Unlock()
	if ipCountAfter != 0 {
		t.Errorf("ipBuckets sau Cleanup() = %d; mong muốn 0", ipCountAfter)
	}
}

func TestClientIP_SpoofedXForwardedForProtection(t *testing.T) {
	tests := []struct {
		name           string
		remoteAddr     string
		xffHeaders     []string
		cfConnectingIP string
		trueClientIP   string
		trustProxy     bool
		trustedHops    int
		wantIP         string
	}{
		{
			name:           "trustProxy=false bỏ qua hoàn toàn X-Forwarded-For, CF-Connecting-IP và True-Client-IP giả mạo",
			remoteAddr:     "192.0.2.50:54321",
			xffHeaders:     []string{"1.2.3.4"},
			cfConnectingIP: "9.9.9.9",
			trueClientIP:   "8.8.8.8",
			trustProxy:     false,
			trustedHops:    1,
			wantIP:         "192.0.2.50",
		},
		{
			name:           "trustProxy=true trên Render/Cloudflare ưu tiên CF-Connecting-IP bất chấp XFF giả và LB nội bộ xoay vòng",
			remoteAddr:     "10.0.0.1:443",
			xffHeaders:     []string{"1.2.3.4, 203.0.113.77, 172.71.195.123, 10.226.90.65"},
			cfConnectingIP: "203.0.113.77",
			trustProxy:     true,
			trustedHops:    1,
			wantIP:         "203.0.113.77",
		},
		{
			name:         "trustProxy=true hỗ trợ True-Client-IP khi không có CF-Connecting-IP",
			remoteAddr:   "10.0.0.1:443",
			xffHeaders:   []string{"1.2.3.4, 10.226.90.65"},
			trueClientIP: "203.0.113.66",
			trustProxy:   true,
			trustedHops:  1,
			wantIP:       "203.0.113.66",
		},
		{
			name:        "trustProxy=true chống giả mạo XFF ở đầu chuỗi (chọn mục bên phải do proxy gắn)",
			remoteAddr:  "10.0.0.1:443",
			xffHeaders:  []string{"1.2.3.4, 203.0.113.77"},
			trustProxy:  true,
			trustedHops: 1,
			wantIP:      "203.0.113.77",
		},
		{
			name:        "trustProxy=true chống chèn nhiều header X-Forwarded-For",
			remoteAddr:  "10.0.0.1:443",
			xffHeaders:  []string{"8.8.8.8", "9.9.9.9, 203.0.113.88"},
			trustProxy:  true,
			trustedHops: 1,
			wantIP:      "203.0.113.88",
		},
		{
			name:        "trustProxy=true với 2 lớp proxy lấy IP thứ 2 từ phải sang",
			remoteAddr:  "10.0.0.1:443",
			xffHeaders:  []string{"1.1.1.1, 203.0.113.99, 10.20.30.40"},
			trustProxy:  true,
			trustedHops: 2,
			wantIP:      "203.0.113.99",
		},
		{
			name:        "trustProxy=true nhưng XFF rác thì quay về RemoteAddr",
			remoteAddr:  "[::ffff:203.0.113.5]:12345",
			xffHeaders:  []string{"not-an-ip, ???"},
			trustProxy:  true,
			trustedHops: 1,
			wantIP:      "203.0.113.5",
		},
		{
			name:        "trustProxy=true không có XFF thì dùng RemoteAddr",
			remoteAddr:  "127.0.0.1:8080",
			xffHeaders:  nil,
			trustProxy:  true,
			trustedHops: 1,
			wantIP:      "127.0.0.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/login", nil)
			req.RemoteAddr = tc.remoteAddr
			for _, h := range tc.xffHeaders {
				req.Header.Add("X-Forwarded-For", h)
			}
			if tc.cfConnectingIP != "" {
				req.Header.Set("CF-Connecting-IP", tc.cfConnectingIP)
			}
			if tc.trueClientIP != "" {
				req.Header.Set("True-Client-IP", tc.trueClientIP)
			}

			var got string
			if tc.trustedHops == 1 {
				got = ClientIP(req, tc.trustProxy)
			} else {
				got = ClientIPWithHops(req, tc.trustProxy, tc.trustedHops)
			}
			if got != tc.wantIP {
				t.Errorf("ClientIP() = %q; mong muốn %q", got, tc.wantIP)
			}
		})
	}
}

func TestLoginLimiter_ConcurrentAccessRaceFree(t *testing.T) {
	limiter := NewLoginLimiter(LimiterConfig{
		IPMaxAttempts:   100,
		UserMaxFailures: 50,
	})

	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				_ = limiter.AllowIP("203.0.113.1")
				limiter.RecordLoginFailure("khoa")
				_ = limiter.IsUsernameBlocked("khoa")
			}
		}()
	}
	wg.Wait()
}
