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
