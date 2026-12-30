package model

import (
	"errors"
	"testing"
)

func TestFilter_Validate(t *testing.T) {
	tests := []struct {
		name      string
		filter    Filter
		wantErrIs error
	}{
		{name: "bộ lọc rỗng hợp lệ", filter: Filter{}, wantErrIs: nil},
		{name: "đủ 3 tiêu chí hợp lệ", filter: Filter{Date: "2026-12-29", Status: StatusDone, Module: "Auth"}, wantErrIs: nil},
		{name: "lỗi - ngày sai định dạng", filter: Filter{Date: "29-12-2026"}, wantErrIs: ErrInvalidInput},
		{name: "lỗi - status không hợp lệ", filter: Filter{Status: Status("Unknown")}, wantErrIs: ErrInvalidInput},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.filter.Validate()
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

func TestFilter_Match(t *testing.T) {
	task := Task{
		ID:      "2026.12.29.001",
		Date:    "2026-12-29",
		Module:  "Quản Lý Auth Service",
		Summary: "Sửa lỗi token",
		Status:  StatusInProgress,
	}

	tests := []struct {
		name   string
		filter Filter
		want   bool
	}{
		{name: "bộ lọc rỗng khớp mọi việc", filter: Filter{}, want: true},
		{name: "khớp ngày", filter: Filter{Date: "2026-12-29"}, want: true},
		{name: "khác ngày", filter: Filter{Date: "2026-12-30"}, want: false},
		{name: "khớp status", filter: Filter{Status: StatusInProgress}, want: true},
		{name: "khác status", filter: Filter{Status: StatusDone}, want: false},
		{name: "khớp module chuỗi con tiếng Anh không phân biệt hoa thường", filter: Filter{Module: "  auth  "}, want: true},
		{name: "khớp module chuỗi con tiếng Việt không phân biệt hoa thường", filter: Filter{Module: "quản lý"}, want: true},
		{name: "không khớp module", filter: Filter{Module: "Billing"}, want: false},
		{name: "kết hợp AND đúng cả 3", filter: Filter{Date: "2026-12-29", Status: StatusInProgress, Module: "SERVICE"}, want: true},
		{name: "kết hợp AND sai 1 tiêu chí", filter: Filter{Date: "2026-12-29", Status: StatusDone, Module: "auth"}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.filter.Match(task); got != tc.want {
				t.Errorf("Match() = %v; mong muốn %v", got, tc.want)
			}
		})
	}
}
