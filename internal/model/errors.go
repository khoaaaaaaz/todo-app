package model

import "errors"

var (
	ErrNotFound            = errors.New("không tìm thấy công việc")
	ErrForbidden           = errors.New("không có quyền thực hiện thao tác này")
	ErrConflict            = errors.New("công việc đã bị người khác thay đổi, vui lòng tải lại")
	ErrLimit               = errors.New("đã đạt giới hạn tối đa 999 công việc trong ngày")
	ErrInvalidInput        = errors.New("dữ liệu đầu vào không hợp lệ")
	ErrFileTooLarge        = errors.New("tệp đính kèm vượt quá dung lượng tối đa 5 MB")
	ErrUnsupportedFileType = errors.New("định dạng tệp đính kèm không được hỗ trợ (chỉ cho phép PDF, DOC/DOCX, XLS/XLSX, PNG, JPEG)")
	ErrTooManyAttachments  = errors.New("mỗi công việc chỉ được đính kèm tối đa 5 tệp")
)
