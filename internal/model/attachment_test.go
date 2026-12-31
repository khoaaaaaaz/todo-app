package model

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func buildTestZIP(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zw.Create(%q) lỗi = %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("w.Write(%q) lỗi = %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zw.Close() lỗi = %v", err)
	}
	return buf.Bytes()
}

func samplePNG() []byte {
	// Header PNG 8 byte + IHDR tối thiểu đủ để http.DetectContentType nhận diện image/png.
	return append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'}, make([]byte, 24)...)
}

func sampleJPEG() []byte {
	return append([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}, make([]byte, 20)...)
}

func samplePDF() []byte {
	return []byte("%PDF-1.7\n1 0 obj\n<<>>\nendobj\n%%EOF\n")
}

func sampleOLE2() []byte {
	return append([]byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, make([]byte, 32)...)
}

func TestValidateAttachment_ValidFormatsAndExactLimit(t *testing.T) {
	docxBytes := buildTestZIP(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   "<w:document/>",
	})
	xlsxBytes := buildTestZIP(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"xl/workbook.xml":     "<workbook/>",
	})
	exact5MiBPDF := make([]byte, MaxAttachmentSize)
	copy(exact5MiBPDF, "%PDF-1.4\n")

	tests := []struct {
		name       string
		filename   string
		data       []byte
		wantName   string
		wantMIME   string
		wantInline bool
		wantBadge  string
	}{
		{
			name:       "PNG hợp lệ",
			filename:   "ảnh chụp màn hình.PNG",
			data:       samplePNG(),
			wantName:   "ảnh chụp màn hình.PNG",
			wantMIME:   "image/png",
			wantInline: true,
			wantBadge:  "IMG",
		},
		{
			name:       "JPG hợp lệ",
			filename:   "photo.jpg",
			data:       sampleJPEG(),
			wantName:   "photo.jpg",
			wantMIME:   "image/jpeg",
			wantInline: true,
			wantBadge:  "IMG",
		},
		{
			name:       "JPEG hợp lệ",
			filename:   "C:\\Users\\khoa\\hinh.jpeg",
			data:       sampleJPEG(),
			wantName:   "hinh.jpeg",
			wantMIME:   "image/jpeg",
			wantInline: true,
			wantBadge:  "IMG",
		},
		{
			name:       "PDF hợp lệ",
			filename:   "báo cáo tháng 12.pdf",
			data:       samplePDF(),
			wantName:   "báo cáo tháng 12.pdf",
			wantMIME:   "application/pdf",
			wantInline: true,
			wantBadge:  "PDF",
		},
		{
			name:       "PDF đúng giới hạn 5 MiB",
			filename:   "exact_5mb.pdf",
			data:       exact5MiBPDF,
			wantName:   "exact_5mb.pdf",
			wantMIME:   "application/pdf",
			wantInline: true,
			wantBadge:  "PDF",
		},
		{
			name:       "DOC (OLE2) hợp lệ - chỉ tải xuống",
			filename:   "hop_dong.doc",
			data:       sampleOLE2(),
			wantName:   "hop_dong.doc",
			wantMIME:   "application/msword",
			wantInline: false,
			wantBadge:  "DOC",
		},
		{
			name:       "XLS (OLE2) hợp lệ - chỉ tải xuống",
			filename:   "bang_luong.xls",
			data:       sampleOLE2(),
			wantName:   "bang_luong.xls",
			wantMIME:   "application/vnd.ms-excel",
			wantInline: false,
			wantBadge:  "XLS",
		},
		{
			name:       "DOCX (OOXML ZIP) hợp lệ - chỉ tải xuống",
			filename:   "de_xuat.docx",
			data:       docxBytes,
			wantName:   "de_xuat.docx",
			wantMIME:   "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
			wantInline: false,
			wantBadge:  "DOC",
		},
		{
			name:       "XLSX (OOXML ZIP) hợp lệ - chỉ tải xuống",
			filename:   "ke_hoach.xlsx",
			data:       xlsxBytes,
			wantName:   "ke_hoach.xlsx",
			wantMIME:   "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
			wantInline: false,
			wantBadge:  "XLS",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotName, gotMIME, err := ValidateAttachment(tc.filename, tc.data)
			if err != nil {
				t.Fatalf("ValidateAttachment(%q) lỗi = %v", tc.filename, err)
			}
			if gotName != tc.wantName {
				t.Errorf("cleanName = %q; mong muốn %q", gotName, tc.wantName)
			}
			if gotMIME != tc.wantMIME {
				t.Errorf("contentType = %q; mong muốn %q", gotMIME, tc.wantMIME)
			}
			att := Attachment{ContentType: gotMIME, SizeBytes: int64(len(tc.data))}
			if att.IsInlinePreviewable() != tc.wantInline {
				t.Errorf("IsInlinePreviewable() = %v; mong muốn %v", att.IsInlinePreviewable(), tc.wantInline)
			}
			if att.FileBadge() != tc.wantBadge {
				t.Errorf("FileBadge() = %q; mong muốn %q", att.FileBadge(), tc.wantBadge)
			}
		})
	}
}

