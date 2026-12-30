package storage

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"todo-app/internal/config"
	"todo-app/internal/model"
)

func openTestStorage(t *testing.T) (*SQLiteStorage, *sql.DB, string) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := OpenDB(context.Background(), config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return NewSQLiteStorage(db), db, dbPath
}

func TestSQLiteStorage_AddGetAndPersistAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "persist.db")

	db1, err := OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lần 1 lỗi = %v", err)
	}
	store1 := NewSQLiteStorage(db1)

	added, err := store1.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Requester:   "Nguyễn Văn An",
		Department:  "Phòng Kế Toán",
		Module:      "Quản Lý Người Dùng",
		Summary:     "Tạo trang đăng nhập",
		Detail:      "Hỗ trợ cookie HttpOnly",
		Status:      model.StatusNew,
		PIC:         "Khoa",
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	if added.ID != "2026.12.30.001" {
		t.Errorf("ID = %q; mong muốn 2026.12.30.001", added.ID)
	}
	if added.Version != 1 {
		t.Errorf("Version = %d; mong muốn 1", added.Version)
	}

	if err := db1.Close(); err != nil {
		t.Fatalf("đóng DB lần 1 lỗi = %v", err)
	}

	// Mở lại file DB từ ổ đĩa để chắc chắn dữ liệu đã được lưu bền vững.
	db2, err := OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lần 2 lỗi = %v", err)
	}
	defer func() {
		_ = db2.Close()
	}()
	store2 := NewSQLiteStorage(db2)

	got, err := store2.Get(ctx, added.ID)
	if err != nil {
		t.Fatalf("Get() sau khi mở lại DB lỗi = %v", err)
	}
	if got != added {
		t.Errorf("Get() = %+v; mong muốn %+v", got, added)
	}
}

func TestSQLiteStorage_DeleteDoesNotReuseID(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	t1, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Việc 1",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 1 lỗi = %v", err)
	}
	t2, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Việc 2",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 2 lỗi = %v", err)
	}
	if t1.ID != "2026.12.30.001" || t2.ID != "2026.12.30.002" {
		t.Fatalf("ID không đúng thứ tự: %q, %q", t1.ID, t2.ID)
	}

	// Xóa việc cuối cùng (.002)
	if err := store.Delete(ctx, t2.ID); err != nil {
		t.Fatalf("Delete(%q) lỗi = %v", t2.ID, err)
	}

	// Xóa lại lần nữa phải báo ErrNotFound
	if err := store.Delete(ctx, t2.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete() lần 2 lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}

	// Get việc đã xóa phải báo ErrNotFound
	if _, err := store.Get(ctx, t2.ID); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get() việc đã xóa lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}

	// Thêm việc mới cùng ngày phải nhận .003 (không dùng lại .002)
	t3, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Summary:     "Việc 3",
		Status:      model.StatusNew,
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() việc 3 lỗi = %v", err)
	}
	if t3.ID != "2026.12.30.003" {
		t.Errorf("ID sau khi xóa việc cuối = %q; mong muốn 2026.12.30.003", t3.ID)
	}
}

func TestSQLiteStorage_AddExceedsLimit999KeepsCounter(t *testing.T) {
	ctx := context.Background()
	store, db, _ := openTestStorage(t)

	const date = "2026-12-30"
	if _, err := db.ExecContext(ctx, `INSERT INTO counters (date, seq) VALUES (?, 999)`, date); err != nil {
		t.Fatalf("seed counter 999 lỗi = %v", err)
	}

	_, err := store.Add(ctx, model.Task{
		Date:        date,
		Summary:     "Việc thứ 1000",
		Status:      model.StatusNew,
		UpdatedDate: date,
		CreatedBy:   "khoa",
	})
	if !errors.Is(err, model.ErrLimit) {
		t.Fatalf("Add() vượt 999 lỗi = %v; mong muốn %v", err, model.ErrLimit)
	}

	// Bộ đếm counters phải giữ nguyên 999, không tăng thành 1000.
	var seq int
	if err := db.QueryRowContext(ctx, `SELECT seq FROM counters WHERE date = ?`, date).Scan(&seq); err != nil {
		t.Fatalf("đọc counters lỗi = %v", err)
	}
	if seq != 999 {
		t.Errorf("counters.seq = %d; mong muốn giữ nguyên 999", seq)
	}
}

