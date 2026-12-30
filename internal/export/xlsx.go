package export

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"todo-app/internal/model"
)

const (
	XLSXContentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
)

var (
	headers = []string{
		"ID",
		"Date",
		"Người yêu cầu",
		"Phòng ban",
		"Module",
		"Summary",
		"Detail",
		"Status",
		"PIC",
		"Updated Date",
	}

	colLetters = []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J"}

	vnLocation = loadVietnamLocation()
)

func loadVietnamLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Ho_Chi_Minh")
	if err != nil {
		return time.FixedZone("Asia/Ho_Chi_Minh", 7*3600)
	}
	return loc
}

const contentTypesXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
  <Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
  <Default Extension="xml" ContentType="application/xml"/>
  <Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
  <Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>
</Types>`

const rootRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/>
</Relationships>`

const workbookXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <sheets>
    <sheet name="Tasks" sheetId="1" r:id="rId1"/>
  </sheets>
</workbook>`

const workbookRelsXML = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet1.xml"/>
</Relationships>`

// SanitizeXML10 lọc bỏ các ký tự điều khiển không hợp lệ trong chuẩn XML 1.0
// (0x00–0x08, 0x0B, 0x0C, 0x0E–0x1F, cũng như 0xFFFE, 0xFFFF và surrogate không hợp lệ)
// trước khi escape sang XML để file .xlsx không bao giờ bị hỏng khi mở bằng Excel.
func SanitizeXML10(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if isValidXML10Rune(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isValidXML10Rune(r rune) bool {
	return r == 0x09 ||
		r == 0x0A ||
		r == 0x0D ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// WriteXLSX tạo tệp Excel .xlsx hợp lệ chuẩn OOXML gồm 5 tệp XML trong gói ZIP
// và ghi trực tiếp vào w. Luôn kiểm tra lỗi khi đóng zip.Writer.
func WriteXLSX(w io.Writer, tasks []model.Task) error {
	zw := zip.NewWriter(w)

	staticParts := []struct {
		name    string
		content string
	}{
		{"[Content_Types].xml", contentTypesXML},
		{"_rels/.rels", rootRelsXML},
		{"xl/workbook.xml", workbookXML},
		{"xl/_rels/workbook.xml.rels", workbookRelsXML},
	}

	for _, part := range staticParts {
		if err := writeZipFile(zw, part.name, []byte(part.content)); err != nil {
			_ = zw.Close()
			return err
		}
	}

	sheetBytes, err := buildSheetXML(tasks)
	if err != nil {
		_ = zw.Close()
		return err
	}
	if err := writeZipFile(zw, "xl/worksheets/sheet1.xml", sheetBytes); err != nil {
		_ = zw.Close()
		return err
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("không thể hoàn tất đóng gói tệp ZIP .xlsx: %w", err)
	}
	return nil
}

func writeZipFile(zw *zip.Writer, name string, data []byte) error {
	fw, err := zw.Create(name)
	if err != nil {
		return fmt.Errorf("không thể tạo mục %q trong .xlsx: %w", name, err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("không thể ghi mục %q trong .xlsx: %w", name, err)
	}
	return nil
}

func buildSheetXML(tasks []model.Task) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`)
	buf.WriteString(`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)

	if err := writeRow(&buf, 1, headers); err != nil {
		return nil, err
	}

	for i, task := range tasks {
		rowValues := []string{
			task.ID,
			task.Date,
			task.Requester,
			task.Department,
			task.Module,
			task.Summary,
			task.Detail,
			string(task.Status),
			task.PIC,
			task.UpdatedDate,
		}
		if err := writeRow(&buf, i+2, rowValues); err != nil {
			return nil, err
		}
	}

	buf.WriteString(`</sheetData></worksheet>`)
	return buf.Bytes(), nil
}

func writeRow(buf *bytes.Buffer, rowNum int, values []string) error {
	buf.WriteString(`<row r="`)
	buf.WriteString(strconv.Itoa(rowNum))
	buf.WriteString(`">`)

	for i, raw := range values {
		clean := SanitizeXML10(raw)
		buf.WriteString(`<c r="`)
		buf.WriteString(colLetters[i])
		buf.WriteString(strconv.Itoa(rowNum))
		buf.WriteString(`" t="inlineStr"><is><t`)
		if strings.TrimSpace(clean) != clean {
			buf.WriteString(` xml:space="preserve"`)
		}
		buf.WriteString(`>`)
		if err := xml.EscapeText(buf, []byte(clean)); err != nil {
			return fmt.Errorf("không thể escape XML cho ô %s%d: %w", colLetters[i], rowNum, err)
		}
		buf.WriteString(`</t></is></c>`)
	}

	buf.WriteString(`</row>`)
	return nil
}

// Filename trả về tên file tải xuống chuẩn tasks_YYYYMMDD_HHMMSS.xlsx theo múi giờ Việt Nam.
func Filename(t time.Time) string {
	return fmt.Sprintf("tasks_%s.xlsx", t.In(vnLocation).Format("20060102_150405"))
}

// NewHTTPHandler tạo hàm xuất tệp .xlsx để gắn vào route GET /tasks/export của tầng web.
func NewHTTPHandler(now func() time.Time) func(w http.ResponseWriter, r *http.Request, tasks []model.Task) {
	if now == nil {
		now = time.Now
	}
	return func(w http.ResponseWriter, _ *http.Request, tasks []model.Task) {
		var buf bytes.Buffer
		if err := WriteXLSX(&buf, tasks); err != nil {
			http.Error(w, "Không thể tạo tệp Excel lúc này.", http.StatusInternalServerError)
			return
		}

		filename := Filename(now())
		w.Header().Set("Content-Type", XLSXContentType)
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
		w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
		w.WriteHeader(http.StatusOK)
		_, _ = buf.WriteTo(w)
	}
}
