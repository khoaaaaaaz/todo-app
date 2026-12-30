package model

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MinUsernameLen = 3
	MaxUsernameLen = 32
	MinPasswordLen = 8
)

type Role string

const (
	RoleViewer Role = "viewer"
	RoleMember Role = "member"
	RoleAdmin  Role = "admin"
)

func AllRoles() []Role {
	return []Role{
		RoleViewer,
		RoleMember,
		RoleAdmin,
	}
}

func (r Role) IsValid() bool {
	for _, valid := range AllRoles() {
		if r == valid {
			return true
		}
	}
	return false
}

// User đại diện cho tài khoản đang thao tác trong hệ thống (không chứa mật khẩu/hash).
type User struct {
	Username string
	Role     Role
	Disabled bool
}

// NormalizeUsername chuẩn hóa tên đăng nhập: cắt khoảng trắng hai đầu và chuyển chữ thường.
func NormalizeUsername(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidateUsername chuẩn hóa và kiểm tra tên đăng nhập theo quy tắc:
// chỉ gồm a-z, 0-9, _, - và dài từ 3 đến 32 ký tự.
func ValidateUsername(raw string) (string, error) {
	u := NormalizeUsername(raw)
	if u == "" {
		return "", fmt.Errorf("%w: tên đăng nhập không được để trống", ErrInvalidInput)
	}

	n := utf8.RuneCountInString(u)
	if n < MinUsernameLen || n > MaxUsernameLen {
		return "", fmt.Errorf("%w: tên đăng nhập phải dài từ %d đến %d ký tự", ErrInvalidInput, MinUsernameLen, MaxUsernameLen)
	}

	for _, r := range u {
		isLower := r >= 'a' && r <= 'z'
		isDigit := r >= '0' && r <= '9'
		if !isLower && !isDigit && r != '_' && r != '-' {
			return "", fmt.Errorf("%w: tên đăng nhập chỉ được chứa a-z, 0-9, '_' hoặc '-'", ErrInvalidInput)
		}
	}

	return u, nil
}

// ValidatePassword kiểm tra mật khẩu đạt độ dài tối thiểu 8 ký tự (tính theo rune).
func ValidatePassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return fmt.Errorf("%w: mật khẩu không được để trống", ErrInvalidInput)
	}
	if utf8.RuneCountInString(password) < MinPasswordLen {
		return fmt.Errorf("%w: mật khẩu phải có ít nhất %d ký tự", ErrInvalidInput, MinPasswordLen)
	}
	return nil
}

// CanAdd trả về true nếu user đang hoạt động và có quyền thêm công việc mới (member, admin).
func CanAdd(u User) bool {
	if u.Disabled {
		return false
	}
	switch u.Role {
	case RoleMember, RoleAdmin:
		return true
	default:
		return false
	}
}

// CanModify trả về true nếu user đang hoạt động và có quyền sửa/xóa công việc t.
// admin được sửa/xóa mọi việc; member chỉ sửa/xóa việc do chính mình tạo.
func CanModify(u User, t Task) bool {
	if u.Disabled {
		return false
	}
	switch u.Role {
	case RoleAdmin:
		return true
	case RoleMember:
		actor := NormalizeUsername(u.Username)
		owner := NormalizeUsername(t.CreatedBy)
		return actor != "" && actor == owner
	default:
		return false
	}
}

// CanManageUsers trả về true nếu user đang hoạt động và có quyền quản lý tài khoản (admin).
func CanManageUsers(u User) bool {
	if u.Disabled {
		return false
	}
	return u.Role == RoleAdmin
}
