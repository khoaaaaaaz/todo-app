package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"todo-app/internal/auth"
	"todo-app/internal/config"
	"todo-app/internal/model"
	"todo-app/internal/storage"
)

func TestTruncateRunes_VietnameseSafe(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{name: "ngắn hơn giới hạn giữ nguyên", in: "Quản lý", max: 10, want: "Quản lý"},
		{name: "đúng bằng giới hạn giữ nguyên", in: "Quản lý", max: 7, want: "Quản lý"},
		{name: "cắt tiếng Việt có dấu không hỏng UTF-8", in: "Quản lý công việc hàng ngày", max: 10, want: "Quản lý cô…"},
		{name: "max <= 0 trả chuỗi rỗng", in: "Xin chào", max: 0, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := truncateRunes(tc.in, tc.max)
			if !utf8.ValidString(got) {
				t.Fatalf("truncateRunes() tạo chuỗi UTF-8 không hợp lệ: %q", got)
			}
			if got != tc.want {
				t.Errorf("truncateRunes(%q, %d) = %q; mong muốn %q", tc.in, tc.max, got, tc.want)
			}
		})
	}
}

func TestInitial_VietnameseAndEmpty(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{in: "khoa", want: "k"},
		{in: "  admin  ", want: "a"},
		{in: "Đức", want: "Đ"},
		{in: "", want: "?"},
		{in: "   ", want: "?"},
	}
	for _, tc := range tests {
		if got := initial(tc.in); got != tc.want {
			t.Errorf("initial(%q) = %q; mong muốn %q", tc.in, got, tc.want)
		}
	}
}

