package storage

import (
	"context"

	"todo-app/internal/model"
)

// Storage định nghĩa hợp đồng lưu trữ công việc cho tầng Service.
// Mọi tầng phía trên chỉ phụ thuộc vào interface này, không phụ thuộc trực tiếp vào SQLite hay Turso.
type Storage interface {
	Add(ctx context.Context, t model.Task) (model.Task, error)
	Get(ctx context.Context, id string) (model.Task, error)
	Update(ctx context.Context, t model.Task) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, f model.Filter) ([]model.Task, error)
}

// AttachmentStorage định nghĩa các thao tác nguyên tử lưu/đọc tệp đính kèm của công việc.
// Mọi thay đổi công việc và tệp đính kèm đều chạy trong cùng một transaction.
type AttachmentStorage interface {
	AddWithAttachments(ctx context.Context, t model.Task, attachments []model.Attachment) (model.Task, error)
	UpdateWithAttachments(ctx context.Context, t model.Task, add []model.Attachment, removeIDs []string) error
	ListAttachments(ctx context.Context, taskID string) ([]model.Attachment, error)
	GetAttachment(ctx context.Context, id string) (model.Attachment, error)
	CountAttachmentsByTask(ctx context.Context, taskIDs []string) (map[string]int, error)
}

// TaskListWithCountsStorage là interface tùy chọn cho phép đọc danh sách công việc kèm
// số lượng tệp đính kèm trong một truy vấn SQL duy nhất (giảm số vòng gọi mạng tới Turso).
type TaskListWithCountsStorage interface {
	ListWithAttachmentCounts(ctx context.Context, f model.Filter) ([]model.Task, map[string]int, error)
}