func TestSQLiteStorage_UpdateOptimisticLockingAndNotFound(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	added, err := store.Add(ctx, model.Task{
		Date:        "2026-12-30",
		Requester:   "Anh Minh",
		Department:  "Kinh Doanh",
		Module:      "Auth",
		Summary:     "Bản gốc",
		Status:      model.StatusNew,
		PIC:         "Khoa",
		UpdatedDate: "2026-12-30",
		CreatedBy:   "khoa",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}

	// Sửa thành công với version = 1 (cho phép sửa Date, Requester, Department nhưng giữ nguyên ID và CreatedBy)
	updated := added
	updated.Date = "2026-12-31"
	updated.Requester = "Chị Hoa"
	updated.Department = "Phòng Nhân Sự"
	updated.Summary = "Bản đã sửa"
	updated.Status = model.StatusInProgress
	updated.UpdatedDate = "2026-12-31"
	updated.CreatedBy = "hacker" // storage không được phép ghi đè created_by

	if err := store.Update(ctx, updated); err != nil {
		t.Fatalf("Update() hợp lệ lỗi = %v", err)
	}

	got, err := store.Get(ctx, added.ID)
	if err != nil {
		t.Fatalf("Get() sau Update lỗi = %v", err)
	}
	if got.Version != 2 {
		t.Errorf("Version sau Update = %d; mong muốn 2", got.Version)
	}
	if got.ID != added.ID || got.Date != "2026-12-31" || got.Summary != "Bản đã sửa" || got.Requester != "Chị Hoa" || got.Department != "Phòng Nhân Sự" {
		t.Errorf("dữ liệu sau Update không khớp: %+v", got)
	}
	if got.CreatedBy != "khoa" {
		t.Errorf("CreatedBy bị thay đổi thành %q; mong muốn giữ nguyên \"khoa\"", got.CreatedBy)
	}

	// Người khác vẫn giữ version = 1 gửi lưu -> phải nhận ErrConflict
	stale := added
	stale.Summary = "Ghi đè cũ"
	if err := store.Update(ctx, stale); !errors.Is(err, model.ErrConflict) {
		t.Errorf("Update() sai version lỗi = %v; mong muốn %v", err, model.ErrConflict)
	}

	// Sửa ID không tồn tại -> phải nhận ErrNotFound (không nhầm sang ErrConflict)
	missing := added
	missing.ID = "2026.12.30.999"
	if err := store.Update(ctx, missing); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update() ID không tồn tại lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}
}