func TestTemplateRenderer_AllPagesAndXSSAutoEscape(t *testing.T) {
	tr, err := newTemplateRenderer(nil)
	if err != nil {
		t.Fatalf("newTemplateRenderer() lỗi = %v", err)
	}

	admin := model.User{Username: "boss", Role: model.RoleAdmin}
	xssPayload := `<script>alert("xss")</script>`
	sampleTask := model.Task{
		ID:          "2026.12.30.001",
		Date:        "2026-12-30",
		Requester:   "Nguyễn Văn An",
		Department:  "Phòng Kế Toán",
		Module:      "Auth",
		Summary:     xssPayload,
		Detail:      "Chi tiết công việc tiếng Việt có dấu dài hơn bình thường",
		Status:      model.StatusInProgress,
		PIC:         "Khoa",
		UpdatedDate: "2026-12-30",
		CreatedBy:   "boss",
		Version:     3,
	}

	sampleAttachments := []model.Attachment{
		{ID: "att-img", TaskID: sampleTask.ID, Filename: "anh.png", ContentType: "image/png", SizeBytes: 2048, UploadedBy: "boss"},
		{ID: "att-pdf", TaskID: sampleTask.ID, Filename: "baocao.pdf", ContentType: "application/pdf", SizeBytes: 4096, UploadedBy: "boss"},
		{ID: "att-xls", TaskID: sampleTask.ID, Filename: "bang.xlsx", ContentType: "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", SizeBytes: 8192, UploadedBy: "boss"},
	}

	cases := []struct {
		page string
		data any
	}{
		{page: "login.html", data: loginPageData{pageBase: pageBase{Title: "Đăng nhập", Compact: true}, Username: "khoa"}},
		{page: "tasks_list.html", data: tasksListPageData{
			pageBase:         pageBase{Title: "Danh sách", User: admin, HasUser: true},
			Tasks:            []model.Task{sampleTask},
			AttachmentCounts: map[string]int{sampleTask.ID: 3},
			Statuses:         model.AllStatus(),
		}},
		{page: "task_detail.html", data: taskDetailPageData{
			pageBase:    pageBase{Title: "Chi tiết", User: admin, HasUser: true},
			Task:        sampleTask,
			Attachments: sampleAttachments,
		}},
		{page: "task_form.html", data: taskFormPageData{
			pageBase:    pageBase{Title: "Sửa", User: admin, HasUser: true},
			Task:        sampleTask,
			Attachments: sampleAttachments,
			Statuses:    model.AllStatus(),
			IsEdit:      true,
		}},
		{page: "task_delete.html", data: taskDetailPageData{
			pageBase: pageBase{Title: "Xóa", User: admin, HasUser: true},
			Task:     sampleTask,
		}},
		{page: "change_password.html", data: pageBase{Title: "Đổi mật khẩu", User: admin, HasUser: true, Compact: true}},
		{page: "users.html", data: usersPageData{
			pageBase: pageBase{Title: "Người dùng", User: admin, HasUser: true},
			Users:    []model.User{admin, {Username: "lan", Role: model.RoleMember, Disabled: true}},
			Roles:    model.AllRoles(),
		}},
		{page: "dashboard.html", data: dashboardPageData{
			pageBase: pageBase{Title: "Dashboard thống kê", User: admin, HasUser: true},
			Stats: model.BuildDashboardStats([]model.Task{
				sampleTask,
				{ID: "2026.12.30.002", Date: "2026-12-30", Module: "Kế Toán", Department: "Phòng Tài Chính", Summary: "Xong", Status: model.StatusDone},
				{ID: "2026.12.30.003", Date: "2026-12-30", Module: "", Summary: "Không module", Status: model.StatusNew},
			}),
			Statuses: model.AllStatus(),
		}},
		{page: "error.html", data: errorPageData{
			pageBase:   pageBase{Title: "Lỗi", User: admin, HasUser: true, Compact: true},
			StatusCode: http.StatusConflict,
			Heading:    "Xung đột dữ liệu",
			Message:    "Công việc đã bị người khác sửa.",
			BackURL:    "/tasks/2026.12.30.001/edit",
		}},
	}

	for _, tc := range cases {
		t.Run(tc.page, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tr.render(rec, http.StatusOK, tc.page, tc.data)
			if rec.Code != http.StatusOK {
				t.Fatalf("render(%s) status = %d; mong muốn 200; body = %s", tc.page, rec.Code, rec.Body.String())
			}
			body := rec.Body.String()
			if !utf8.ValidString(body) {
				t.Errorf("template %s chứa UTF-8 không hợp lệ", tc.page)
			}
			for _, bad := range []string{"Quáº£n", "Ã¡", "â€”", "Ä á»•i", "Ä Äƒng"} {
				if strings.Contains(body, bad) {
					t.Errorf("template %s bị lỗi font/encoding mojibake (%q)", tc.page, bad)
				}
			}
			if !strings.Contains(body, "— Quản lý công việc") {
				t.Errorf("template %s thiếu tiêu đề UTF-8 chuẩn '— Quản lý công việc'", tc.page)
			}
			if strings.Contains(body, xssPayload) {
				t.Errorf("template %s không escape XSS payload: %s", tc.page, body)
			}
			if tc.page == "tasks_list.html" {
				if strings.Contains(body, "<th>ID</th>") {
					t.Errorf("tasks_list.html không nên hiển thị cột ID ở bảng danh sách")
				}
				cols := []string{"<th>Date</th>", "<th>Người yêu cầu</th>", "<th>Phòng ban</th>", "<th>Module</th>", "<th>Summary</th>", "<th>Detail</th>", "<th>Status</th>", "<th>PIC</th>", "<th>Updated Date</th>"}
				prevIdx := -1
				for _, col := range cols {
					idx := strings.Index(body, col)
					if idx < 0 {
						t.Errorf("tasks_list.html thiếu cột bắt buộc %s", col)
						continue
					}
					if idx <= prevIdx {
						t.Errorf("tasks_list.html sai thứ tự cột tại %s", col)
					}
					prevIdx = idx
				}
				if !strings.Contains(body, `title="3 tệp đính kèm"`) {
					t.Errorf("tasks_list.html thiếu huy hiệu số tệp đính kèm")
				}
			}
			if tc.page == "task_form.html" {
				for _, needle := range []string{`enctype="multipart/form-data"`, `name="version" value="3"`, `name="requester"`, `name="department"`, `name="attachments"`, `name="remove_attachment"`, `data-att-toggle="att-img"`, `id="att-open-modal-btn"`, `id="att-upload-modal"`} {
					if !strings.Contains(body, needle) {
						t.Errorf("task_form.html thiếu trường bắt buộc %s", needle)
					}
				}
				if strings.Contains(body, `<img class="att-thumb"`) || strings.Contains(body, `<img src="/attachments/`) {
					t.Errorf("task_form.html chỉ nên hiển thị icon IMG gọn gàng, không hiển thị ảnh trực tiếp khi chưa bấm")
				}
			}
			if tc.page == "task_detail.html" {
				for _, needle := range []string{"Nguyễn Văn An", "Phòng Kế Toán", `data-lightbox-src="/attachments/att-img"`, `href="/attachments/att-pdf" target="_blank"`, `href="/attachments/att-xls?download=1"`, `id="att-lightbox"`, `id="att-lightbox-zoom"`} {
					if !strings.Contains(body, needle) {
						t.Errorf("task_detail.html thiếu thông tin %q", needle)
					}
				}
				if strings.Contains(body, `<img src="/attachments/`) {
					t.Errorf("task_detail.html chỉ nên hiển thị icon IMG gọn gàng, bấm vào mới mở ảnh trong Lightbox")
				}
			}
			if tc.page == "dashboard.html" {
				for _, needle := range []string{"Dashboard thống kê", "Phân bổ theo trạng thái", "Ma trận yêu cầu theo Module × Status", "Chưa phân loại", `/tasks?module=K%E1%BA%BF%20To%C3%A1n`, `<progress class="dash-progress`} {
					if !strings.Contains(body, needle) {
						t.Errorf("dashboard.html thiếu thông tin bắt buộc %q", needle)
					}
				}
			}
			// Đảm bảo không có inline style hay onclick phá vỡ CSP chặt.
			if strings.Contains(body, " style=") || strings.Contains(body, " onclick=") {
				t.Errorf("template %s không được dùng inline style hoặc onclick (vi phạm CSP)", tc.page)
			}
		})
	}
}

