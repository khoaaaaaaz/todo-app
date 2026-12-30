package model

import (
	"errors"
	"slices"
	"testing"
)

func TestAllStatus_ExactValues(t *testing.T) {
	want := []Status{"New", "In Progress", "Waiting", "Pending", "Done", "Cancel"}
	got := AllStatus()
	if !slices.Equal(got, want) {
		t.Errorf("AllStatus() = %v; mong muốn %v", got, want)
	}
}

func TestStatus_IsValid(t *testing.T) {
	tests := []struct {
		name   string
		status Status
		want   bool
	}{
		{name: "hợp lệ - New", status: Status("New"), want: true},
		{name: "hợp lệ - In Progress", status: Status("In Progress"), want: true},
		{name: "hợp lệ - Waiting", status: Status("Waiting"), want: true},
		{name: "hợp lệ - Pending", status: Status("Pending"), want: true},
		{name: "hợp lệ - Done", status: Status("Done"), want: true},
		{name: "hợp lệ - Cancel", status: Status("Cancel"), want: true},
		{name: "không hợp lệ - sai chính tả Wating", status: Status("Wating"), want: false},
		{name: "không hợp lệ - sai chính tả Cancle", status: Status("Cancle"), want: false},
		{name: "không hợp lệ - sai tên", status: Status("Doing"), want: false},
		{name: "không hợp lệ - sai chữ hoa thường", status: Status("new"), want: false},
		{name: "không hợp lệ - rỗng", status: Status(""), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.status.IsValid()
			if got != tc.want {
				t.Errorf("Status(%q).IsValid() = %v; mong muốn %v", tc.status, got, tc.want)
			}
		})
	}
}

func TestTask_Validate(t *testing.T) {
	tests := []struct {
		name      string
		task      Task
		wantErrIs error
	}{
		{
			name: "hợp lệ đầy đủ thông tin",
			task: Task{
				Date:        "2026-12-29",
				Requester:   "Nguyễn Văn An",
				Department:  "Phòng Kế Toán",
				Module:      "Auth",
				Summary:     "Sửa lỗi đăng nhập",
				Detail:      "Kiểm tra token hết hạn",
				Status:      StatusNew,
				PIC:         "Khoa",
				UpdatedDate: "2026-12-29",
				CreatedBy:   "khoa",
				Version:     1,
			},
			wantErrIs: nil,
		},
		{
			name: "hợp lệ tối thiểu - cho phép trống Requester, Department, Module, Detail, PIC",
			task: Task{
				Date:    "2026-12-29",
				Summary: "Họp đầu tuần",
				Status:  StatusWaiting,
			},
			wantErrIs: nil,
		},
		{
			name: "lỗi - sai định dạng ngày",
			task: Task{
				Date:    "29/12/2026",
				Summary: "Sửa lỗi đăng nhập",
				Status:  StatusNew,
			},
			wantErrIs: ErrInvalidInput,
		},
		{
			name: "lỗi - ngày không tồn tại trên lịch",
			task: Task{
				Date:    "2026-02-30",
				Summary: "Kiểm tra báo cáo",
				Status:  StatusNew,
			},
			wantErrIs: ErrInvalidInput,
		},
		{
			name: "lỗi - summary chỉ có khoảng trắng",
			task: Task{
				Date:    "2026-12-29",
				Summary: "   ",
				Status:  StatusInProgress,
			},
			wantErrIs: ErrInvalidInput,
		},
		{
			name: "lỗi - status không hợp lệ",
			task: Task{
				Date:    "2026-12-29",
				Summary: "Viết tài liệu",
				Status:  Status("Closed"),
			},
			wantErrIs: ErrInvalidInput,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.task.Validate()
			if tc.wantErrIs == nil {
				if err != nil {
					t.Errorf("Validate() lỗi không mong muốn = %v", err)
				}
				return
			}
			if !errors.Is(err, tc.wantErrIs) {
				t.Errorf("Validate() lỗi = %v; mong muốn khớp %v", err, tc.wantErrIs)
			}
		})
	}
}

func TestNewID(t *testing.T) {
	tests := []struct {
		name      string
		date      string
		seq       int
		want      string
		wantErrIs error
	}{
		{name: "seq nhỏ nhất (1)", date: "2026-12-29", seq: 1, want: "2026.12.29.001", wantErrIs: nil},
		{name: "seq 2 chữ số (42)", date: "2026-12-29", seq: 42, want: "2026.12.29.042", wantErrIs: nil},
		{name: "seq lớn nhất (999)", date: "2026-12-29", seq: 999, want: "2026.12.29.999", wantErrIs: nil},
		{name: "lỗi - seq bằng 0", date: "2026-12-29", seq: 0, want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - seq âm", date: "2026-12-29", seq: -5, want: "", wantErrIs: ErrInvalidInput},
		{name: "lỗi - seq vượt 999", date: "2026-12-29", seq: 1000, want: "", wantErrIs: ErrLimit},
		{name: "lỗi - ngày không hợp lệ", date: "2026-02-30", seq: 1, want: "", wantErrIs: ErrInvalidInput},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NewID(tc.date, tc.seq)
			if tc.wantErrIs == nil {
				if err != nil {
					t.Fatalf("NewID(%q, %d) lỗi không mong muốn = %v", tc.date, tc.seq, err)
				}
			} else if !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("NewID(%q, %d) lỗi = %v; mong muốn khớp %v", tc.date, tc.seq, err, tc.wantErrIs)
			}
			if got != tc.want {
				t.Errorf("NewID(%q, %d) = %q; mong muốn %q", tc.date, tc.seq, got, tc.want)
			}
		})
	}
}
