package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"todo-app/internal/model"
)

// Đảm bảo tại thời điểm biên dịch rằng *SQLiteStorage triển khai đầy đủ interface Storage.
var _ Storage = (*SQLiteStorage)(nil)

// SQLiteStorage triển khai Storage trên *sql.DB (chạy chung cho cả SQLite cục bộ và Turso libSQL).
type SQLiteStorage struct {
	db *sql.DB
}

// NewSQLiteStorage tạo một SQLiteStorage gắn với kết nối *sql.DB đã mở và migrate.
func NewSQLiteStorage(db *sql.DB) *SQLiteStorage {
	return &SQLiteStorage{db: db}
}

// Add cấp ID mới theo bộ đếm ngày (001..999) và lưu công việc với version = 1 trong cùng 1 transaction.
// Nếu số lượng việc trong ngày đã đạt 999, hàm trả về model.ErrLimit và không tăng bộ đếm.
func (s *SQLiteStorage) Add(ctx context.Context, t model.Task) (model.Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Task{}, fmt.Errorf("không thể bắt đầu transaction thêm công việc: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	// Tăng bộ đếm nguyên tử trong 1 câu lệnh duy nhất để tránh xung đột ghi trên Turso.
	// Khi seq đã bằng 999, mệnh đề WHERE seq < 999 không khớp nên không tăng seq và trả sql.ErrNoRows.
	var nextSeq int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO counters (date, seq) VALUES (?, 1)
		ON CONFLICT(date) DO UPDATE SET seq = seq + 1 WHERE seq < 999
		RETURNING seq`, t.Date,
	).Scan(&nextSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Task{}, model.ErrLimit
	}
	if err != nil {
		return model.Task{}, fmt.Errorf("không thể cấp số thứ tự cho ngày %q: %w", t.Date, err)
	}

	id, err := model.NewID(t.Date, nextSeq)
	if err != nil {
		return model.Task{}, err
	}

	t.ID = id
	t.Version = 1

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (id, date, requester, department, module, summary, detail, status, pic, updated_date, created_by, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Date, t.Requester, t.Department, t.Module, t.Summary, t.Detail, string(t.Status), t.PIC, t.UpdatedDate, t.CreatedBy, t.Version,
	); err != nil {
		return model.Task{}, fmt.Errorf("không thể lưu công việc %q: %w", t.ID, err)
	}

	if err := tx.Commit(); err != nil {
		return model.Task{}, fmt.Errorf("không thể commit công việc %q: %w", t.ID, err)
	}

	return t, nil
}

// Get lấy chi tiết một công việc theo ID. Không tìm thấy sẽ trả về model.ErrNotFound.
func (s *SQLiteStorage) Get(ctx context.Context, id string) (model.Task, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, date, requester, department, module, summary, detail, status, pic, updated_date, created_by, version
		FROM tasks
		WHERE id = ?`, id)

	task, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Task{}, model.ErrNotFound
	}
	if err != nil {
		return model.Task{}, fmt.Errorf("không thể đọc công việc %q: %w", id, err)
	}
	return task, nil
}

// Update cập nhật công việc theo Optimistic Locking (WHERE id = ? AND version = ?).
// Không cho phép sửa ID hoặc created_by. Trả về model.ErrConflict nếu version đã cũ,
// hoặc model.ErrNotFound nếu ID không tồn tại.
func (s *SQLiteStorage) Update(ctx context.Context, t model.Task) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("không thể bắt đầu transaction cập nhật công việc: %w", err)
	}
	defer func() {
		_ = tx.Rollback()
	}()

	res, err := tx.ExecContext(ctx, `
		UPDATE tasks
		SET date = ?, requester = ?, department = ?, module = ?, summary = ?, detail = ?, status = ?, pic = ?, updated_date = ?, version = version + 1
		WHERE id = ? AND version = ?`,
		t.Date, t.Requester, t.Department, t.Module, t.Summary, t.Detail, string(t.Status), t.PIC, t.UpdatedDate, t.ID, t.Version,
	)
	if err != nil {
		return fmt.Errorf("không thể cập nhật công việc %q: %w", t.ID, err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("không thể kiểm tra số dòng cập nhật của %q: %w", t.ID, err)
	}

	if affected == 0 {
		var exists int
		err = tx.QueryRowContext(ctx, `SELECT 1 FROM tasks WHERE id = ?`, t.ID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("không thể kiểm tra sự tồn tại của công việc %q: %w", t.ID, err)
		}
		return model.ErrConflict
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit cập nhật công việc %q: %w", t.ID, err)
	}
	return nil
}

// Delete xóa một công việc theo ID (không giảm bộ đếm counters để không tái sử dụng ID).
// Không tìm thấy sẽ trả về model.ErrNotFound.
func (s *SQLiteStorage) Delete(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("không thể xóa công việc %q: %w", id, err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("không thể kiểm tra số dòng đã xóa của %q: %w", id, err)
	}
	if affected == 0 {
		return model.ErrNotFound
	}
	return nil
}

// List trả về danh sách công việc thỏa mãn bộ lọc f, sắp xếp giảm dần theo ID.
// Date và Status được lọc bằng SQL; Module được lọc bằng model.Filter.Match trong Go
// để đảm bảo khớp chuỗi con tiếng Việt có dấu không phân biệt hoa thường.
func (s *SQLiteStorage) List(ctx context.Context, f model.Filter) ([]model.Task, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}

	var conditions []string
	var args []any

	if d := strings.TrimSpace(f.Date); d != "" {
		conditions = append(conditions, "date = ?")
		args = append(args, d)
	}
	if st := strings.TrimSpace(string(f.Status)); st != "" {
		conditions = append(conditions, "status = ?")
		args = append(args, st)
	}

	query := `SELECT id, date, requester, department, module, summary, detail, status, pic, updated_date, created_by, version FROM tasks`
	if len(conditions) > 0 {
		query += " WHERE " + strings.Join(conditions, " AND ")
	}
	query += " ORDER BY id DESC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("không thể truy vấn danh sách công việc: %w", err)
	}
	defer func() {
		_ = rows.Close()
	}()

	tasks := make([]model.Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("không thể đọc dòng dữ liệu công việc: %w", err)
		}
		if f.Match(task) {
			tasks = append(tasks, task)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lỗi khi duyệt kết quả truy vấn công việc: %w", err)
	}

	return tasks, nil
}

type taskScanner interface {
	Scan(dest ...any) error
}

func scanTask(sc taskScanner) (model.Task, error) {
	var (
		t      model.Task
		status string
	)
	err := sc.Scan(
		&t.ID,
		&t.Date,
		&t.Requester,
		&t.Department,
		&t.Module,
		&t.Summary,
		&t.Detail,
		&status,
		&t.PIC,
		&t.UpdatedDate,
		&t.CreatedBy,
		&t.Version,
	)
	if err != nil {
		return model.Task{}, err
	}
	t.Status = model.Status(status)
	return t, nil
}
