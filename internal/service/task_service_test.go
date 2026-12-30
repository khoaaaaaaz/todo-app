package service

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"todo-app/internal/config"
	"todo-app/internal/model"
	"todo-app/internal/storage"
)

// mockStorage là Storage giả lập trong bộ nhớ (an toàn đồng thời với sync.Mutex)
// giúp test tầng Service nhanh mà không cần mở file SQLite.
type mockStorage struct {
	mu          sync.Mutex
	tasks       map[string]model.Task
	counters    map[string]int
	attachments map[string]model.Attachment
	attSeq      int
}

var (
	_ storage.Storage           = (*mockStorage)(nil)
	_ storage.AttachmentStorage = (*mockStorage)(nil)
)

func newMockStorage() *mockStorage {
	return &mockStorage{
		tasks:       make(map[string]model.Task),
		counters:    make(map[string]int),
		attachments: make(map[string]model.Attachment),
	}
}

func (m *mockStorage) Add(ctx context.Context, t model.Task) (model.Task, error) {
	return m.AddWithAttachments(ctx, t, nil)
}

func (m *mockStorage) AddWithAttachments(_ context.Context, t model.Task, attachments []model.Attachment) (model.Task, error) {
	if len(attachments) > model.MaxAttachmentsPerTask {
		return model.Task{}, model.ErrTooManyAttachments
	}
	for _, att := range attachments {
		if _, _, err := model.ValidateAttachment(att.Filename, att.Data); err != nil {
			return model.Task{}, err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	seq := m.counters[t.Date]
	if seq >= 999 {
		return model.Task{}, model.ErrLimit
	}
	nextSeq := seq + 1
	id, err := model.NewID(t.Date, nextSeq)
	if err != nil {
		return model.Task{}, err
	}

	m.counters[t.Date] = nextSeq
	t.ID = id
	t.Version = 1
	m.tasks[id] = t
	for _, att := range attachments {
		m.attSeq++
		if att.ID == "" {
			att.ID = fmt.Sprintf("att-%d", m.attSeq)
		}
		att.TaskID = id
		m.attachments[att.ID] = att
	}
	return t, nil
}

func (m *mockStorage) Get(_ context.Context, id string) (model.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	t, ok := m.tasks[id]
	if !ok {
		return model.Task{}, model.ErrNotFound
	}
	return t, nil
}

func (m *mockStorage) Update(ctx context.Context, t model.Task) error {
	return m.UpdateWithAttachments(ctx, t, nil, nil)
}

func (m *mockStorage) UpdateWithAttachments(_ context.Context, t model.Task, add []model.Attachment, removeIDs []string) error {
	for _, att := range add {
		if _, _, err := model.ValidateAttachment(att.Filename, att.Data); err != nil {
			return err
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cur, ok := m.tasks[t.ID]
	if !ok {
		return model.ErrNotFound
	}
	if cur.Version != t.Version {
		return model.ErrConflict
	}

	// Kiểm tra tất cả removeIDs thuộc đúng t.ID trước khi xóa.
	for _, rid := range removeIDs {
		att, exists := m.attachments[rid]
		if !exists || att.TaskID != t.ID {
			return model.ErrInvalidInput
		}
	}

	existingCount := 0
	for _, att := range m.attachments {
		if att.TaskID == t.ID {
			existingCount++
		}
	}
	if existingCount-len(removeIDs)+len(add) > model.MaxAttachmentsPerTask {
		return model.ErrTooManyAttachments
	}

	for _, rid := range removeIDs {
		delete(m.attachments, rid)
	}
	for _, att := range add {
		m.attSeq++
		if att.ID == "" {
			att.ID = fmt.Sprintf("att-%d", m.attSeq)
		}
		att.TaskID = t.ID
		m.attachments[att.ID] = att
	}

	t.Version = cur.Version + 1
	t.CreatedBy = cur.CreatedBy
	m.tasks[t.ID] = t
	return nil
}

func (m *mockStorage) Delete(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if _, ok := m.tasks[id]; !ok {
		return model.ErrNotFound
	}
	delete(m.tasks, id)
	for attID, att := range m.attachments {
		if att.TaskID == id {
			delete(m.attachments, attID)
		}
	}
	return nil
}

func (m *mockStorage) ListAttachments(_ context.Context, taskID string) ([]model.Attachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	var out []model.Attachment
	for _, att := range m.attachments {
		if att.TaskID == taskID {
			att.Data = nil
			out = append(out, att)
		}
	}
	slices.SortFunc(out, func(a, b model.Attachment) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (m *mockStorage) GetAttachment(_ context.Context, id string) (model.Attachment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	att, ok := m.attachments[id]
	if !ok {
		return model.Attachment{}, model.ErrNotFound
	}
	return att, nil
}

func (m *mockStorage) CountAttachmentsByTask(_ context.Context, taskIDs []string) (map[string]int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	wanted := make(map[string]bool, len(taskIDs))
	for _, id := range taskIDs {
		wanted[id] = true
	}
	counts := make(map[string]int)
	for _, att := range m.attachments {
		if wanted[att.TaskID] {
			counts[att.TaskID]++
		}
	}
	return counts, nil
}

func (m *mockStorage) List(_ context.Context, f model.Filter) ([]model.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	res := make([]model.Task, 0, len(m.tasks))
	for _, t := range m.tasks {
		if f.Match(t) {
			res = append(res, t)
		}
	}
	slices.SortFunc(res, func(a, b model.Task) int {
		return cmp.Compare(b.ID, a.ID)
	})
	return res, nil
}

func TestTaskService_AddDefaultsAndVietnamTimezone(t *testing.T) {
	ctx := context.Background()
	store := newMockStorage()

	// 2026-12-30 18:30:00 UTC tương ứng 2026-12-31 01:30:00 giờ Việt Nam (UTC+7).
	fixedUTC := func() time.Time {
		return time.Date(2026, 12, 30, 18, 30, 0, 0, time.UTC)
	}

	var logBuf bytes.Buffer
	logger := config.NewLogger(&logBuf, slog.LevelInfo)
	svc := NewTaskService(store, fixedUTC, logger)

	member := model.User{Username: "  Khoa  ", Role: model.RoleMember}
	created, err := svc.Add(ctx, member, model.Task{
		ID:        "fake-id-must-be-ignored",
		Summary:   "Kiểm tra múi giờ VN",
		CreatedBy: "someone-else",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}

	if created.Date != "2026-12-31" {
		t.Errorf("Date = %q; mong muốn 2026-12-31 (giờ VN UTC+7)", created.Date)
	}
	if created.UpdatedDate != "2026-12-31" {
		t.Errorf("UpdatedDate = %q; mong muốn 2026-12-31", created.UpdatedDate)
	}
	if created.ID != "2026.12.31.001" {
		t.Errorf("ID = %q; mong muốn 2026.12.31.001", created.ID)
	}
	if created.Status != model.StatusNew {
		t.Errorf("Status = %q; mong muốn mặc định %q", created.Status, model.StatusNew)
	}
	if created.CreatedBy != "khoa" {
		t.Errorf("CreatedBy = %q; mong muốn \"khoa\"", created.CreatedBy)
	}
	if created.Version != 1 {
		t.Errorf("Version = %d; mong muốn 1", created.Version)
	}

	// Kiểm tra audit log có ghi actor và task_id.
	logOut := logBuf.String()
	if !strings.Contains(logOut, `"action":"task.add"`) || !strings.Contains(logOut, `"task_id":"2026.12.31.001"`) {
		t.Errorf("audit log thiếu thông tin cần thiết: %s", logOut)
	}
}

func TestTaskService_UpdateDateKeepsIDAndUpdatesUpdatedDate(t *testing.T) {
	ctx := context.Background()
	store := newMockStorage()

	// Ngày tạo: 2026-12-30 00:30 giờ Việt Nam (17:30 UTC ngày 29/12) -> kiểm tra luôn TASK-03
	currentNow := time.Date(2026, 12, 29, 17, 30, 0, 0, time.UTC)
	svc := NewTaskService(store, func() time.Time { return currentNow }, nil)

	member := model.User{Username: "khoa", Role: model.RoleMember}
	created, err := svc.Add(ctx, member, model.Task{Summary: "Công việc đầu ngày VN"})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	if created.Date != "2026-12-30" || created.ID != "2026.12.30.001" || created.UpdatedDate != "2026-12-30" {
		t.Fatalf("Add() lúc 00:30 VN không đúng ngày VN: %+v", created)
	}

	// Sang ngày 2027-01-02 giờ VN: sửa Date của việc -> ID giữ nguyên, UpdatedDate đổi sang 2027-01-02 (TASK-06)
	currentNow = time.Date(2027, 1, 1, 18, 0, 0, 0, time.UTC)
	upd := created
	upd.Date = "2027-01-05"
	upd.Summary = "Đổi ngày hẹn"
	if err := svc.Update(ctx, member, upd); err != nil {
		t.Fatalf("Update() đổi Date lỗi = %v", err)
	}

	got, err := svc.Get(ctx, member, created.ID)
	if err != nil {
		t.Fatalf("Get() lỗi = %v", err)
	}
	if got.ID != "2026.12.30.001" {
		t.Errorf("ID bị đổi thành %q; mong muốn giữ nguyên 2026.12.30.001", got.ID)
	}
	if got.Date != "2027-01-05" {
		t.Errorf("Date = %q; mong muốn 2027-01-05", got.Date)
	}
	if got.UpdatedDate != "2027-01-02" {
		t.Errorf("UpdatedDate = %q; mong muốn 2027-01-02", got.UpdatedDate)
	}
}

func TestTaskService_RBACPermissions(t *testing.T) {
	ctx := context.Background()
	fixedNow := func() time.Time {
		return time.Date(2026, 12, 30, 9, 0, 0, 0, vnLocation)
	}

	viewer := model.User{Username: "v1", Role: model.RoleViewer}
	memberA := model.User{Username: "khoa", Role: model.RoleMember}
	memberB := model.User{Username: "lan", Role: model.RoleMember}
	admin := model.User{Username: "boss", Role: model.RoleAdmin}
	disabledAdmin := model.User{Username: "boss", Role: model.RoleAdmin, Disabled: true}

	t.Run("Add theo từng vai trò", func(t *testing.T) {
		tests := []struct {
			name      string
			actor     model.User
			wantErrIs error
		}{
			{name: "viewer bị từ chối", actor: viewer, wantErrIs: model.ErrForbidden},
			{name: "member được thêm", actor: memberA, wantErrIs: nil},
			{name: "admin được thêm", actor: admin, wantErrIs: nil},
			{name: "admin bị khóa bị từ chối", actor: disabledAdmin, wantErrIs: model.ErrForbidden},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				svc := NewTaskService(newMockStorage(), fixedNow, nil)
				_, err := svc.Add(ctx, tc.actor, model.Task{Summary: "Công việc mẫu"})
				if !errors.Is(err, tc.wantErrIs) {
					t.Errorf("Add() lỗi = %v; mong muốn %v", err, tc.wantErrIs)
				}
			})
		}
	})

	t.Run("Get và List theo từng vai trò", func(t *testing.T) {
		store := newMockStorage()
		svc := NewTaskService(store, fixedNow, nil)
		created, err := svc.Add(ctx, memberA, model.Task{Summary: "Việc A", Module: "Auth"})
		if err != nil {
			t.Fatalf("seed Add() lỗi = %v", err)
		}

		for _, actor := range []model.User{viewer, memberA, memberB, admin} {
			if _, err := svc.Get(ctx, actor, created.ID); err != nil {
				t.Errorf("Get() cho %s (%s) lỗi = %v", actor.Username, actor.Role, err)
			}
			items, err := svc.List(ctx, actor, model.Filter{})
			if err != nil || len(items) != 1 {
				t.Errorf("List() cho %s (%s) = (%d items, %v); mong muốn 1 item", actor.Username, actor.Role, len(items), err)
			}
		}

		if _, err := svc.Get(ctx, disabledAdmin, created.ID); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("Get() cho user bị khóa lỗi = %v; mong muốn %v", err, model.ErrForbidden)
		}
		if _, err := svc.List(ctx, disabledAdmin, model.Filter{}); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("List() cho user bị khóa lỗi = %v; mong muốn %v", err, model.ErrForbidden)
		}
	})

	t.Run("Update phân quyền sở hữu và giữ nguyên CreatedBy", func(t *testing.T) {
		tests := []struct {
			name      string
			actor     model.User
			wantErrIs error
		}{
			{name: "viewer không được sửa", actor: viewer, wantErrIs: model.ErrForbidden},
			{name: "member khác không được sửa việc của khoa", actor: memberB, wantErrIs: model.ErrForbidden},
			{name: "member tự sửa việc mình tạo", actor: memberA, wantErrIs: nil},
			{name: "admin sửa việc của người khác", actor: admin, wantErrIs: nil},
			{name: "admin bị khóa không được sửa", actor: disabledAdmin, wantErrIs: model.ErrForbidden},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				store := newMockStorage()
				svc := NewTaskService(store, fixedNow, nil)
				created, err := svc.Add(ctx, memberA, model.Task{Summary: "Việc của khoa"})
				if err != nil {
					t.Fatalf("seed Add() lỗi = %v", err)
				}

				upd := created
				upd.Summary = "Đã sửa"
				upd.CreatedBy = tc.actor.Username // thử giả mạo CreatedBy

				err = svc.Update(ctx, tc.actor, upd)
				if !errors.Is(err, tc.wantErrIs) {
					t.Fatalf("Update() lỗi = %v; mong muốn %v", err, tc.wantErrIs)
				}
				if tc.wantErrIs == nil {
					got, _ := store.Get(ctx, created.ID)
					if got.CreatedBy != "khoa" {
						t.Errorf("CreatedBy bị thay đổi thành %q; mong muốn giữ nguyên \"khoa\"", got.CreatedBy)
					}
					if got.Version != 2 {
						t.Errorf("Version = %d; mong muốn 2", got.Version)
					}
				}
			})
		}
	})

	t.Run("Delete phân quyền sở hữu", func(t *testing.T) {
		tests := []struct {
			name      string
			actor     model.User
			wantErrIs error
		}{
			{name: "viewer không được xóa", actor: viewer, wantErrIs: model.ErrForbidden},
			{name: "member khác không được xóa việc của khoa", actor: memberB, wantErrIs: model.ErrForbidden},
			{name: "member tự xóa việc mình tạo", actor: memberA, wantErrIs: nil},
			{name: "admin xóa việc của người khác", actor: admin, wantErrIs: nil},
			{name: "admin bị khóa không được xóa", actor: disabledAdmin, wantErrIs: model.ErrForbidden},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				store := newMockStorage()
				svc := NewTaskService(store, fixedNow, nil)
				created, err := svc.Add(ctx, memberA, model.Task{Summary: "Việc của khoa"})
				if err != nil {
					t.Fatalf("seed Add() lỗi = %v", err)
				}

				err = svc.Delete(ctx, tc.actor, created.ID)
				if !errors.Is(err, tc.wantErrIs) {
					t.Errorf("Delete() lỗi = %v; mong muốn %v", err, tc.wantErrIs)
				}
			})
		}
	})
}

