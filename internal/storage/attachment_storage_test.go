package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"todo-app/internal/model"
)

func testPNGBytes() []byte {
	return append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, []byte("fake-png-body-bytes-0123456789")...)
}

func testPDFBytes(tag string) []byte {
	return []byte("%PDF-1.4\n% " + tag + "\n%%EOF\n")
}

func testDOCXBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   "<w:document/>",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry lỗi = %v", err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip lỗi = %v", err)
	}
	return buf.Bytes()
}

func TestSQLiteStorage_AddWithAttachmentsListGetCountAndCascade(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	pdfData := testPDFBytes("hop-dong")
	pngData := testPNGBytes()

	created, err := store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Requester:   "Nguyễn Văn An",
		Department:  "Phòng Kế Toán",
		Summary:     "Công việc có 2 tệp đính kèm",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	}, []model.Attachment{
		{Filename: "hợp đồng.pdf", Data: pdfData},
		{Filename: "minh họa.png", Data: pngData},
	})
	if err != nil {
		t.Fatalf("AddWithAttachments() lỗi = %v", err)
	}

	// ListAttachments trả siêu dữ liệu và tuyệt đối KHÔNG đọc cột data BLOB.
	listed, err := store.ListAttachments(ctx, created.ID)
	if err != nil {
		t.Fatalf("ListAttachments() lỗi = %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("số tệp đính kèm = %d; mong muốn 2", len(listed))
	}
	for _, att := range listed {
		if att.Data != nil {
			t.Errorf("ListAttachments() không được đọc cột data BLOB cho tệp %q", att.Filename)
		}
		if att.TaskID != created.ID || att.UploadedBy != "khoa" {
			t.Errorf("siêu dữ liệu tệp sai: %+v", att)
		}
	}

	// GetAttachment đọc đủ nội dung nhị phân chính xác từng byte.
	gotPDF, err := store.GetAttachment(ctx, listed[0].ID)
	if err != nil {
		t.Fatalf("GetAttachment() lỗi = %v", err)
	}
	if gotPDF.ContentType != "application/pdf" || !bytes.Equal(gotPDF.Data, pdfData) {
		t.Errorf("GetAttachment() dữ liệu không khớp: mime=%q len=%d", gotPDF.ContentType, len(gotPDF.Data))
	}

	// CountAttachmentsByTask đếm chính xác không đọc BLOB.
	other, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Việc không có file",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	counts, err := store.CountAttachmentsByTask(ctx, []string{created.ID, other.ID})
	if err != nil {
		t.Fatalf("CountAttachmentsByTask() lỗi = %v", err)
	}
	if counts[created.ID] != 2 || counts[other.ID] != 0 {
		t.Errorf("CountAttachmentsByTask() = %v; mong muốn {%s:2, %s:0}", counts, created.ID, other.ID)
	}

	// Xóa công việc -> ON DELETE CASCADE tự xóa hết tệp đính kèm.
	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatalf("Delete() lỗi = %v", err)
	}
	afterDelList, err := store.ListAttachments(ctx, created.ID)
	if err != nil || len(afterDelList) != 0 {
		t.Errorf("ListAttachments sau khi xóa task = (%d, %v); mong muốn 0", len(afterDelList), err)
	}
	if _, err := store.GetAttachment(ctx, listed[0].ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("GetAttachment sau khi xóa task lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}
}

func TestSQLiteStorage_AddWithAttachments_RollbackOnInvalidOrTooMany(t *testing.T) {
	ctx := context.Background()
	store, db, _ := openTestStorage(t)

	// 1. Có 1 tệp hợp lệ + 1 tệp giả mạo (HTML đổi đuôi .png) -> phải từ chối và KHÔNG tạo việc, KHÔNG tăng counter!
	_, err := store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Không được phép lưu",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	}, []model.Attachment{
		{Filename: "ok.pdf", Data: testPDFBytes("ok")},
		{Filename: "spoof.png", Data: []byte("<html>not a png</html>")},
	})
	if !errors.Is(err, model.ErrUnsupportedFileType) {
		t.Fatalf("AddWithAttachments(tệp giả mạo) lỗi = %v; mong muốn %v", err, model.ErrUnsupportedFileType)
	}

	// 2. Gửi 6 tệp hợp lệ (> 5 tệp/việc) -> trả ErrTooManyAttachments và KHÔNG tạo việc!
	sixFiles := make([]model.Attachment, 6)
	for i := range sixFiles {
		sixFiles[i] = model.Attachment{
			Filename: fmt.Sprintf("file_%d.pdf", i+1),
			Data:     testPDFBytes(fmt.Sprintf("f%d", i+1)),
		}
	}
	_, err = store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Quá 5 tệp",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	}, sixFiles)
	if !errors.Is(err, model.ErrTooManyAttachments) {
		t.Fatalf("AddWithAttachments(6 tệp) lỗi = %v; mong muốn %v", err, model.ErrTooManyAttachments)
	}

	// Xác nhận DB hoàn toàn sạch (0 task, 0 counter, 0 attachment).
	var taskCount, counterCount, attCount int
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks`).Scan(&taskCount)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM counters`).Scan(&counterCount)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_attachments`).Scan(&attCount)
	if taskCount != 0 || counterCount != 0 || attCount != 0 {
		t.Errorf("DB không sạch sau lỗi validate: tasks=%d counters=%d attachments=%d", taskCount, counterCount, attCount)
	}
}

func TestSQLiteStorage_UpdateWithAttachments_AtomicLimitConflictAndOwnership(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	// Tạo task A có sẵn 4 tệp đính kèm.
	initialFiles := make([]model.Attachment, 4)
	for i := range initialFiles {
		initialFiles[i] = model.Attachment{
			Filename: fmt.Sprintf("init_%d.pdf", i+1),
			Data:     testPDFBytes(fmt.Sprintf("init-%d", i+1)),
		}
	}
	taskA, err := store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Task A bản gốc",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	}, initialFiles)
	if err != nil {
		t.Fatalf("AddWithAttachments(A) lỗi = %v", err)
	}

	// Tạo task B có 1 tệp để kiểm tra chống xóa chéo attachment của task khác.
	taskB, err := store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Task B",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "lan",
	}, []model.Attachment{
		{Filename: "b_secret.pdf", Data: testPDFBytes("b-secret")},
	})
	if err != nil {
		t.Fatalf("AddWithAttachments(B) lỗi = %v", err)
	}
	listA, _ := store.ListAttachments(ctx, taskA.ID)
	listB, _ := store.ListAttachments(ctx, taskB.ID)

	// 1. Thử thêm 2 tệp vào task A đang có 4 tệp (= 6 > 5) -> ErrTooManyAttachments + rollback toàn bộ!
	overUpd := taskA
	overUpd.Summary = "Không được lưu khi vượt 5 tệp"
	overUpd.UpdatedDate = "2026-12-31"
	err = store.UpdateWithAttachments(ctx, overUpd, []model.Attachment{
		{Filename: "extra1.png", Data: testPNGBytes()},
		{Filename: "extra2.docx", Data: testDOCXBytes(t)},
	}, nil)
	if !errors.Is(err, model.ErrTooManyAttachments) {
		t.Fatalf("UpdateWithAttachments(4+2=6) lỗi = %v; mong muốn %v", err, model.ErrTooManyAttachments)
	}
	gotA, _ := store.Get(ctx, taskA.ID)
	if gotA.Summary != "Task A bản gốc" || gotA.Version != 1 {
		t.Errorf("task A bị thay đổi dù transaction vượt 5 tệp phải rollback: %+v", gotA)
	}

	// 2. Thử xóa chéo tệp của task B khi đang sửa task A -> ErrInvalidInput + rollback!
	crossUpd := taskA
	crossUpd.Summary = "Sửa kèm xóa chéo"
	err = store.UpdateWithAttachments(ctx, crossUpd, nil, []string{listB[0].ID})
	if !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("UpdateWithAttachments(xóa chéo tệp task B) lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}
	if _, err := store.GetAttachment(ctx, listB[0].ID); err != nil {
		t.Errorf("tệp của task B không được phép bị xóa: %v", err)
	}
	gotA, _ = store.Get(ctx, taskA.ID)
	if gotA.Version != 1 || gotA.Summary != "Task A bản gốc" {
		t.Errorf("task A phải giữ nguyên version 1 sau khi rollback xóa chéo: %+v", gotA)
	}

	// 3. Thử sửa kèm 1 tệp giả mạo + xóa 1 tệp cũ -> rollback sạch, tệp cũ KHÔNG bị mất!
	badFileUpd := taskA
	badFileUpd.Summary = "Sửa kèm tệp giả mạo"
	err = store.UpdateWithAttachments(ctx, badFileUpd, []model.Attachment{
		{Filename: "bad.pdf", Data: []byte("not-a-pdf")},
	}, []string{listA[0].ID})
	if !errors.Is(err, model.ErrUnsupportedFileType) {
		t.Fatalf("UpdateWithAttachments(tệp giả mạo) lỗi = %v; mong muốn %v", err, model.ErrUnsupportedFileType)
	}
	if _, err := store.GetAttachment(ctx, listA[0].ID); err != nil {
		t.Errorf("tệp cũ của task A bị mất dù transaction phải rollback: %v", err)
	}

	// 4. Hợp lệ: xóa 1 tệp cũ và thêm 2 tệp mới cùng lúc (4 - 1 + 2 = 5 tệp) -> thành công, version tăng 1 -> 2!
	okUpd := taskA
	okUpd.Summary = "Task A đã cập nhật đính kèm"
	okUpd.UpdatedDate = "2026-12-31"
	err = store.UpdateWithAttachments(ctx, okUpd, []model.Attachment{
		{Filename: "new_img.png", Data: testPNGBytes(), UploadedBy: "admin"},
		{Filename: "new_doc.docx", Data: testDOCXBytes(t), UploadedBy: "admin"},
	}, []string{listA[0].ID})
	if err != nil {
		t.Fatalf("UpdateWithAttachments(4-1+2=5) lỗi = %v", err)
	}
	gotA, _ = store.Get(ctx, taskA.ID)
	if gotA.Version != 2 || gotA.UpdatedDate != "2026-12-31" || gotA.Summary != "Task A đã cập nhật đính kèm" {
		t.Errorf("task A sau UpdateWithAttachments sai: %+v", gotA)
	}
	afterListA, _ := store.ListAttachments(ctx, taskA.ID)
	if len(afterListA) != 5 {
		t.Fatalf("số tệp sau 4-1+2 = %d; mong muốn 5", len(afterListA))
	}
	if _, err := store.GetAttachment(ctx, listA[0].ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("tệp đã đánh dấu xóa vẫn còn trong DB: %v", err)
	}

	// 5. Gửi lại version = 1 cũ kèm xóa & thêm tệp -> ErrConflict + không làm thay đổi tệp nào!
	staleUpd := taskA // Version == 1
	staleUpd.Summary = "Ghi đè cũ"
	err = store.UpdateWithAttachments(ctx, staleUpd, []model.Attachment{
		{Filename: "stale.pdf", Data: testPDFBytes("stale")},
	}, []string{listA[1].ID})
	if !errors.Is(err, model.ErrConflict) {
		t.Fatalf("UpdateWithAttachments(version cũ) lỗi = %v; mong muốn %v", err, model.ErrConflict)
	}
	afterConflictListA, _ := store.ListAttachments(ctx, taskA.ID)
	if len(afterConflictListA) != 5 {
		t.Errorf("số tệp bị thay đổi sau ErrConflict: %d; mong muốn giữ nguyên 5", len(afterConflictListA))
	}
}

func TestSQLiteStorage_ListWithAttachmentCountsAndBatchOps(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	// 1. Tạo 2 công việc: task1 có 2 tệp (batch INSERT), task2 không có tệp.
	t1, err := store.AddWithAttachments(ctx, model.Task{
		Date:        "2026-12-30",
		Requester:   "Nguyễn Văn An",
		Department:  "Phòng Kế Toán",
		Module:      "Kế toán",
		Summary:     "Việc có 2 tệp",
		Status:      model.StatusInProgress,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "admin",
	}, []model.Attachment{
		{Filename: "a.pdf", Data: testPDFBytes("a"), UploadedBy: "admin"},
		{Filename: "b.png", Data: testPNGBytes(), UploadedBy: "admin"},
	})
	if err != nil {
		t.Fatalf("AddWithAttachments(t1) lỗi = %v", err)
	}
	t2, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Requester:   "Trần Thị Bình",
		Department:  "Phòng Nhân Sự",
		Module:      "Nhân sự",
		Summary:     "Việc không có tệp",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "admin",
	})
	if err != nil {
		t.Fatalf("Add(t2) lỗi = %v", err)
	}

	// 2. ListWithAttachmentCounts trả đủ danh sách + đếm chính xác trong 1 truy vấn
	tasks, counts, err := store.ListWithAttachmentCounts(ctx, model.Filter{})
	if err != nil {
		t.Fatalf("ListWithAttachmentCounts() lỗi = %v", err)
	}
	if len(tasks) != 2 || tasks[0].ID != t2.ID || tasks[1].ID != t1.ID {
		t.Fatalf("thứ tự ListWithAttachmentCounts sai: %+v", tasks)
	}
	if counts[t1.ID] != 2 || counts[t2.ID] != 0 {
		t.Errorf("counts = %v; mong muốn t1=2, t2=0", counts)
	}

	// 3. Lọc theo tiếng Việt không phân biệt hoa thường + trạng thái
	filtered, fCounts, err := store.ListWithAttachmentCounts(ctx, model.Filter{
		Module: "kế toán",
		Status: model.StatusInProgress,
	})
	if err != nil {
		t.Fatalf("ListWithAttachmentCounts(filter) lỗi = %v", err)
	}
	if len(filtered) != 1 || filtered[0].ID != t1.ID || fCounts[t1.ID] != 2 {
		t.Errorf("kết quả lọc sai: tasks=%+v counts=%v", filtered, fCounts)
	}

	// 4. Batch DELETE xóa nhiều tệp cùng lúc trong 1 câu lệnh (và vẫn chặn xóa chéo nếu kèm ID giả)
	atts, _ := store.ListAttachments(ctx, t1.ID)
	if len(atts) != 2 {
		t.Fatalf("số tệp của t1 = %d; mong muốn 2", len(atts))
	}
	if err := store.UpdateWithAttachments(ctx, t1, nil, []string{atts[0].ID, "khong-ton-tai"}); !errors.Is(err, model.ErrInvalidInput) {
		t.Fatalf("xóa lô chứa ID không thuộc task phải báo ErrInvalidInput, nhận %v", err)
	}
	// Rollback bảo toàn cả 2 tệp cũ
	if afterFail, _ := store.ListAttachments(ctx, t1.ID); len(afterFail) != 2 {
		t.Fatalf("tệp bị mất sau khi rollback xóa lô: %d", len(afterFail))
	}
	if err := store.UpdateWithAttachments(ctx, t1, nil, []string{atts[0].ID, atts[1].ID}); err != nil {
		t.Fatalf("xóa lô 2 tệp hợp lệ lỗi = %v", err)
	}
	if afterDel, _ := store.ListAttachments(ctx, t1.ID); len(afterDel) != 0 {
		t.Errorf("số tệp còn lại sau xóa lô = %d; mong muốn 0", len(afterDel))
	}
}
