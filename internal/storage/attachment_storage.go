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

// maxAttachmentInsertBatchBytes giới hạn tổng dung lượng thô mỗi câu lệnh INSERT nhiều dòng
// để tránh vượt giới hạn kích thước HTTP payload của Turso khi tải nhiều tệp cỡ lớn (5 × 5 MiB).
const maxAttachmentInsertBatchBytes int64 = 4 << 20

// insertAttachmentsTx chèn tệp đính kèm theo lô (gom nhiều tệp nhỏ vào 1 INSERT để giảm vòng mạng Turso,
// đồng thời tách lô riêng cho các tệp lớn để không vượt giới hạn kích thước request HTTP).
func insertAttachmentsTx(ctx context.Context, tx *sql.Tx, taskID string, prepared []model.Attachment) error {
	if len(prepared) == 0 {
		return nil
	}

	flush := func(batch []model.Attachment) error {
		placeholders := make([]string, len(batch))
		args := make([]any, 0, len(batch)*8)
		for i, att := range batch {
			placeholders[i] = "(?, ?, ?, ?, ?, ?, ?, ?)"
			args = append(args, att.ID, taskID, att.Filename, att.ContentType, att.SizeBytes, att.Data, att.UploadedBy, att.CreatedAt)
		}
		query := `INSERT INTO task_attachments (id, task_id, filename, content_type, size_bytes, data, uploaded_by, created_at) VALUES ` + strings.Join(placeholders, ", ")
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			return fmt.Errorf("không thể lưu tệp đính kèm cho công việc %q: %w", taskID, err)
		}
		return nil
	}

	var (
		batch      []model.Attachment
		batchBytes int64
	)
	for _, att := range prepared {
		if len(batch) > 0 && batchBytes+att.SizeBytes > maxAttachmentInsertBatchBytes {
			if err := flush(batch); err != nil {
				return err
			}
			batch = batch[:0]
			batchBytes = 0
		}
		batch = append(batch, att)
		batchBytes += att.SizeBytes
	}
	if len(batch) > 0 {
		return flush(batch)
	}
	return nil
}

// deleteAttachmentsTx xóa danh sách tệp đính kèm (đã lọc trùng) đúng thuộc taskID trong một câu lệnh duy nhất.
func deleteAttachmentsTx(ctx context.Context, tx *sql.Tx, taskID string, cleanRemoveIDs []string) error {
	if len(cleanRemoveIDs) == 0 {
		return nil
	}
	placeholders := make([]string, len(cleanRemoveIDs))
	args := make([]any, 0, len(cleanRemoveIDs)+1)
	args = append(args, taskID)
	for i, rid := range cleanRemoveIDs {
		placeholders[i] = "?"
		args = append(args, rid)
	}
	query := `DELETE FROM task_attachments WHERE task_id = ? AND id IN (` + strings.Join(placeholders, ",") + `)`
	delRes, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("không thể xóa tệp đính kèm của công việc %q: %w", taskID, err)
	}
	delAffected, err := delRes.RowsAffected()
	if err != nil {
		return fmt.Errorf("không thể kiểm tra kết quả xóa tệp đính kèm của công việc %q: %w", taskID, err)
	}
	if delAffected != int64(len(cleanRemoveIDs)) {
		return fmt.Errorf("%w: có tệp đính kèm không thuộc công việc %q", model.ErrInvalidInput, taskID)
	}
	return nil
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

	if err := insertAttachmentsTx(ctx, tx, t.ID, prepared); err != nil {
		return model.Task{}, err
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

	if err := deleteAttachmentsTx(ctx, tx, t.ID, cleanRemoveIDs); err != nil {
		return err
	}

	if len(prepared) > 0 {
		var existingCount int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_attachments WHERE task_id = ?`, t.ID).Scan(&existingCount); err != nil {
			return fmt.Errorf("không thể đếm số tệp đính kèm của công việc %q: %w", t.ID, err)
		}
		if existingCount+len(prepared) > model.MaxAttachmentsPerTask {
			return model.ErrTooManyAttachments
		}

		if err := insertAttachmentsTx(ctx, tx, t.ID, prepared); err != nil {
			return err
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