func TestValidateAttachment_RejectsSpoofedOversizedAndDisallowed(t *testing.T) {
	htmlPayload := []byte("<!DOCTYPE html><script>alert('xss')</script>")
	exePayload := []byte("MZ\x90\x00\x03\x00\x00\x00fake-exe-binary")
	plainZip := buildTestZIP(t, map[string]string{"evil.exe": "binary"})
	docxZip := buildTestZIP(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   "<w:document/>",
	})
	xlsxZip := buildTestZIP(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"xl/workbook.xml":     "<workbook/>",
	})
	over5MiBPDF := make([]byte, MaxAttachmentSize+1)
	copy(over5MiBPDF, "%PDF-1.4\n")

	tests := []struct {
		name      string
		filename  string
		data      []byte
		wantErrIs error
	}{
		{name: "tên tệp rỗng", filename: "   ", data: samplePDF(), wantErrIs: ErrInvalidInput},
		{name: "tên tệp chỉ có dấu chấm", filename: "...", data: samplePDF(), wantErrIs: ErrInvalidInput},
		{name: "tệp rỗng 0 byte", filename: "empty.pdf", data: nil, wantErrIs: ErrInvalidInput},
		{name: "vượt 5 MiB + 1 byte", filename: "huge.pdf", data: over5MiBPDF, wantErrIs: ErrFileTooLarge},
		{name: "HTML giả mạo đuôi .png", filename: "fake.png", data: htmlPayload, wantErrIs: ErrUnsupportedFileType},
		{name: "HTML giả mạo đuôi .jpg", filename: "fake.jpg", data: htmlPayload, wantErrIs: ErrUnsupportedFileType},
		{name: "EXE giả mạo đuôi .pdf", filename: "virus.pdf", data: exePayload, wantErrIs: ErrUnsupportedFileType},
		{name: "EXE giả mạo đuôi .doc", filename: "virus.doc", data: exePayload, wantErrIs: ErrUnsupportedFileType},
		{name: "ZIP thường giả mạo .docx", filename: "fake.docx", data: plainZip, wantErrIs: ErrUnsupportedFileType},
		{name: "ZIP thường giả mạo .xlsx", filename: "fake.xlsx", data: plainZip, wantErrIs: ErrUnsupportedFileType},
		{name: "DOCX đổi đuôi sang .xlsx phải bị chặn", filename: "mismatch.xlsx", data: docxZip, wantErrIs: ErrUnsupportedFileType},
		{name: "XLSX đổi đuôi sang .docx phải bị chặn", filename: "mismatch.docx", data: xlsxZip, wantErrIs: ErrUnsupportedFileType},
		{name: "cấm SVG", filename: "vector.svg", data: []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), wantErrIs: ErrUnsupportedFileType},
		{name: "cấm HTML", filename: "page.html", data: htmlPayload, wantErrIs: ErrUnsupportedFileType},
		{name: "cấm JS", filename: "app.js", data: []byte("alert(1)"), wantErrIs: ErrUnsupportedFileType},
		{name: "cấm EXE", filename: "run.exe", data: exePayload, wantErrIs: ErrUnsupportedFileType},
		{name: "cấm SH", filename: "run.sh", data: []byte("#!/bin/sh\nrm -rf /"), wantErrIs: ErrUnsupportedFileType},
		{name: "không có phần mở rộng", filename: "README", data: samplePDF(), wantErrIs: ErrUnsupportedFileType},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := ValidateAttachment(tc.filename, tc.data)
			if !errors.Is(err, tc.wantErrIs) {
				t.Errorf("ValidateAttachment(%q) lỗi = %v; mong muốn %v", tc.filename, err, tc.wantErrIs)
			}
		})
	}
}

func TestSanitizeFilename(t *testing.T) {
	longBase := strings.Repeat("a", 200) + ".pdf"
	gotLong := SanitizeFilename(longBase)
	if len([]rune(gotLong)) != maxFilenameRunes || !strings.HasSuffix(gotLong, ".pdf") {
		t.Errorf("SanitizeFilename(long) = %q (len=%d)", gotLong, len([]rune(gotLong)))
	}

	tests := []struct {
		in   string
		want string
	}{
		{in: `C:\Users\Admin\Báo cáo.pdf`, want: "Báo cáo.pdf"},
		{in: "../../etc/passwd.pdf", want: "passwd.pdf"},
		{in: "evil\"\r\n;name.png", want: "evilname.png"},
		{in: "...hidden.jpg", want: "hidden.jpg"},
		{in: "..", want: ""},
		{in: "/", want: ""},
	}
	for _, tc := range tests {
		if got := SanitizeFilename(tc.in); got != tc.want {
			t.Errorf("SanitizeFilename(%q) = %q; mong muốn %q", tc.in, got, tc.want)
		}
	}
}

func TestAttachment_HelpersAndJSONOmitsBinaryData(t *testing.T) {
	att := Attachment{
		ID:          "att-1",
		TaskID:      "2026.12.30.001",
		Filename:    "report.pdf",
		ContentType: "application/pdf",
		SizeBytes:   2 * 1024 * 1024,
		Data:        samplePDF(),
	}
	if got := att.HumanSize(); got != "2.00 MB" {
		t.Errorf("HumanSize(2MB) = %q", got)
	}
	if got := (Attachment{SizeBytes: 1536}).HumanSize(); got != "1.5 KB" {
		t.Errorf("HumanSize(1.5KB) = %q", got)
	}
	if got := (Attachment{SizeBytes: 512}).HumanSize(); got != "512 B" {
		t.Errorf("HumanSize(512B) = %q", got)
	}
	if got := (Attachment{ContentType: "application/octet-stream"}).FileBadge(); got != "FILE" {
		t.Errorf("FileBadge(unknown) = %q", got)
	}

	rawJSON, err := json.Marshal(att)
	if err != nil {
		t.Fatalf("json.Marshal() lỗi = %v", err)
	}
	if strings.Contains(string(rawJSON), "%PDF-") || strings.Contains(string(rawJSON), `"Data"`) {
		t.Errorf("JSON không được chứa nội dung nhị phân Data: %s", string(rawJSON))
	}
}
