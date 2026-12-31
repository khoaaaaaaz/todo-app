package service

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	_ "time/tzdata"

	"todo-app/internal/model"
	"todo-app/internal/storage"
)

var vnLocation = loadVietnamLocation()

func loadVietnamLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		return time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}
	return loc
}

// TaskService điều phối quy tắc nghiệp vụ, phân quyền, múi giờ Việt Nam và audit log cho công việc.
// Tuyệt đối không lưu actor làm field của struct để an toàn khi phục vụ nhiều request đồng thời.
type TaskService struct {
	store           storage.Storage
	attStore        storage.AttachmentStorage
	listCountsStore storage.TaskListWithCountsStorage
	now             func() time.Time
	logger          *slog.Logger
}

// NewTaskService khởi tạo TaskService với Dependency Injection.
// Nếu now == nil sẽ mặc định dùng time.Now() theo múi giờ Asia/Ho_Chi_Minh.
// Nếu logger == nil sẽ mặc định dùng logger bỏ qua đầu ra (io.Discard).
func NewTaskService(store storage.Storage, now func() time.Time, logger *slog.Logger) *TaskService {
	if now == nil {
		now = func() time.Time {
			return time.Now().In(vnLocation)
		}
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	attStore, _ := store.(storage.AttachmentStorage)
	listCountsStore, _ := store.(storage.TaskListWithCountsStorage)
	return &TaskService{
		store:           store,
		attStore:        attStore,
		listCountsStore: listCountsStore,
		now:             now,
		logger:          logger,
	}
}

func (s *TaskService) todayVN() string {
	return s.now().In(vnLocation).Format(model.DateLayout)
}

func canRead(actor model.User) bool {
	return !actor.Disabled && actor.Role.IsValid()
}

func (s *TaskService) nowVNTimestamp() string {
	return s.now().In(vnLocation).Format(time.RFC3339)
}

func (s *TaskService) prepareServiceAttachments(actor model.User, raw []model.Attachment) ([]model.Attachment, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	uploader := model.NormalizeUsername(actor.Username)
	createdAt := s.nowVNTimestamp()
	prepared := make([]model.Attachment, 0, len(raw))
	for _, att := range raw {
		cleanName, contentType, err := model.ValidateAttachment(att.Filename, att.Data)
		if err != nil {
			return nil, err
		}
		prepared = append(prepared, model.Attachment{
			ID:          att.ID,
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

// Add kiểm tra quyền, gán mặc định Date/Status/UpdatedDate/CreatedBy, kiểm tra hợp lệ và lưu mới.
func (s *TaskService) Add(ctx context.Context, actor model.User, t model.Task) (model.Task, error) {
	return s.AddWithAttachments(ctx, actor, t, nil)
}

// AddWithAttachments kiểm tra quyền, validate toàn bộ công việc và tệp đính kèm, sau đó lưu nguyên tử trong 1 transaction.
func (s *TaskService) AddWithAttachments(ctx context.Context, actor model.User, t model.Task, attachments []model.Attachment) (model.Task, error) {
	if !model.CanAdd(actor) {
		s.logger.Warn("từ chối thêm công việc",
			"action", "task.add",
			"actor", actor.Username,
			"role", string(actor.Role),
		)
		return model.Task{}, model.ErrForbidden
	}

	today := s.todayVN()
	t.Date = strings.TrimSpace(t.Date)
	if t.Date == "" {
		t.Date = today
	}

	t.Requester = strings.TrimSpace(t.Requester)
	t.Department = strings.TrimSpace(t.Department)

	t.Status = model.Status(strings.TrimSpace(string(t.Status)))
	if t.Status == "" {
		t.Status = model.StatusNew
	}

	t.ID = ""
	t.Version = 0
	t.UpdatedDate = today
	t.CreatedBy = model.NormalizeUsername(actor.Username)

	if err := t.Validate(); err != nil {
		return model.Task{}, err
	}
	if len(attachments) > model.MaxAttachmentsPerTask {
		return model.Task{}, model.ErrTooManyAttachments
	}
	prepared, err := s.prepareServiceAttachments(actor, attachments)
	if err != nil {
		return model.Task{}, err
	}

	var created model.Task
	if len(prepared) == 0 && s.attStore == nil {
		created, err = s.store.Add(ctx, t)
	} else {
		if s.attStore == nil {
			return model.Task{}, fmt.Errorf("storage không hỗ trợ tệp đính kèm")
		}
		created, err = s.attStore.AddWithAttachments(ctx, t, prepared)
	}
	if err != nil {
		return model.Task{}, err
	}

	s.logger.Info("đã thêm công việc",
		"action", "task.add",
		"actor", actor.Username,
		"role", string(actor.Role),
		"task_id", created.ID,
		"attachments_added", len(prepared),
	)
	return created, nil
}

// Get trả về chi tiết một công việc theo ID cho người dùng hợp lệ đang hoạt động.
func (s *TaskService) Get(ctx context.Context, actor model.User, id string) (model.Task, error) {
	if !canRead(actor) {
		return model.Task{}, model.ErrForbidden
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return model.Task{}, fmt.Errorf("%w: ID không được để trống", model.ErrInvalidInput)
	}
	return s.store.Get(ctx, id)
}

// List kiểm tra quyền đọc, kiểm tra định dạng bộ lọc và trả danh sách công việc.
func (s *TaskService) List(ctx context.Context, actor model.User, f model.Filter) ([]model.Task, error) {
	if !canRead(actor) {
		return nil, model.ErrForbidden
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	return s.store.List(ctx, f)
}

// ListWithAttachmentCounts trả danh sách công việc kèm số lượng tệp đính kèm của từng việc.
// Tận dụng đường dẫn 1 truy vấn SQL duy nhất khi Storage hỗ trợ để giảm độ trễ mạng trên Turso.
func (s *TaskService) ListWithAttachmentCounts(ctx context.Context, actor model.User, f model.Filter) ([]model.Task, map[string]int, error) {
	if !canRead(actor) {
		return nil, nil, model.ErrForbidden
	}
	if err := f.Validate(); err != nil {
		return nil, nil, err
	}
	if s.listCountsStore != nil {
		return s.listCountsStore.ListWithAttachmentCounts(ctx, f)
	}
	tasks, err := s.store.List(ctx, f)
	if err != nil {
		return nil, nil, err
	}
	if len(tasks) == 0 || s.attStore == nil {
		return tasks, map[string]int{}, nil
	}
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	counts, err := s.attStore.CountAttachmentsByTask(ctx, ids)
	if err != nil {
		return nil, nil, err
	}
	return tasks, counts, nil
}

// Update kiểm tra quyền dựa trên bản ghi hiện có trong Storage, giữ nguyên ID và CreatedBy,
// cập nhật UpdatedDate theo giờ Việt Nam và ghi audit log.
func (s *TaskService) Update(ctx context.Context, actor model.User, t model.Task) error {
	return s.UpdateWithAttachments(ctx, actor, t, nil, nil)
}

// UpdateWithAttachments cập nhật công việc cùng thêm/xóa tệp đính kèm trong 1 transaction.
func (s *TaskService) UpdateWithAttachments(ctx context.Context, actor model.User, t model.Task, add []model.Attachment, removeIDs []string) error {
	t.ID = strings.TrimSpace(t.ID)
	if t.ID == "" {
		return fmt.Errorf("%w: ID không được để trống", model.ErrInvalidInput)
	}

	existing, err := s.store.Get(ctx, t.ID)
	if err != nil {
		return err
	}

	if !model.CanModify(actor, existing) {
		s.logger.Warn("từ chối sửa công việc",
			"action", "task.update",
			"actor", actor.Username,
			"role", string(actor.Role),
			"task_id", existing.ID,
		)
		return model.ErrForbidden
	}

	// Chặn tuyệt đối việc thay đổi ID hoặc CreatedBy.
	t.ID = existing.ID
	t.CreatedBy = existing.CreatedBy
	t.Date = strings.TrimSpace(t.Date)
	t.Requester = strings.TrimSpace(t.Requester)
	t.Department = strings.TrimSpace(t.Department)
	t.Status = model.Status(strings.TrimSpace(string(t.Status)))
	t.UpdatedDate = s.todayVN()

	if err := t.Validate(); err != nil {
		return err
	}
	prepared, err := s.prepareServiceAttachments(actor, add)
	if err != nil {
		return err
	}

	if len(prepared) == 0 && len(removeIDs) == 0 && s.attStore == nil {
		err = s.store.Update(ctx, t)
	} else {
		if s.attStore == nil {
			return fmt.Errorf("storage không hỗ trợ tệp đính kèm")
		}
		err = s.attStore.UpdateWithAttachments(ctx, t, prepared, removeIDs)
	}
	if err != nil {
		return err
	}

	s.logger.Info("đã cập nhật công việc",
		"action", "task.update",
		"actor", actor.Username,
		"role", string(actor.Role),
		"task_id", t.ID,
		"attachments_added", len(prepared),
		"attachments_removed", len(removeIDs),
	)
	return nil
}

// ListAttachments trả danh sách siêu dữ liệu tệp đính kèm của một công việc (không đọc BLOB).
func (s *TaskService) ListAttachments(ctx context.Context, actor model.User, taskID string) ([]model.Attachment, error) {
	if !canRead(actor) {
		return nil, model.ErrForbidden
	}
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return nil, fmt.Errorf("%w: ID không được để trống", model.ErrInvalidInput)
	}
	if s.attStore == nil {
		return nil, nil
	}
	return s.attStore.ListAttachments(ctx, taskID)
}

// GetAttachment trả đầy đủ siêu dữ liệu và nội dung tệp đính kèm cho người dùng hợp lệ.
func (s *TaskService) GetAttachment(ctx context.Context, actor model.User, id string) (model.Attachment, error) {
	if !canRead(actor) {
		return model.Attachment{}, model.ErrForbidden
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return model.Attachment{}, fmt.Errorf("%w: ID tệp đính kèm không được để trống", model.ErrInvalidInput)
	}
	if s.attStore == nil {
		return model.Attachment{}, model.ErrNotFound
	}
	return s.attStore.GetAttachment(ctx, id)
}

// CountAttachmentsByTask trả số lượng tệp đính kèm theo từng công việc (không đọc BLOB).
func (s *TaskService) CountAttachmentsByTask(ctx context.Context, actor model.User, taskIDs []string) (map[string]int, error) {
	if !canRead(actor) {
		return nil, model.ErrForbidden
	}
	if s.attStore == nil || len(taskIDs) == 0 {
		return map[string]int{}, nil
	}
	return s.attStore.CountAttachmentsByTask(ctx, taskIDs)
}

// Dashboard tổng hợp số liệu thống kê theo Module và Status — chỉ dành riêng cho vai trò admin.
func (s *TaskService) Dashboard(ctx context.Context, actor model.User) (model.DashboardStats, error) {
	if !model.CanManageUsers(actor) {
		s.logger.Warn("từ chối xem dashboard",
			"action", "dashboard.view",
			"actor", actor.Username,
			"role", string(actor.Role),
		)
		return model.DashboardStats{}, model.ErrForbidden
	}

	tasks, err := s.store.List(ctx, model.Filter{})
	if err != nil {
		return model.DashboardStats{}, err
	}
	return model.BuildDashboardStats(tasks), nil
}

// Delete kiểm tra quyền dựa trên bản ghi hiện có trong Storage, xóa công việc và ghi audit log.
func (s *TaskService) Delete(ctx context.Context, actor model.User, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: ID không được để trống", model.ErrInvalidInput)
	}

	existing, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}

	if !model.CanModify(actor, existing) {
		s.logger.Warn("từ chối xóa công việc",
			"action", "task.delete",
			"actor", actor.Username,
			"role", string(actor.Role),
			"task_id", existing.ID,
		)
		return model.ErrForbidden
	}

	if err := s.store.Delete(ctx, existing.ID); err != nil {
		return err
	}

	s.logger.Info("đã xóa công việc",
		"action", "task.delete",
		"actor", actor.Username,
		"role", string(actor.Role),
		"task_id", existing.ID,
	)
	return nil
}
