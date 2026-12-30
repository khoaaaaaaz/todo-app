package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"todo-app/internal/config"
	"todo-app/internal/model"
)

// TestTursoIntegration kiểm tra migration và đủ 5 hàm Storage trên database Turso thật.
// Test tự bỏ qua khi chưa đặt APP_TEST_DB_URL và APP_TEST_DB_AUTH_TOKEN.
func TestTursoIntegration(t *testing.T) {
	dbURL := strings.TrimSpace(os.Getenv("APP_TEST_DB_URL"))
	authToken := strings.TrimSpace(os.Getenv("APP_TEST_DB_AUTH_TOKEN"))
	if dbURL == "" || authToken == "" {
		t.Skip("bỏ qua test Turso: chưa đặt APP_TEST_DB_URL và APP_TEST_DB_AUTH_TOKEN")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	db, err := OpenDB(ctx, config.Config{
		DBURL:       dbURL,
		DBAuthToken: authToken,
	})
	if err != nil {
		t.Fatalf("OpenDB(Turso) lỗi = %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	// Kiểm tra SELECT 1 hoạt động thực sự qua mạng với libSQL.
	var one int
	if err := db.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil || one != 1 {
		t.Fatalf("SELECT 1 trên Turso thất bại: one=%d, err=%v", one, err)
	}

	// Kiểm tra Migrate có tính lũy đẳng trên Turso.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("Migrate() lần 2 trên Turso lỗi = %v", err)
	}

	const testDate = "2099-01-01"
	cleanupDate := func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cleanCancel()
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM tasks WHERE date = ? OR id LIKE '2099.01.01.%'`, testDate)
		_, _ = db.ExecContext(cleanCtx, `DELETE FROM counters WHERE date = ?`, testDate)
	}
	// Dọn trước và sau để có thể chạy lại test nhiều lần mà không đụng dữ liệu cũ.
	cleanupDate()
	t.Cleanup(cleanupDate)

	store := NewSQLiteStorage(db)

	// 1. Add
	t1, err := store.Add(ctx, model.Task{
		Date:        testDate,
		Requester:   "Nguyễn Thị Hằng",
		Department:  "Phòng Kế Toán",
		Module:      "Quản Lý Turso",
		Summary:     "Kiểm tra thêm việc trên cloud",
		Detail:      "Dữ liệu thử nghiệm tích hợp",
		Status:      model.StatusNew,
		PIC:         "Khoa",
		UpdatedDate: testDate,
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 1 trên Turso lỗi = %v", err)
	}
	if t1.ID != "2099.01.01.001" || t1.Version != 1 {
		t.Fatalf("Add() việc 1 trả kết quả sai: %+v", t1)
	}

	t2, err := store.Add(ctx, model.Task{
		Date:        testDate,
		Module:      "Báo Cáo",
		Summary:     "Việc thứ hai",
		Status:      model.StatusInProgress,
		UpdatedDate: testDate,
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 2 trên Turso lỗi = %v", err)
	}
	if t2.ID != "2099.01.01.002" {
		t.Fatalf("Add() việc 2 ID = %q; mong muốn 2099.01.01.002", t2.ID)
	}

	// 2. Get
	got1, err := store.Get(ctx, t1.ID)
	if err != nil {
		t.Fatalf("Get(%q) trên Turso lỗi = %v", t1.ID, err)
	}
	if got1 != t1 {
		t.Errorf("Get() = %+v; mong muốn %+v", got1, t1)
	}

	// 3. List (kiểm tra ORDER BY id DESC và lọc tiếng Việt có dấu)
	listed, err := store.List(ctx, model.Filter{Date: testDate})
	if err != nil {
		t.Fatalf("List(Date) trên Turso lỗi = %v", err)
	}
	if len(listed) != 2 || listed[0].ID != t2.ID || listed[1].ID != t1.ID {
		t.Fatalf("List(Date) sai thứ tự hoặc số lượng: %+v", listed)
	}

	vnListed, err := store.List(ctx, model.Filter{Date: testDate, Requester: "hằng", Department: "kế toán", Module: "quản lý"})
	if err != nil {
		t.Fatalf("List(tiếng Việt) trên Turso lỗi = %v", err)
	}
	if len(vnListed) != 1 || vnListed[0].ID != t1.ID {
		t.Errorf("List(tiếng Việt) trên Turso = %+v; mong muốn chỉ có %q", vnListed, t1.ID)
	}

	// 4. Update + Optimistic Locking (ErrConflict & ErrNotFound)
	upd := t1
	upd.Requester = "Trần Minh Quân"
	upd.Department = "Phòng Vận Hành"
	upd.Summary = "Đã cập nhật trên Turso"
	upd.Status = model.StatusDone
	if err := store.Update(ctx, upd); err != nil {
		t.Fatalf("Update() trên Turso lỗi = %v", err)
	}
	afterUpd, err := store.Get(ctx, t1.ID)
	if err != nil {
		t.Fatalf("Get() sau Update lỗi = %v", err)
	}
	if afterUpd.Version != 2 || afterUpd.Summary != "Đã cập nhật trên Turso" || afterUpd.Requester != "Trần Minh Quân" || afterUpd.Department != "Phòng Vận Hành" {
		t.Errorf("sau Update trên Turso không khớp: %+v", afterUpd)
	}

	if err := store.Update(ctx, t1); !errors.Is(err, model.ErrConflict) {
		t.Errorf("Update() sai version trên Turso lỗi = %v; mong muốn %v", err, model.ErrConflict)
	}

	missing := t1
	missing.ID = "2099.01.01.999"
	if err := store.Update(ctx, missing); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update() ID không tồn tại trên Turso lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}

	// 5. Delete (và kiểm tra không tái sử dụng ID)
	if err := store.Delete(ctx, t2.ID); err != nil {
		t.Fatalf("Delete(%q) trên Turso lỗi = %v", t2.ID, err)
	}
	if err := store.Delete(ctx, t2.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete() lần 2 trên Turso lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}
	t3, err := store.Add(ctx, model.Task{
		Date:        testDate,
		Summary:     "Việc thứ ba sau khi xóa việc 2",
		Status:      model.StatusNew,
		UpdatedDate: testDate,
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 3 trên Turso lỗi = %v", err)
	}
	if t3.ID != "2099.01.01.003" {
		t.Errorf("ID việc 3 trên Turso = %q; mong muốn 2099.01.01.003", t3.ID)
	}

	// 6. Attachments trên Turso thật: kiểm tra tệp đúng giới hạn 5 MiB (5 * 1024 * 1024 byte) + ON DELETE CASCADE.
	exact5MiBPDF := make([]byte, model.MaxAttachmentSize)
	copy(exact5MiBPDF, "%PDF-1.4\n% Turso 5 MiB integration test\n")
	for i := 64; i < len(exact5MiBPDF)-8; i++ {
		exact5MiBPDF[i] = byte('A' + (i % 26))
	}
	copy(exact5MiBPDF[len(exact5MiBPDF)-7:], "\n%%EOF\n")

	t4, err := store.AddWithAttachments(ctx, model.Task{
		Date:        testDate,
		Requester:   "Kiểm thử Turso",
		Department:  "Phòng Kỹ Thuật",
		Summary:     "Kiểm tra tệp đính kèm đúng 5 MiB trên Turso",
		Status:      model.StatusNew,
		UpdatedDate: testDate,
		CreatedBy:   "khoa",
	}, []model.Attachment{
		{Filename: "turso_5mb.pdf", Data: exact5MiBPDF, UploadedBy: "khoa"},
	})
	if err != nil {
		t.Fatalf("AddWithAttachments(5 MiB) trên Turso lỗi = %v", err)
	}

	atts, err := store.ListAttachments(ctx, t4.ID)
	if err != nil {
		t.Fatalf("ListAttachments() trên Turso lỗi = %v", err)
	}
	if len(atts) != 1 || atts[0].SizeBytes != model.MaxAttachmentSize || atts[0].Data != nil {
		t.Fatalf("ListAttachments() trên Turso sai: %+v", atts)
	}

	downloaded, err := store.GetAttachment(ctx, atts[0].ID)
	if err != nil {
		t.Fatalf("GetAttachment(5 MiB) trên Turso lỗi = %v", err)
	}
	if !bytes.Equal(downloaded.Data, exact5MiBPDF) {
		t.Errorf("nội dung tệp 5 MiB tải về từ Turso không khớp (got=%d bytes, want=%d bytes)", len(downloaded.Data), len(exact5MiBPDF))
	}

	counts, err := store.CountAttachmentsByTask(ctx, []string{t4.ID, t3.ID})
	if err != nil || counts[t4.ID] != 1 || counts[t3.ID] != 0 {
		t.Errorf("CountAttachmentsByTask() trên Turso = (%v, %v)", counts, err)
	}

	if err := store.Delete(ctx, t4.ID); err != nil {
		t.Fatalf("Delete(%q) trên Turso lỗi = %v", t4.ID, err)
	}
	if _, err := store.GetAttachment(ctx, atts[0].ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("xóa task trên Turso phải cascade xóa attachment, nhận err = %v", err)
	}
}
