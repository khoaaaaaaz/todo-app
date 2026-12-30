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
	store  storage.Storage
	now    func() time.Time
	logger *slog.Logger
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
	return &TaskService{
		store:  store,
		now:    now,
		logger: logger,
	}
}

func (s *TaskService) todayVN() string {
	return s.now().In(vnLocation).Format(model.DateLayout)
}

func canRead(actor model.User) bool {
	return !actor.Disabled && actor.Role.IsValid()
}

// Add kiểm tra quyền, gán mặc định Date/Status/UpdatedDate/CreatedBy, kiểm tra hợp lệ và lưu mới.
func (s *TaskService) Add(ctx context.Context, actor model.User, t model.Task) (model.Task, error) {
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

	created, err := s.store.Add(ctx, t)
	if err != nil {
		return model.Task{}, err
	}

	s.logger.Info("đã thêm công việc",
		"action", "task.add",
		"actor", actor.Username,
		"role", string(actor.Role),
		"task_id", created.ID,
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

// Update kiểm tra quyền dựa trên bản ghi hiện có trong Storage, giữ nguyên ID và CreatedBy,
// cập nhật UpdatedDate theo giờ Việt Nam và ghi audit log.
func (s *TaskService) Update(ctx context.Context, actor model.User, t model.Task) error {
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

	if err := s.store.Update(ctx, t); err != nil {
		return err
	}

	s.logger.Info("đã cập nhật công việc",
		"action", "task.update",
		"actor", actor.Username,
		"role", string(actor.Role),
		"task_id", t.ID,
	)
	return nil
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