func TestRequireAuthAndAdminMiddleware(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "mw.db")
	db, err := storage.OpenDB(ctx, config.Config{DBPath: dbPath})
	if err != nil {
		t.Fatalf("OpenDB() lỗi = %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	authSvc := auth.NewService(db, auth.Options{})
	t.Setenv("APP_ADMIN_USERNAME", "boss")
	t.Setenv("APP_ADMIN_PASSWORD", "BossPass123")
	admin, err := authSvc.CreateAdminFromEnv(ctx)
	if err != nil {
		t.Fatalf("CreateAdminFromEnv() lỗi = %v", err)
	}
	if _, err := authSvc.CreateUser(ctx, admin, "khoa", "KhoaPass123", model.RoleMember); err != nil {
		t.Fatalf("CreateUser() lỗi = %v", err)
	}

	adminTok, _, err := authSvc.Login(ctx, "127.0.0.1", "boss", "BossPass123")
	if err != nil {
		t.Fatalf("Login(boss) lỗi = %v", err)
	}
	memberTok, _, err := authSvc.Login(ctx, "127.0.0.1", "khoa", "KhoaPass123")
	if err != nil {
		t.Fatalf("Login(khoa) lỗi = %v", err)
	}

	renderErr := func(w http.ResponseWriter, _ *http.Request, status int, heading, msg, _ string) {
		http.Error(w, heading+": "+msg, status)
	}
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, ok := currentUser(r.Context())
		if !ok {
			http.Error(w, "missing user", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(u.Username))
	})

	protected := requireAuth(authSvc, requireAdmin(renderErr, okHandler))

	// 1. Chưa đăng nhập -> chuyển hướng 303 về /login
	rec1 := httptest.NewRecorder()
	protected.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/admin/users", nil))
	if rec1.Code != http.StatusSeeOther || rec1.Header().Get("Location") != "/login" {
		t.Errorf("chưa đăng nhập = (%d, %q); mong muốn (303, /login)", rec1.Code, rec1.Header().Get("Location"))
	}

	// 2. Member đăng nhập nhưng gọi trang admin -> 403 Forbidden
	req2 := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req2.AddCookie(authSvc.NewSessionCookie(memberTok))
	rec2 := httptest.NewRecorder()
	protected.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Errorf("member vào trang admin status = %d; mong muốn 403", rec2.Code)
	}

	// 3. Admin đăng nhập -> 200 OK
	req3 := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req3.AddCookie(authSvc.NewSessionCookie(adminTok))
	rec3 := httptest.NewRecorder()
	protected.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK || rec3.Body.String() != "boss" {
		t.Errorf("admin vào trang admin = (%d, %q); mong muốn (200, boss)", rec3.Code, rec3.Body.String())
	}
}

func TestCSRFProtection_BlocksCrossOriginPost(t *testing.T) {
	renderErr := func(w http.ResponseWriter, _ *http.Request, status int, heading, _, _ string) {
		http.Error(w, heading, status)
	}
	csrf := newCSRFProtection(renderErr)
	handler := csrf.Handler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	// POST chéo nguồn (cross-site) phải bị chặn 403
	crossReq := httptest.NewRequest(http.MethodPost, "http://example.com/tasks", nil)
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossReq.Header.Set("Origin", "https://evil.example")
	recCross := httptest.NewRecorder()
	handler.ServeHTTP(recCross, crossReq)
	if recCross.Code != http.StatusForbidden {
		t.Errorf("POST cross-site status = %d; mong muốn 403", recCross.Code)
	}

	// POST cùng nguồn (same-origin) được phép
	sameReq := httptest.NewRequest(http.MethodPost, "http://example.com/tasks", nil)
	sameReq.Header.Set("Sec-Fetch-Site", "same-origin")
	sameReq.Header.Set("Origin", "http://example.com")
	recSame := httptest.NewRecorder()
	handler.ServeHTTP(recSame, sameReq)
	if recSame.Code != http.StatusOK {
		t.Errorf("POST same-origin status = %d; mong muốn 200", recSame.Code)
	}
}
