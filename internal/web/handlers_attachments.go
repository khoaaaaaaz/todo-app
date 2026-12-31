package web

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"todo-app/internal/model"
)

const (
	multipartMemoryLimit = 8 << 20 // 8 MiB trong RAM, phần dư xả ra file tạm và tự dọn ngay sau request
	attachmentIOTimeout  = 2 * time.Minute
)

type taskSubmission struct {
	Task      model.Task
	Uploads   []model.Attachment
	RemoveIDs []string
	Version   string
}

func taskFromValues(get func(string) string) model.Task {
	return model.Task{
		Date:       strings.TrimSpace(get("date")),
		Requester:  strings.TrimSpace(get("requester")),
		Department: strings.TrimSpace(get("department")),
		Module:     strings.TrimSpace(get("module")),
		Summary:    strings.TrimSpace(get("summary")),
		Detail:     get("detail"),
		Status:     model.Status(strings.TrimSpace(get("status"))),
		PIC:        strings.TrimSpace(get("pic")),
	}
}

func isFormSubmissionError(err error) (int, bool) {
	switch {
	case errors.Is(err, model.ErrFileTooLarge):
		return http.StatusRequestEntityTooLarge, true
	case errors.Is(err, model.ErrInvalidInput),
		errors.Is(err, model.ErrLimit),
		errors.Is(err, model.ErrUnsupportedFileType),
		errors.Is(err, model.ErrTooManyAttachments):
		return http.StatusBadRequest, true
	default:
		return 0, false
	}
}

func readMultipartAttachments(headers []*multipart.FileHeader) ([]model.Attachment, error) {
	if len(headers) > model.MaxAttachmentsPerTask {
		return nil, model.ErrTooManyAttachments
	}
	uploads := make([]model.Attachment, 0, len(headers))
	for _, fh := range headers {
		if fh == nil || (fh.Filename == "" && fh.Size == 0) {
			continue
		}
		if fh.Size > model.MaxAttachmentSize {
			return nil, fmt.Errorf("%w: tệp %q vượt quá 5 MB", model.ErrFileTooLarge, model.SanitizeFilename(fh.Filename))
		}
		f, err := fh.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: không thể đọc tệp %q", model.ErrInvalidInput, model.SanitizeFilename(fh.Filename))
		}
		data, readErr := io.ReadAll(io.LimitReader(f, model.MaxAttachmentSize+1))
		_ = f.Close()
		if readErr != nil {
			return nil, fmt.Errorf("%w: lỗi khi đọc tệp %q", model.ErrInvalidInput, model.SanitizeFilename(fh.Filename))
		}
		if len(data) > model.MaxAttachmentSize {
			return nil, fmt.Errorf("%w: tệp %q vượt quá 5 MB", model.ErrFileTooLarge, model.SanitizeFilename(fh.Filename))
		}
		uploads = append(uploads, model.Attachment{
			Filename: fh.Filename,
			Data:     data,
		})
	}
	return uploads, nil
}

// parseTaskSubmission hỗ trợ cả multipart/form-data (kèm nhiều tệp đính kèm) lẫn application/x-www-form-urlencoded.
// Trả về (sub, fileErr, handled): nếu handled == true thì response lỗi (400/413) đã được ghi xong.
func (s *Server) parseTaskSubmission(w http.ResponseWriter, r *http.Request, backURL string) (taskSubmission, error, bool) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		// Nới ReadTimeout/WriteTimeout riêng cho upload nhiều tệp lớn lên Turso.
		rc := http.NewResponseController(w)
		deadline := time.Now().Add(attachmentIOTimeout)
		_ = rc.SetReadDeadline(deadline)
		_ = rc.SetWriteDeadline(deadline)

		if err := r.ParseMultipartForm(multipartMemoryLimit); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				s.renderError(w, r, http.StatusRequestEntityTooLarge, "Dữ liệu quá lớn (413)", "Tổng dung lượng tải lên vượt quá giới hạn cho phép (tối đa 5 tệp × 5 MB).", backURL)
				return taskSubmission{}, nil, true
			}
			s.renderError(w, r, http.StatusBadRequest, "Yêu cầu không hợp lệ", "Không thể đọc dữ liệu biểu mẫu đính kèm.", backURL)
			return taskSubmission{}, nil, true
		}
		if r.MultipartForm != nil {
			defer func() {
				_ = r.MultipartForm.RemoveAll()
			}()
		}

		sub := taskSubmission{
			Task:    taskFromValues(r.FormValue),
			Version: strings.TrimSpace(r.FormValue("version")),
		}
		var fileErr error
		if r.MultipartForm != nil {
			sub.RemoveIDs = append([]string(nil), r.MultipartForm.Value["remove_attachment"]...)
			sub.Uploads, fileErr = readMultipartAttachments(r.MultipartForm.File["attachments"])
		}
		return sub, fileErr, false
	}

	if !s.parseForm(w, r, backURL) {
		return taskSubmission{}, nil, true
	}
	sub := taskSubmission{
		Task:      taskFromValues(r.PostFormValue),
		Version:   strings.TrimSpace(r.PostFormValue("version")),
		RemoveIDs: append([]string(nil), r.PostForm["remove_attachment"]...),
	}
	return sub, nil, false
}

func (s *Server) handleGetAttachment(w http.ResponseWriter, r *http.Request) {
	actor, _ := currentUser(r.Context())
	id := r.PathValue("id")

	// Nới WriteTimeout riêng cho tải tệp lớn (tới 5 MiB).
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(attachmentIOTimeout))

	att, err := s.tasks.GetAttachment(r.Context(), actor, id)
	if err != nil {
		s.renderServiceError(w, r, err, "/tasks")
		return
	}

	disposition := "attachment"
	if r.URL.Query().Get("download") != "1" && att.IsInlinePreviewable() {
		disposition = "inline"
	}

	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", att.ContentType)
	w.Header().Set("Content-Disposition", formatContentDisposition(disposition, att.Filename))
	w.Header().Set("Content-Length", strconv.Itoa(len(att.Data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(att.Data)
}

func formatContentDisposition(disposition, filename string) string {
	clean := model.SanitizeFilename(filename)
	if clean == "" {
		clean = "attachment"
	}
	var ascii strings.Builder
	for _, r := range clean {
		if r >= 0x20 && r <= 0x7E && r != '"' && r != '\\' && r != ';' {
			ascii.WriteRune(r)
		} else {
			ascii.WriteByte('_')
		}
	}
	fallback := ascii.String()
	if strings.Trim(fallback, "_") == "" {
		fallback = "attachment"
	}
	return fmt.Sprintf(`%s; filename="%s"; filename*=UTF-8''%s`, disposition, fallback, url.PathEscape(clean))
}
