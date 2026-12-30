package model

import (
	"archive/zip"
	"bytes"
	"fmt"
	"net/http"
	"path"
	"strings"
)

const (
	// MaxAttachmentSize là dung lượng tối đa cho mỗi tệp đính kèm (5 MiB).
	MaxAttachmentSize = 5 * 1024 * 1024

	// MaxAttachmentsPerTask là số lượng tệp đính kèm tối đa trên mỗi công việc.
	MaxAttachmentsPerTask = 5

	maxFilenameRunes = 150
)

var (
	pngMagic  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}
	jpegMagic = []byte{0xFF, 0xD8, 0xFF}
	pdfMagic  = []byte("%PDF-")
	ole2Magic = []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
)

// Attachment biểu diễn một tệp đính kèm thuộc về một công việc.
// Trường Data được gắn json:"-" để tránh vô tình ghi dữ liệu nhị phân ra JSON hoặc log.
type Attachment struct {
	ID          string `json:"id"`
	TaskID      string `json:"task_id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
	Data        []byte `json:"-"`
	UploadedBy  string `json:"uploaded_by"`
	CreatedAt   string `json:"created_at"`
}

// IsImage trả về true nếu tệp là ảnh PNG hoặc JPEG.
func (a Attachment) IsImage() bool {
	return a.ContentType == "image/png" || a.ContentType == "image/jpeg"
}

// IsPDF trả về true nếu tệp là tài liệu PDF.
func (a Attachment) IsPDF() bool {
	return a.ContentType == "application/pdf"
}

// IsInlinePreviewable trả về true cho ảnh (PNG/JPEG) và PDF (cho phép xem trực tiếp);
// Word và Excel trả về false (chỉ tải xuống).
func (a Attachment) IsInlinePreviewable() bool {
	return a.IsImage() || a.IsPDF()
}

// FileBadge trả về nhãn ngắn đại diện loại tệp để hiển thị trên thẻ đính kèm.
func (a Attachment) FileBadge() string {
	switch a.ContentType {
	case "image/png", "image/jpeg":
		return "IMG"
	case "application/pdf":
		return "PDF"
	case "application/msword", "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "DOC"
	case "application/vnd.ms-excel", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "XLS"
	default:
		return "FILE"
	}
}

// HumanSize định dạng dung lượng tệp sang chuỗi dễ đọc (B, KB, MB).
func (a Attachment) HumanSize() string {
	const (
		kb = 1024
		mb = 1024 * 1024
	)
	switch {
	case a.SizeBytes >= mb:
		return fmt.Sprintf("%.2f MB", float64(a.SizeBytes)/float64(mb))
	case a.SizeBytes >= kb:
		return fmt.Sprintf("%.1f KB", float64(a.SizeBytes)/float64(kb))
	default:
		return fmt.Sprintf("%d B", a.SizeBytes)
	}
}

// SanitizeFilename loại bỏ đường dẫn thư mục, ký tự điều khiển và ký tự đặc biệt dễ gây header injection.
func SanitizeFilename(raw string) string {
	s := strings.ReplaceAll(raw, "\\", "/")
	s = path.Base(s)
	if s == "." || s == ".." || s == "/" {
		return ""
	}

	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7F {
			continue
		}
		switch r {
		case '"', '\'', ';', '/', '\\', '<', '>', '|', '*', '?', ':':
			continue
		}
		b.WriteRune(r)
	}

	clean := strings.TrimSpace(b.String())
	clean = strings.TrimLeft(clean, ".")
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		return ""
	}

	runes := []rune(clean)
	if len(runes) > maxFilenameRunes {
		ext := path.Ext(clean)
		extRunes := []rune(ext)
		if len(extRunes) > 0 && len(extRunes) < maxFilenameRunes {
			baseLimit := maxFilenameRunes - len(extRunes)
			clean = string(runes[:baseLimit]) + ext
		} else {
			clean = string(runes[:maxFilenameRunes])
		}
	}
	return clean
}

// ValidateAttachment kiểm tra nghiêm ngặt tên tệp, dung lượng (1 byte .. 5 MiB),
// phần mở rộng và nội dung thực (magic bytes). Trả về tên đã chuẩn hóa và Content-Type chuẩn của máy chủ.
func ValidateAttachment(filename string, data []byte) (string, string, error) {
	cleanName := SanitizeFilename(filename)
	if cleanName == "" {
		return "", "", fmt.Errorf("%w: tên tệp đính kèm không hợp lệ", ErrInvalidInput)
	}

	if len(data) == 0 {
		return "", "", fmt.Errorf("%w: tệp %q không được rỗng", ErrInvalidInput, cleanName)
	}
	if len(data) > MaxAttachmentSize {
		return "", "", fmt.Errorf("%w: tệp %q vượt quá 5 MB", ErrFileTooLarge, cleanName)
	}

	ext := strings.ToLower(path.Ext(cleanName))
	switch ext {
	case ".png":
		if bytes.HasPrefix(data, pngMagic) && http.DetectContentType(data) == "image/png" {
			return cleanName, "image/png", nil
		}
	case ".jpg", ".jpeg":
		if bytes.HasPrefix(data, jpegMagic) && http.DetectContentType(data) == "image/jpeg" {
			return cleanName, "image/jpeg", nil
		}
	case ".pdf":
		if bytes.HasPrefix(data, pdfMagic) {
			return cleanName, "application/pdf", nil
		}
	case ".doc":
		if bytes.HasPrefix(data, ole2Magic) {
			return cleanName, "application/msword", nil
		}
	case ".xls":
		if bytes.HasPrefix(data, ole2Magic) {
			return cleanName, "application/vnd.ms-excel", nil
		}
	case ".docx":
		if isOOXMLPackage(data, "word/document.xml") {
			return cleanName, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", nil
		}
	case ".xlsx":
		if isOOXMLPackage(data, "xl/workbook.xml") {
			return cleanName, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", nil
		}
	}

	return "", "", fmt.Errorf("%w: tệp %q", ErrUnsupportedFileType, cleanName)
}

// isOOXMLPackage kiểm tra dữ liệu là gói ZIP hợp lệ chứa [Content_Types].xml và phần tử bắt buộc
// (chỉ đọc mục lục ZIP, không giải nén nội dung nên không bị tấn công zip bomb).
func isOOXMLPackage(data []byte, requiredEntry string) bool {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	var hasContentTypes, hasRequired bool
	for _, f := range zr.File {
		switch f.Name {
		case "[Content_Types].xml":
			hasContentTypes = true
		case requiredEntry:
			hasRequired = true
		}
		if hasContentTypes && hasRequired {
			return true
		}
	}
	return false
}
