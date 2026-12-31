package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"todo-app/internal/model"
)

func prepareAttachments(raw []model.Attachment, fallbackUploader string) ([]model.Attachment, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	prepared := make([]model.Attachment, 0, len(raw))
	nowRFC3339 := time.Now().UTC().Format(time.RFC3339)

	for _, att := range raw {
		cleanName, contentType, err := model.ValidateAttachment(att.Filename, att.Data)
		if err != nil {
			return nil, err
		}
		id := strings.TrimSpace(att.ID)
		if id == "" {
			id = rand.Text()
		}
		uploader := strings.TrimSpace(att.UploadedBy)
		if uploader == "" {
			uploader = fallbackUploader
		}
		createdAt := strings.TrimSpace(att.CreatedAt)
		if createdAt == "" {
			createdAt = nowRFC3339
		}
		prepared = append(prepared, model.Attachment{
			ID:          id,
			Filename:    cleanName,
			ContentType: contentType,
			SizeBytes:   int64(len(att.Data)),
			Data:        att.Data,
			UploadedBy:  uploader,
			CreatedAt:   createdAt,
		})
	}
	return prepared, nil
}

func dedupeIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// AddWithAttachments kiểm tra hợp lệ toàn bộ tệp trước khi ghi, sau đó cấp ID, thêm công việc
// và lưu tất cả tệp đính kèm trong cùng một transaction.
func (s *SQLiteStorage) AddWithAttachments(ctx context.Context, t model.Task, attachments []model.Attachment) (model.Task, error) {
	if len(attachments) > model.MaxAttachmentsPerTask {
		return model.Task{}, model.ErrTooManyAttachments
	}
	prepared, err := prepareAttachments(attachments, t.CreatedBy)
	if err != nil {
		return model.Task{}, err
	}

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

	for _, att := range prepared {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_attachments (id, task_id, filename, content_type, size_bytes, data, uploaded_by, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			att.ID, t.ID, att.Filename, att.ContentType, att.SizeBytes, att.Data, att.UploadedBy, att.CreatedAt,
		); err != nil {
			return model.Task{}, fmt.Errorf("không thể lưu tệp đính kèm %q cho công việc %q: %w", att.Filename, t.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return model.Task{}, fmt.Errorf("không thể commit công việc %q: %w", t.ID, err)
	}

	return t, nil
}

// UpdateWithAttachments kiểm tra hợp lệ toàn bộ tệp mới trước khi ghi, sau đó cập nhật công việc
// (Optimistic Locking, tăng version), xóa các tệp trong removeIDs (đúng thuộc task_id) và thêm tệp mới
// trong cùng một transaction. Nếu vượt 5 tệp/việc hoặc gặp ErrConflict thì rollback hoàn toàn.
func (s *SQLiteStorage) UpdateWithAttachments(ctx context.Context, t model.Task, add []model.Attachment, removeIDs []string) error {
	prepared, err := prepareAttachments(add, t.CreatedBy)
	if err != nil {
		return err
	}
	cleanRemoveIDs := dedupeIDs(removeIDs)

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

	for _, rid := range cleanRemoveIDs {
		delRes, err := tx.ExecContext(ctx, `DELETE FROM task_attachments WHERE id = ? AND task_id = ?`, rid, t.ID)
		if err != nil {
			return fmt.Errorf("không thể xóa tệp đính kèm %q: %w", rid, err)
		}
		delAffected, err := delRes.RowsAffected()
		if err != nil {
			return fmt.Errorf("không thể kiểm tra kết quả xóa tệp đính kèm %q: %w", rid, err)
		}
		if delAffected == 0 {
			return fmt.Errorf("%w: tệp đính kèm %q không thuộc công việc %q", model.ErrInvalidInput, rid, t.ID)
		}
	}

	if len(prepared) > 0 {
		var existingCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_attachments WHERE task_id = ?`, t.ID).Scan(&existingCount); err != nil {
			return fmt.Errorf("không thể đếm số tệp đính kèm của công việc %q: %w", t.ID, err)
		}
		if existingCount+len(prepared) > model.MaxAttachmentsPerTask {
			return model.ErrTooManyAttachments
		}

		for _, att := range prepared {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO task_attachments (id, task_id, filename, content_type, size_bytes, data, uploaded_by, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				att.ID, t.ID, att.Filename, att.ContentType, att.SizeBytes, att.Data, att.UploadedBy, att.CreatedAt,
			); err != nil {
				return fmt.Errorf("không thể lưu tệp đính kèm %q cho công việc %q: %w", att.Filename, t.ID, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("không thể commit cập nhật công việc %q: %w", t.ID, err)
	}
	return nil
}

// ListAttachments trả về danh sách siêu dữ liệu tệp đính kèm của một công việc.
// Tuyệt đối không đọc cột data (BLOB) để tránh tốn RAM khi hiển thị danh sách/chi tiết.
func (s *SQLiteStorage) ListAttachments(ctx context.Context, taskID string) ([]model.Attachment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, task_id, filename, content_type, size_bytes, uploaded_by, created_at
		FROM task_attachments
		WHERE task_id = ?
		ORDER BY created_at ASC, rowid ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("không thể truy vấn danh sách tệp đính kèm của %q: %w", taskID, err)
	}
	defer func() {
		_ = rows.Close()
	}()

	items := make([]model.Attachment, 0)
	for rows.Next() {
		var att model.Attachment
		if err := rows.Scan(
			&att.ID,
			&att.TaskID,
			&att.Filename,
			&att.ContentType,
			&att.SizeBytes,
			&att.UploadedBy,
			&att.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("không thể đọc dòng tệp đính kèm: %w", err)
		}
		items = append(items, att)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("lỗi khi duyệt tệp đính kèm của %q: %w", taskID, err)
	}
	return items, nil
}

// GetAttachment đọc đầy đủ siêu dữ liệu và nội dung nhị phân (data BLOB) của một tệp theo ID.
// Không tìm thấy sẽ trả về model.ErrNotFound.
func (s *SQLiteStorage) GetAttachment(ctx context.Context, id string) (model.Attachment, error) {
	var att model.Attachment
	err := s.db.QueryRowContext(ctx, `
		SELECT id, task_id, filename, content_type, size_bytes, data, uploaded_by, created_at
		FROM task_attachments
		WHERE id = ?`, id,
	).Scan(
		&att.ID,
		&att.TaskID,
		&att.Filename,
		&att.ContentType,
		&att.SizeBytes,
		&att.Data,
		&att.UploadedBy,
		&att.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Attachment{}, model.ErrNotFound
	}
	if err != nil {
		return model.Attachment{}, fmt.Errorf("không thể đọc tệp đính kèm %q: %w", id, err)
	}
	return att, nil
}

// CountAttachmentsByTask trả về số lượng tệp đính kèm theo từng task_id (không đọc cột data).
// Tự chia lô tối đa 200 ID mỗi truy vấn để không bao giờ chạm giới hạn tham số SQLite/Turso.
func (s *SQLiteStorage) CountAttachmentsByTask(ctx context.Context, taskIDs []string) (map[string]int, error) {
	cleanIDs := dedupeIDs(taskIDs)
	counts := make(map[string]int, len(cleanIDs))
	if len(cleanIDs) == 0 {
		return counts, nil
	}

	const batchSize = 200
	for start := 0; start < len(cleanIDs); start += batchSize {
		end := start + batchSize
		if end > len(cleanIDs) {
			end = len(cleanIDs)
		}
		batch := cleanIDs[start:end]

		placeholders := make([]string, len(batch))
		args := make([]any, len(batch))
		for i, id := range batch {
			placeholders[i] = "?"
			args[i] = id
		}

		query := `SELECT task_id, COUNT(*) FROM task_attachments WHERE task_id IN (` + strings.Join(placeholders, ",") + `) GROUP BY task_id`
		rows, err := s.db.QueryContext(ctx, query, args...)
		if err != nil {
			return nil, fmt.Errorf("không thể đếm tệp đính kèm theo công việc: %w", err)
		}

		for rows.Next() {
			var (
				taskID string
				count  int
			)
			if err := rows.Scan(&taskID, &count); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("không thể đọc số lượng tệp đính kèm: %w", err)
			}
			counts[taskID] = count
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("lỗi khi duyệt số lượng tệp đính kèm: %w", err)
		}
		_ = rows.Close()
	}

	return counts, nil
}