func TestTaskService_ErrorCases(t *testing.T) {
	ctx := context.Background()
	store := newMockStorage()
	svc := NewTaskService(store, nil, nil)
	admin := model.User{Username: "boss", Role: model.RoleAdmin}

	// ErrInvalidInput khi Summary trống
	if _, err := svc.Add(ctx, admin, model.Task{Summary: "   "}); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("Add() Summary trống lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}

	// ErrInvalidInput khi ID rỗng ở Get, Update, Delete
	if _, err := svc.Get(ctx, admin, "  "); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("Get() ID rỗng lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}
	if err := svc.Update(ctx, admin, model.Task{ID: ""}); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("Update() ID rỗng lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}
	if err := svc.Delete(ctx, admin, ""); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("Delete() ID rỗng lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}

	// ErrInvalidInput khi Filter sai định dạng
	if _, err := svc.List(ctx, admin, model.Filter{Date: "invalid"}); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("List() filter sai lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}

	// ErrNotFound ở Get, Update, Delete
	if _, err := svc.Get(ctx, admin, "2026.12.30.999"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Get() không tồn tại lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}
	if err := svc.Update(ctx, admin, model.Task{ID: "2026.12.30.999", Date: "2026-12-30", Summary: "X", Status: model.StatusNew}); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Update() không tồn tại lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}
	if err := svc.Delete(ctx, admin, "2026.12.30.999"); !errors.Is(err, model.ErrNotFound) {
		t.Errorf("Delete() không tồn tại lỗi = %v; mong muốn %v", err, model.ErrNotFound)
	}

	// ErrInvalidInput khi Update dữ liệu không hợp lệ
	created, err := svc.Add(ctx, admin, model.Task{Date: "2026-12-30", Summary: "Hợp lệ"})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	badUpd := created
	badUpd.Summary = ""
	if err := svc.Update(ctx, admin, badUpd); !errors.Is(err, model.ErrInvalidInput) {
		t.Errorf("Update() Summary trống lỗi = %v; mong muốn %v", err, model.ErrInvalidInput)
	}

	// ErrConflict khi hai người cùng sửa 1 version
	upd1 := created
	upd1.Summary = "Người 1 sửa"
	if err := svc.Update(ctx, admin, upd1); err != nil {
		t.Fatalf("Update() người 1 lỗi = %v", err)
	}
	upd2 := created // vẫn giữ Version = 1
	upd2.Summary = "Người 2 sửa"
	if err := svc.Update(ctx, admin, upd2); !errors.Is(err, model.ErrConflict) {
		t.Errorf("Update() sai version lỗi = %v; mong muốn %v", err, model.ErrConflict)
	}

	// ErrLimit khi vượt quá 999 việc trong ngày
	store.mu.Lock()
	store.counters["2026-12-30"] = 999
	store.mu.Unlock()
	if _, err := svc.Add(ctx, admin, model.Task{Date: "2026-12-30", Summary: "Việc thứ 1000"}); !errors.Is(err, model.ErrLimit) {
		t.Errorf("Add() vượt 999 lỗi = %v; mong muốn %v", err, model.ErrLimit)
	}
}

func TestTaskService_ConcurrentActorsRaceFree(t *testing.T) {
	ctx := context.Background()
	svc := NewTaskService(newMockStorage(), func() time.Time {
		return time.Date(2026, 12, 30, 10, 0, 0, 0, vnLocation)
	}, nil)

	actors := []model.User{
		{Username: "khoa", Role: model.RoleMember},
		{Username: "lan", Role: model.RoleMember},
		{Username: "boss", Role: model.RoleAdmin},
	}

	var wg sync.WaitGroup
	for _, actor := range actors {
		wg.Add(1)
		go func(u model.User) {
			defer wg.Done()
			for range 10 {
				created, err := svc.Add(ctx, u, model.Task{Summary: "Tạo song song bởi " + u.Username})
				if err != nil {
					t.Errorf("Add(%s) lỗi = %v", u.Username, err)
					return
				}
				if created.CreatedBy != u.Username {
					t.Errorf("rò rỉ actor giữa các goroutine: CreatedBy=%q, mong muốn=%q", created.CreatedBy, u.Username)
				}
			}
		}(actor)
	}
	wg.Wait()

	all, err := svc.List(ctx, actors[2], model.Filter{})
	if err != nil {
		t.Fatalf("List() lỗi = %v", err)
	}
	if len(all) != 30 {
		t.Errorf("tổng số việc = %d; mong muốn 30", len(all))
	}
}

func TestTaskService_RequesterAndDepartment(t *testing.T) {
	ctx := context.Background()
	svc := NewTaskService(newMockStorage(), func() time.Time {
		return time.Date(2026, 12, 30, 10, 0, 0, 0, vnLocation)
	}, nil)
	member := model.User{Username: "khoa", Role: model.RoleMember}

	created, err := svc.Add(ctx, member, model.Task{
		Requester:  "  Nguyễn Thị Mai  ",
		Department: "  Phòng Kế Toán  ",
		Module:     "Hóa Đơn",
		Summary:    "Xuất báo cáo cuối năm",
	})
	if err != nil {
		t.Fatalf("Add() lỗi = %v", err)
	}
	if created.Requester != "Nguyễn Thị Mai" || created.Department != "Phòng Kế Toán" {
		t.Errorf("Requester/Department sau Add = (%q, %q); mong muốn đã cắt khoảng trắng", created.Requester, created.Department)
	}

	filtered, err := svc.List(ctx, member, model.Filter{Requester: "thị mai", Department: "KẾ TOÁN"})
	if err != nil || len(filtered) != 1 || filtered[0].ID != created.ID {
		t.Fatalf("List() lọc Requester/Department = (%+v, %v); mong muốn khớp %q", filtered, err, created.ID)
	}

	upd := created
	upd.Requester = "  Trần Văn Nam "
	upd.Department = " Phòng Nhân Sự "
	if err := svc.Update(ctx, member, upd); err != nil {
		t.Fatalf("Update() lỗi = %v", err)
	}

	got, err := svc.Get(ctx, member, created.ID)
	if err != nil {
		t.Fatalf("Get() lỗi = %v", err)
	}
	if got.Requester != "Trần Văn Nam" || got.Department != "Phòng Nhân Sự" {
		t.Errorf("Requester/Department sau Update = (%q, %q)", got.Requester, got.Department)
	}
}

func TestTaskService_AttachmentsRBACAndAudit(t *testing.T) {
	ctx := context.Background()
	var logBuf bytes.Buffer
	logger := config.NewLogger(&logBuf, slog.LevelInfo)
	svc := NewTaskService(newMockStorage(), func() time.Time {
		return time.Date(2026, 12, 30, 10, 0, 0, 0, vnLocation)
	}, logger)

	viewer := model.User{Username: "xem", Role: model.RoleViewer}
	memberA := model.User{Username: "khoa", Role: model.RoleMember}
	memberB := model.User{Username: "lan", Role: model.RoleMember}
	admin := model.User{Username: "boss", Role: model.RoleAdmin}
	disabled := model.User{Username: "locked", Role: model.RoleAdmin, Disabled: true}

	pdf := model.Attachment{Filename: "baocao.pdf", Data: []byte("%PDF-1.4\n%%EOF\n")}
	png := model.Attachment{Filename: "hinh.png", Data: append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 24)...)}

	// viewer không được thêm việc kèm tệp
	if _, err := svc.AddWithAttachments(ctx, viewer, model.Task{Summary: "No"}, []model.Attachment{pdf}); !errors.Is(err, model.ErrForbidden) {
		t.Fatalf("viewer AddWithAttachments() lỗi = %v; mong muốn %v", err, model.ErrForbidden)
	}

	// memberA thêm việc kèm 2 tệp hợp lệ
	created, err := svc.AddWithAttachments(ctx, memberA, model.Task{Summary: "Việc có file"}, []model.Attachment{pdf, png})
	if err != nil {
		t.Fatalf("memberA AddWithAttachments() lỗi = %v", err)
	}
	if !strings.Contains(logBuf.String(), `"attachments_added":2`) {
		t.Errorf("audit log thiếu attachments_added: %s", logBuf.String())
	}

	// viewer đọc danh sách, tải tệp, đếm số tệp đều được; user bị khóa bị chặn 403
	atts, err := svc.ListAttachments(ctx, viewer, created.ID)
	if err != nil || len(atts) != 2 {
		t.Fatalf("viewer ListAttachments() = (%d, %v); mong muốn 2", len(atts), err)
	}
	if _, err := svc.GetAttachment(ctx, viewer, atts[0].ID); err != nil {
		t.Errorf("viewer GetAttachment() lỗi = %v", err)
	}
	counts, err := svc.CountAttachmentsByTask(ctx, viewer, []string{created.ID})
	if err != nil || counts[created.ID] != 2 {
		t.Errorf("viewer CountAttachmentsByTask() = (%v, %v)", counts, err)
	}
	if _, err := svc.ListAttachments(ctx, disabled, created.ID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("disabled ListAttachments() lỗi = %v; mong muốn %v", err, model.ErrForbidden)
	}
	if _, err := svc.GetAttachment(ctx, disabled, atts[0].ID); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("disabled GetAttachment() lỗi = %v; mong muốn %v", err, model.ErrForbidden)
	}

	// memberB không được xóa/thêm tệp vào việc của memberA
	if err := svc.UpdateWithAttachments(ctx, memberB, created, nil, []string{atts[0].ID}); !errors.Is(err, model.ErrForbidden) {
		t.Errorf("memberB UpdateWithAttachments() lỗi = %v; mong muốn %v", err, model.ErrForbidden)
	}

	// admin xóa 1 tệp và thêm 1 tệp mới trong cùng 1 transaction
	if err := svc.UpdateWithAttachments(ctx, admin, created, []model.Attachment{pdf}, []string{atts[0].ID}); err != nil {
		t.Fatalf("admin UpdateWithAttachments() lỗi = %v", err)
	}
	if !strings.Contains(logBuf.String(), `"attachments_removed":1`) {
		t.Errorf("audit log thiếu attachments_removed: %s", logBuf.String())
	}

	// Tệp giả mạo bị từ chối ngay ở tầng Service
	bad := model.Attachment{Filename: "fake.png", Data: []byte("<html>xss</html>")}
	if _, err := svc.AddWithAttachments(ctx, admin, model.Task{Summary: "Bad"}, []model.Attachment{bad}); !errors.Is(err, model.ErrUnsupportedFileType) {
		t.Errorf("AddWithAttachments(tệp giả mạo) lỗi = %v; mong muốn %v", err, model.ErrUnsupportedFileType)
	}
}

func TestTaskService_DashboardAdminOnlyAndStats(t *testing.T) {
	ctx := context.Background()
	svc := NewTaskService(newMockStorage(), func() time.Time {
		return time.Date(2026, 12, 30, 10, 0, 0, 0, vnLocation)
	}, nil)

	viewer := model.User{Username: "xem", Role: model.RoleViewer}
	member := model.User{Username: "khoa", Role: model.RoleMember}
	admin := model.User{Username: "boss", Role: model.RoleAdmin}
	disabledAdmin := model.User{Username: "boss", Role: model.RoleAdmin, Disabled: true}

	// Chặn viewer, member và admin bị khóa -> ErrForbidden
	for _, actor := range []model.User{viewer, member, disabledAdmin} {
		if _, err := svc.Dashboard(ctx, actor); !errors.Is(err, model.ErrForbidden) {
			t.Errorf("Dashboard(%s/%s/disabled=%v) lỗi = %v; mong muốn %v", actor.Username, actor.Role, actor.Disabled, err, model.ErrForbidden)
		}
	}

	// Admin xem khi 0 việc
	emptyStats, err := svc.Dashboard(ctx, admin)
	if err != nil {
		t.Fatalf("Dashboard(admin, 0 việc) lỗi = %v", err)
	}
	if emptyStats.TotalTasks != 0 || len(emptyStats.ByStatus) != 6 {
		t.Errorf("emptyStats không khớp: %+v", emptyStats)
	}

	// Seed vài việc nhiều module/trạng thái + module trống tiếng Việt
	for _, item := range []model.Task{
		{Module: "Kế Toán", Department: "Tài Chính", Summary: "Việc 1", Status: model.StatusDone},
		{Module: "kế toán", Department: "tài chính", Summary: "Việc 2", Status: model.StatusInProgress},
		{Module: "", Department: "Nhân Sự", Summary: "Việc 3", Status: model.StatusNew},
	} {
		if _, err := svc.Add(ctx, admin, item); err != nil {
			t.Fatalf("seed Add() lỗi = %v", err)
		}
	}

	stats, err := svc.Dashboard(ctx, admin)
	if err != nil {
		t.Fatalf("Dashboard(admin) lỗi = %v", err)
	}
	if stats.TotalTasks != 3 || stats.TotalModules != 1 || stats.TotalDepartments != 2 || stats.DoneCount != 1 {
		t.Errorf("Dashboard stats không khớp: %+v", stats)
	}
	if len(stats.ByModule) != 2 || stats.ByModule[0].Module != "Kế Toán" || stats.ByModule[1].Module != model.UncategorizedModule {
		t.Errorf("ByModule không khớp: %+v", stats.ByModule)
	}
}
