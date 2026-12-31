package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"todo-app/internal/model"
)

//go:embed templates/*.html
var templatesFS embed.FS

//go:embed static/*
var staticFS embed.FS

var templatePages = []string{
	"login.html",
	"tasks_list.html",
	"task_detail.html",
	"task_form.html",
	"task_delete.html",
	"change_password.html",
	"users.html",
	"dashboard.html",
	"error.html",
}

type pageBase struct {
	Title     string
	ActiveNav string
	User      model.User
	HasUser   bool
	Compact   bool
	Flash     string
	Error     string
}

type loginPageData struct {
	pageBase
	Username string
}

type tasksListPageData struct {
	pageBase
	Tasks            []model.Task
	AttachmentCounts map[string]int
	Filter           model.Filter
	Statuses         []model.Status
	ExportURL        string
}

type taskDetailPageData struct {
	pageBase
	Task        model.Task
	Attachments []model.Attachment
}

type taskFormPageData struct {
	pageBase
	Task        model.Task
	Attachments []model.Attachment
	Statuses    []model.Status
	IsEdit      bool
}

type usersPageData struct {
	pageBase
	Users []model.User
	Roles []model.Role
}

type dashboardPageData struct {
	pageBase
	Stats    model.DashboardStats
	Statuses []model.Status
}

type errorPageData struct {
	pageBase
	StatusCode int
	Heading    string
	Message    string
	BackURL    string
}

type templateRenderer struct {
	pages         map[string]*template.Template
	staticVersion string
	logger        *slog.Logger
}

// computeStaticVersion tạo mã băm ngắn (8 ký tự hex) từ toàn bộ nội dung static/* nhúng trong binary
// để trình duyệt cache CSS/JS dài hạn và tự động làm mới ngay khi deploy phiên bản mới.
func computeStaticVersion() string {
	entries, err := fs.ReadDir(staticFS, "static")
	if err != nil {
		return ""
	}
	h := sha256.New()
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := fs.ReadFile(staticFS, "static/"+entry.Name())
		if err != nil {
			continue
		}
		h.Write([]byte(entry.Name()))
		h.Write([]byte{0})
		h.Write(data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:8]
}

func newTemplateRenderer(logger *slog.Logger) (*templateRenderer, error) {
	staticVer := computeStaticVersion()
	funcs := template.FuncMap{
		"assetURL": func(path string) string {
			if staticVer == "" {
				return path
			}
			return path + "?v=" + staticVer
		},
		"truncateRunes":  truncateRunes,
		"initial":        initial,
		"statusClass":    statusClass,
		"attIconClass":   attIconClass,
		"taskFilterURL":  taskFilterURL,
		"formatPct":      formatPct,
		"canAdd":         model.CanAdd,
		"canModify":      model.CanModify,
		"canManageUsers": model.CanManageUsers,
	}

	pages := make(map[string]*template.Template, len(templatePages))
	for _, page := range templatePages {
		tmpl, err := template.New("layout").Funcs(funcs).ParseFS(templatesFS, "templates/layout.html", "templates/"+page)
		if err != nil {
			return nil, fmt.Errorf("không thể nạp template %q: %w", page, err)
		}
		pages[page] = tmpl
	}

	return &templateRenderer{
		pages:         pages,
		staticVersion: staticVer,
		logger:        logger,
	}, nil
}

// render kết xuất HTML vào bộ đệm trước để tránh gửi nửa trang HTML lỗi khi template gặp sự cố.
func (tr *templateRenderer) render(w http.ResponseWriter, statusCode int, page string, data any) {
	tmpl, ok := tr.pages[page]
	if !ok {
		http.Error(w, "Lỗi hệ thống: không tìm thấy giao diện", http.StatusInternalServerError)
		return
	}

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "layout", data); err != nil {
		if tr.logger != nil {
			tr.logger.Error("lỗi kết xuất template", "page", page, "error", err)
		}
		http.Error(w, "Lỗi hệ thống khi hiển thị trang", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(statusCode)
	_, _ = buf.WriteTo(w)
}

// truncateRunes cắt chuỗi theo số ký tự Unicode (rune), không làm hỏng ký tự tiếng Việt có dấu.
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}

// initial trả về ký tự (rune) đầu tiên của chuỗi để hiển thị avatar; chuỗi rỗng trả "?".
func initial(s string) string {
	for _, r := range strings.TrimSpace(s) {
		return string(r)
	}
	return "?"
}

func taskFilterURL(module string, status any) string {
	v := url.Values{}
	if m := strings.TrimSpace(module); m != "" {
		v.Set("module", m)
	}
	if s := strings.TrimSpace(fmt.Sprint(status)); s != "" {
		v.Set("status", s)
	}
	if encoded := v.Encode(); encoded != "" {
		return "/tasks?" + strings.ReplaceAll(encoded, "+", "%20")
	}
	return "/tasks"
}

func formatPct(v float64) string {
	if v <= 0 {
		return "0%"
	}
	if v == float64(int(v)) {
		return fmt.Sprintf("%.0f%%", v)
	}
	return fmt.Sprintf("%.1f%%", v)
}

func attIconClass(badge string) string {
	switch badge {
	case "PDF":
		return "att-icon-pdf"
	case "DOC":
		return "att-icon-doc"
	case "XLS":
		return "att-icon-xls"
	case "IMG":
		return "att-icon-img"
	default:
		return "att-icon-file"
	}
}

func statusClass(st model.Status) string {
	switch st {
	case model.StatusNew:
		return "status-new"
	case model.StatusInProgress:
		return "status-in-progress"
	case model.StatusWaiting:
		return "status-waiting"
	case model.StatusPending:
		return "status-pending"
	case model.StatusDone:
		return "status-done"
	case model.StatusCancel:
		return "status-cancel"
	default:
		return ""
	}
}