func TestSQLiteStorage_ListOrderAndVietnameseFilter(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	seed := []model.Task{
		{Date: "2026-12-28", Requester: "Nguyễn Văn An", Department: "Phòng Hành Chính", Module: "Quản Lý Tài Khoản", Summary: "Việc A", Status: model.StatusNew, UpdatedDate: "2026-12-28", CreatedBy: "khoa"},
		{Date: "2026-12-30", Requester: "Trần Thị Bích", Department: "Phòng Kế Toán", Module: "kế toán tổng hợp", Summary: "Việc B", Status: model.StatusDone, UpdatedDate: "2026-12-30", CreatedBy: "khoa"},
		{Date: "2026-12-30", Requester: "Lê Quốc Cường", Department: "Phòng Công Nghệ Thông Tin", Module: "Hệ thống Quản lý Auth", Summary: "Việc C", Status: model.StatusInProgress, UpdatedDate: "2026-12-30", CreatedBy: "lan"},
	}

	var ids []string
	for _, item := range seed {
		created, err := store.Add(ctx, item)
		if err != nil {
			t.Fatalf("Add() seed lỗi = %v", err)
		}
		ids = append(ids, created.ID)
	}
	// ids[0] = 2026.12.28.001, ids[1] = 2026.12.30.001, ids[2] = 2026.12.30.002

	// 1. Không lọc -> trả đủ 3 việc, sắp xếp giảm dần theo ID
	all, err := store.List(ctx, model.Filter{})
	if err != nil {
		t.Fatalf("List() rỗng lỗi = %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("List() trả %d việc; mong muốn 3", len(all))
	}
	if all[0].ID != ids[2] || all[1].ID != ids[1] || all[2].ID != ids[0] {
		t.Errorf("thứ tự ID không giảm dần: %q, %q, %q", all[0].ID, all[1].ID, all[2].ID)
	}

	// 2. Lọc riêng từng tiêu chí (LOC-01) và chuỗi con tiếng Việt có dấu (LOC-03)
	byDate, err := store.List(ctx, model.Filter{Date: "2026-12-28"})
	if err != nil || len(byDate) != 1 || byDate[0].ID != ids[0] {
		t.Errorf("lọc riêng Date không đúng: (%+v, %v)", byDate, err)
	}
	byStatus, err := store.List(ctx, model.Filter{Status: model.StatusDone})
	if err != nil || len(byStatus) != 1 || byStatus[0].ID != ids[1] {
		t.Errorf("lọc riêng Status không đúng: (%+v, %v)", byStatus, err)
	}
	byKe, err := store.List(ctx, model.Filter{Module: "KẾ"})
	if err != nil || len(byKe) != 1 || byKe[0].ID != ids[1] {
		t.Errorf("lọc Module='KẾ' với 'kế toán tổng hợp' không đúng: (%+v, %v)", byKe, err)
	}

	vnFiltered, err := store.List(ctx, model.Filter{Module: "quản lý"})
	if err != nil {
		t.Fatalf("List(Module='quản lý') lỗi = %v", err)
	}
	if len(vnFiltered) != 2 || vnFiltered[0].ID != ids[2] || vnFiltered[1].ID != ids[0] {
		t.Errorf("lọc tiếng Việt không đúng: %+v", vnFiltered)
	}

	byRequester, err := store.List(ctx, model.Filter{Requester: "thị bích"})
	if err != nil || len(byRequester) != 1 || byRequester[0].ID != ids[1] {
		t.Errorf("lọc Requester tiếng Việt không đúng: (%+v, %v)", byRequester, err)
	}
	byDepartment, err := store.List(ctx, model.Filter{Department: "CÔNG NGHỆ"})
	if err != nil || len(byDepartment) != 1 || byDepartment[0].ID != ids[2] {
		t.Errorf("lọc Department tiếng Việt không đúng: (%+v, %v)", byDepartment, err)
	}

	// 3. Kết hợp AND: Date + Requester + Department + Status + Module
	combined, err := store.List(ctx, model.Filter{
		Date:       "2026-12-30",
		Requester:  "cường",
		Department: "thông tin",
		Status:     model.StatusInProgress,
		Module:     "QUẢN LÝ",
	})
	if err != nil {
		t.Fatalf("List(combined) lỗi = %v", err)
	}
	if len(combined) != 1 || combined[0].ID != ids[2] {
		t.Errorf("lọc kết hợp AND không đúng: %+v", combined)
	}

	// 4. SQL Injection trong bộ lọc Module không gây lỗi và không lộ thêm dữ liệu (WEB-03)
	sqli, err := store.List(ctx, model.Filter{Module: "' OR 1=1 --"})
	if err != nil {
		t.Fatalf("List(SQLi payload) không được trả lỗi: %v", err)
	}
	if len(sqli) != 0 {
		t.Errorf("List(SQLi payload) = %d việc; mong muốn 0", len(sqli))
	}

	// 5. Bộ lọc sai định dạng -> trả ErrInvalidInput
	if _, err := store.List(ctx, model.Filter{Date: "30/12/2026"}); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("List() ngày sai định dạng lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}
}

func TestSQLiteStorage_ConcurrentAddSameDay(t *testing.T) {
	ctx := context.Background()
	store, _, _ := openTestStorage(t)

	const total = 20
	errCh := make(chan error, total)
	idCh := make(chan string, total)

	for range total {
		go func() {
			created, err := store.Add(ctx, model.Task{
				Date:        "2026-12-30",
				Summary:     "Thêm đồng thời",
				Status:      model.StatusNew,
				UpdatedDate: "2026-12-30",
				CreatedBy:   "khoa",
			})
			if err != nil {
				errCh <- err
				return
			}
			idCh <- created.ID
		}()
	}

	seen := make(map[string]bool, total)
	for range total {
		select {
		case err := <-errCh:
			t.Fatalf("Add() đồng thời gặp lỗi: %v", err)
		case id := <-idCh:
			if seen[id] {
				t.Fatalf("phát hiện ID bị trùng khi thêm đồng thời: %q", id)
			}
			seen[id] = true
		}
	}

	listed, err := store.List(ctx, model.Filter{Date: "2026-12-30"})
	if err != nil {
		t.Fatalf("List() sau thêm đồng thời lỗi = %v", err)
	}
	if len(listed) != total {
		t.Errorf("số bản ghi lưu được = %d; mong muốn đủ %d", len(listed), total)
	}
}
