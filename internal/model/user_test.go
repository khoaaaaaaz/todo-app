package model

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestAllRoles_ExactValues(t *testing.T) {
	want := []Role{"viewer", "member", "admin"}
	got := AllRoles()
	if !slices.Equal(got, want) {
		t.Errorf("AllRoles() = %v; mong muốn %v", got, want)
	}
}

func TestRole_IsValid(t *testing.T) {
	tests := []struct {
		name string
		role Role
		want bool
	}{
		{name: "hợp lệ - viewer", role: Role("viewer"), want: true},
		{name: "hợp lệ - member", role: Role("member"), want: true},
		{name: "hợp lệ - admin", role: Role("admin"), want: true},
		{name: "không hợp lệ - chữ hoa", role: Role("Admin"), want: false},
		{name: "không hợp lệ - vai trò lạ", role: Role("superadmin"), want: false},
		{name: "không hợp lệ - rỗng", role: Role(""), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.role.IsValid(); got != tc.want {
				t.Errorf("Role(%q).IsValid() = %v; mong muốn %v", tc.role, got, tc.want)
			}
		})
	}
}

func TestValidateUsername(t *testing.T) {
	tests := []struct {
		name      string
		raw       string
		want      string
		wantErrIs error
	}{
		{name: "chuẩn hóa cắt khoảng trắng và viết thường", raw: "  Khoa_Dev-01  ", want: "khoa_dev-01", wantErrIs: nil},
		{name: "độ dài tối thiểu 3 ký tự", raw: "abc", want: "abc", wantErrIs: nil},
		{name: "độ dài tối đa 32 ký tự", raw: strings.Repeat("a", 32), want: strings.Repeat("a", 32), wantErrIs: nil},
		{name: "lỗi - rỗng", raw: "   ", want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - quá ngắn (2 ký tự)", raw: "ab", want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - quá dài (33 ký tự)", raw: strings.Repeat("a", 33), want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - chứa khoảng trắng ở giữa", raw: "khoa dev", want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - chứa ký tự đặc biệt", raw: "khoa@gmail", want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - chứa tiếng Việt có dấu", raw: "khoá_01", want: "", wantErrIs: ErrInvalidInput},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateUsername(tc.raw)
			if tc.wantErrIs == nil {
				if err != nil {
					t.Fatalf("ValidateUsername(%q) lỗi không mong muốn = %v", tc.raw, err)
				}
			} else if !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("ValidateUsername(%q) lỗi = %v; mong muốn khớp %v", tc.raw, err, tc.wantErrIs)
			}
			if got != tc.want {
				t.Errorf("ValidateUsername(%q) = %q; mong muốn %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestValidatePassword(t *testing.T) {
	tests := []struct {
		name      string
		password  string
		wantErrIs error
	}{
		{name: "hợp lệ - đúng 8 ký tự ASCII", password: "12345678", wantErrIs: nil},
		{name: "hợp lệ - đúng 8 ký tự tiếng Việt có dấu", password: "mật_khẩu", wantErrIs: nil},
		{name: "hợp lệ - cụm mật khẩu có khoảng trắng", password: "my secret pass", wantErrIs: nil},
		{name: "lỗi - rỗng", password: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - toàn khoảng trắng (dù đủ 8 ký tự)", password: "        ", wantErrIs: ErrInvalidInput},
		{name: "lỗi - 7 ký tự ASCII", password: "1234567", wantErrIs: ErrInvalidInput},
		{name: "lỗi - 6 ký tự tiếng Việt (nhiều hơn 8 byte nhưng chưa đủ 8 ký tự)", password: "mậtmật", wantErrIs: ErrInvalidInput},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePassword(tc.password)
			if tc.wantErrIs == nil {
				if err != nil {
					t.Errorf("ValidatePassword(%q) lỗi không mong muốn = %v", tc.password, err)
				}
				return
			}
			if !errors.Is(err, tc.wantErrIs) {
				t.Errorf("ValidatePassword(%q) lỗi = %v; mong muốn khớp %v", tc.password, err, tc.wantErrIs)
			}
		})
	}
}

func TestCanAdd(t *testing.T) {
	tests := []struct {
		name string
		user User
		want bool
	}{
		{name: "viewer không được thêm", user: User{Username: "v1", Role: RoleViewer}, want: false},
		{name: "member được thêm", user: User{Username: "m1", Role: RoleMember}, want: true},
		{name: "admin được thêm", user: User{Username: "a1", Role: RoleAdmin}, want: true},
		{name: "member bị khóa không được thêm", user: User{Username: "m1", Role: RoleMember, Disabled: true}, want: false},
		{name: "admin bị khóa không được thêm", user: User{Username: "a1", Role: RoleAdmin, Disabled: true}, want: false},
		{name: "role không hợp lệ bị từ chối", user: User{Username: "x1", Role: Role("other")}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanAdd(tc.user); got != tc.want {
				t.Errorf("CanAdd(%+v) = %v; mong muốn %v", tc.user, got, tc.want)
			}
		})
	}
}

func TestCanModify(t *testing.T) {
	taskByKhoa := Task{ID: "2026.12.29.001", CreatedBy: "khoa"}
	taskNoOwner := Task{ID: "2026.12.29.002", CreatedBy: ""}

	tests := []struct {
		name string
		user User
		task Task
		want bool
	}{
		{name: "viewer không được sửa việc của mình", user: User{Username: "khoa", Role: RoleViewer}, task: taskByKhoa, want: false},
		{name: "viewer không được sửa việc người khác", user: User{Username: "lan", Role: RoleViewer}, task: taskByKhoa, want: false},
		{name: "member được sửa việc chính mình tạo", user: User{Username: "khoa", Role: RoleMember}, task: taskByKhoa, want: true},
		{name: "member khớp tên không phân biệt hoa thường", user: User{Username: "Khoa", Role: RoleMember}, task: taskByKhoa, want: true},
		{name: "member không được sửa việc người khác", user: User{Username: "lan", Role: RoleMember}, task: taskByKhoa, want: false},
		{name: "member có username rỗng không khớp việc thiếu CreatedBy", user: User{Username: "", Role: RoleMember}, task: taskNoOwner, want: false},
		{name: "member bị khóa không được sửa việc của mình", user: User{Username: "khoa", Role: RoleMember, Disabled: true}, task: taskByKhoa, want: false},
		{name: "admin được sửa việc của mình", user: User{Username: "khoa", Role: RoleAdmin}, task: taskByKhoa, want: true},
		{name: "admin được sửa việc người khác", user: User{Username: "boss", Role: RoleAdmin}, task: taskByKhoa, want: true},
		{name: "admin được sửa việc không có CreatedBy", user: User{Username: "boss", Role: RoleAdmin}, task: taskNoOwner, want: true},
		{name: "admin bị khóa không được sửa", user: User{Username: "boss", Role: RoleAdmin, Disabled: true}, task: taskByKhoa, want: false},
		{name: "role lạ bị từ chối", user: User{Username: "khoa", Role: Role("")}, task: taskByKhoa, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanModify(tc.user, tc.task); got != tc.want {
				t.Errorf("CanModify(%+v, %+v) = %v; mong muốn %v", tc.user, tc.task, got, tc.want)
			}
		})
	}
}

func TestCanManageUsers(t *testing.T) {
	tests := []struct {
		name string
		user User
		want bool
	}{
		{name: "viewer không được quản lý user", user: User{Username: "v1", Role: RoleViewer}, want: false},
		{name: "member không được quản lý user", user: User{Username: "m1", Role: RoleMember}, want: false},
		{name: "admin được quản lý user", user: User{Username: "a1", Role: RoleAdmin}, want: true},
		{name: "admin bị khóa không được quản lý user", user: User{Username: "a1", Role: RoleAdmin, Disabled: true}, want: false},
		{name: "role lạ bị từ chối", user: User{Username: "x1", Role: Role("root")}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanManageUsers(tc.user); got != tc.want {
				t.Errorf("CanManageUsers(%+v) = %v; mong muốn %v", tc.user, got, tc.want)
			}
		})
	}
}
