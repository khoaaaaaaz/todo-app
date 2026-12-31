package model

import (
	"fmt"
	"strings"
	"time"
)

// Filter chứa các tiêu chí lọc công việc.
// Các tiêu chí kết hợp theo logic AND; tiêu chí để trống sẽ được bỏ qua.
type Filter struct {
	Date       string
	Requester  string
	Department string
	Status     Status
	Module     string
}

// Validate kiểm tra định dạng của các tiêu chí lọc nếu người dùng có truyền vào.
func (f Filter) Validate() error {
	if d := strings.TrimSpace(f.Date); d != "" {
		if _, err := time.Parse(DateLayout, d); err != nil {
			return fmt.Errorf("%w: ngày lọc %q không hợp lệ (cần định dạng YYYY-MM-DD)", ErrInvalidInput, d)
		}
	}

	if s := Status(strings.TrimSpace(string(f.Status))); s != "" {
		if !s.IsValid() {
			return fmt.Errorf("%w: trạng thái lọc %q không hợp lệ", ErrInvalidInput, s)
		}
	}

	return nil
}

// Match trả về true nếu công việc t thỏa mãn toàn bộ các tiêu chí lọc khác rỗng.
func (f Filter) Match(t Task) bool {
	if d := strings.TrimSpace(f.Date); d != "" && t.Date != d {
		return false
	}

	if s := Status(strings.TrimSpace(string(f.Status))); s != "" && t.Status != s {
		return false
	}

	if r := strings.TrimSpace(f.Requester); r != "" {
		if !strings.Contains(strings.ToLower(t.Requester), strings.ToLower(r)) {
			return false
		}
	}

	if dep := strings.TrimSpace(f.Department); dep != "" {
		if !strings.Contains(strings.ToLower(t.Department), strings.ToLower(dep)) {
			return false
		}
	}

	if m := strings.TrimSpace(f.Module); m != "" {
		if !strings.Contains(strings.ToLower(t.Module), strings.ToLower(m)) {
			return false
		}
	}

	return true
}
