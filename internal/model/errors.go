package model

import "errors"

var (
	ErrNotFound     = errors.New("không tìm thấy công việc")
	ErrForbidden    = errors.New("không có quyền thực hiện thao tác này")
	ErrConflict     = errors.New("công việc đã bị người khác thay đổi, vui lòng tải lại")
	ErrLimit        = errors.New("đã đạt giới hạn tối đa 999 công việc trong ngày")
	ErrInvalidInput = errors.New("dữ liệu đầu vào không hợp lệ")
)
