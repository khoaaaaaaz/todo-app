package export

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"todo-app/internal/model"
)

type parsedWorksheet struct {
	Rows []parsedRow `xml:"sheetData>row"`
}

type parsedRow struct {
	Num   int          `xml:"r,attr"`
	Cells []parsedCell `xml:"c"`
}

type parsedCell struct {
	Ref  string `xml:"r,attr"`
	Type string `xml:"t,attr"`
	Text string `xml:"is>t"`
}

func TestWriteXLSX_ValidOOXMLVietnameseXMLSpecialAndControlChars(t *testing.T) {
	tasks := []model.Task{
		{
			ID:          "2026.12.30.002",
			Date:        "2026-12-30",
			Requester:   "Nguyễn Thị Hằng & Cộng sự",
			Department:  "Phòng Kế Toán <Tài Chính>",
			Module:      "Quản Lý & Báo Cáo <VIP>",
			Summary:     "  Khoảng trắng đầu cuối & =SUM(A1:A9)  ",
			Detail:      "Dòng 1\nDòng 2\tTab\x00Null\x07Bell\x0BVert\x0CForm\x1FUnit > OK",
			Status:      model.StatusInProgress,
			PIC:         "Nguyễn Văn Khoa",
			UpdatedDate: "2026-12-30",
		},
		{
			ID:          "2026.12.30.001",
			Date:        "2026-12-30",
			Requester:   "Trần Văn An",
			Department:  "Phòng Nhân Sự",
			Module:      "Auth",
			Summary:     "Kiểm tra tiếng Việt có dấu: ăâđêôơư",
			Detail:      "",
			Status:      model.StatusDone,
			PIC:         "Lan",
			UpdatedDate: "2026-12-30",
		},
	}

	var buf bytes.Buffer
	if err := WriteXLSX(&buf, tasks); err != nil {
		t.Fatalf("WriteXLSX() lỗi = %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader() lỗi = %v", err)
	}

	wantFiles := map[string]bool{
		"[Content_Types].xml":        false,
		"_rels/.rels":                false,
		"xl/workbook.xml":            false,
		"xl/_rels/workbook.xml.rels": false,
		"xl/worksheets/sheet1.xml":   false,
	}

	var sheetRaw string
	for _, f := range zr.File {
		if _, ok := wantFiles[f.Name]; ok {
			wantFiles[f.Name] = true
		}

		rc, err := f.Open()
		if err != nil {
			t.Fatalf("mở file %q trong zip lỗi = %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("đọc file %q trong zip lỗi = %v", f.Name, err)
		}

		// Kiểm tra mọi file XML trong gói ZIP đều parse được chuẩn XML 1.0 (không hỏng XML).
		var anyNode any
		if err := xml.Unmarshal(data, &anyNode); err != nil {
			t.Fatalf("file %q chứa XML không hợp lệ: %v\ncontent=%s", f.Name, err, string(data))
		}

		if f.Name == "xl/worksheets/sheet1.xml" {
			sheetRaw = string(data)
		}
	}

	for name, found := range wantFiles {
		if !found {
			t.Errorf("thiếu file OOXML bắt buộc %q trong gói ZIP", name)
		}
	}

	// Kiểm tra xml:space="preserve" xuất hiện ở ô có khoảng trắng đầu/cuối.
	if !strings.Contains(sheetRaw, `<t xml:space="preserve">  Khoảng trắng đầu cuối`) {
		t.Errorf("thiếu thuộc tính xml:space=\"preserve\" cho ô có khoảng trắng đầu/cuối: %s", sheetRaw)
	}

	// Giải mã sheet1.xml để kiểm tra chính xác tọa độ ô, 10 tiêu đề cột theo đúng thứ tự và dữ liệu.
	var ws parsedWorksheet
	if err := xml.Unmarshal([]byte(sheetRaw), &ws); err != nil {
		t.Fatalf("parse sheet1.xml lỗi = %v", err)
	}
	if len(ws.Rows) != 3 {
		t.Fatalf("số dòng trong sheet = %d; mong muốn 3 (1 header + 2 task)", len(ws.Rows))
	}

	wantHeaders := []string{"ID", "Date", "Người yêu cầu", "Phòng ban", "Module", "Summary", "Detail", "Status", "PIC", "Updated Date"}
	wantRefs := []string{"A1", "B1", "C1", "D1", "E1", "F1", "G1", "H1", "I1", "J1"}
	if len(ws.Rows[0].Cells) != len(wantHeaders) {
		t.Fatalf("số cột header = %d; mong muốn %d", len(ws.Rows[0].Cells), len(wantHeaders))
	}
	for i, wantH := range wantHeaders {
		c := ws.Rows[0].Cells[i]
		if c.Ref != wantRefs[i] || c.Type != "inlineStr" || c.Text != wantH {
			t.Errorf("header cột %d = (%s, %s, %q); mong muốn (%s, inlineStr, %q)", i, c.Ref, c.Type, c.Text, wantRefs[i], wantH)
		}
	}

	// Dòng 2 (task đầu tiên): kiểm tra tiếng Việt, Requester/Department cạnh Date, ký tự XML (&, <, >) và ký tự điều khiển đã bị lọc sạch.
	r2 := ws.Rows[1]
	if r2.Cells[0].Ref != "A2" || r2.Cells[0].Text != "2026.12.30.002" {
		t.Errorf("ô A2 = (%s, %q)", r2.Cells[0].Ref, r2.Cells[0].Text)
	}
	if r2.Cells[2].Ref != "C2" || r2.Cells[2].Text != "Nguyễn Thị Hằng & Cộng sự" {
		t.Errorf("ô C2 = (%s, %q)", r2.Cells[2].Ref, r2.Cells[2].Text)
	}
	if r2.Cells[3].Ref != "D2" || r2.Cells[3].Text != "Phòng Kế Toán <Tài Chính>" {
		t.Errorf("ô D2 = (%s, %q)", r2.Cells[3].Ref, r2.Cells[3].Text)
	}
	if r2.Cells[4].Ref != "E2" || r2.Cells[4].Text != "Quản Lý & Báo Cáo <VIP>" {
		t.Errorf("ô E2 = (%s, %q)", r2.Cells[4].Ref, r2.Cells[4].Text)
	}
	if r2.Cells[5].Ref != "F2" || r2.Cells[5].Text != "  Khoảng trắng đầu cuối & =SUM(A1:A9)  " {
		t.Errorf("ô F2 = (%s, %q)", r2.Cells[5].Ref, r2.Cells[5].Text)
	}
	wantCleanDetail := "Dòng 1\nDòng 2\tTabNullBellVertFormUnit > OK"
	if r2.Cells[6].Ref != "G2" || r2.Cells[6].Text != wantCleanDetail {
		t.Errorf("ô G2 = (%s, %q); mong muốn %q", r2.Cells[6].Ref, r2.Cells[6].Text, wantCleanDetail)
	}
	if r2.Cells[8].Ref != "I2" || r2.Cells[8].Text != "Nguyễn Văn Khoa" {
		t.Errorf("ô I2 = (%s, %q)", r2.Cells[8].Ref, r2.Cells[8].Text)
	}
	if r2.Cells[9].Ref != "J2" || r2.Cells[9].Text != "2026-12-30" {
		t.Errorf("ô J2 = (%s, %q)", r2.Cells[9].Ref, r2.Cells[9].Text)
	}
}

func TestSanitizeXML10(t *testing.T) {
	in := "A\x00\x01\x08\t\n\x0B\x0C\r\x0E\x1FB\uFFFE\uFFFFC"
	want := "A\t\n\rBC"
	if got := SanitizeXML10(in); got != want {
		t.Errorf("SanitizeXML10() = %q; mong muốn %q", got, want)
	}
}

type failingWriter struct{}

func (failingWriter) Write(_ []byte) (int, error) {
	return 0, errors.New("disk full")
}

func TestWriteXLSX_WriterErrorPropagated(t *testing.T) {
	if err := WriteXLSX(failingWriter{}, nil); err == nil {
		t.Fatal("WriteXLSX() phải trả lỗi khi io.Writer thất bại")
	}
}

func TestWriteXLSX_EmptyListHeaderOnly(t *testing.T) {
	var buf bytes.Buffer
	if err := WriteXLSX(&buf, nil); err != nil {
		t.Fatalf("WriteXLSX(nil) lỗi = %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("zip.NewReader() lỗi = %v", err)
	}
	if len(zr.File) != 5 {
		t.Fatalf("số file trong .xlsx rỗng = %d; mong muốn 5", len(zr.File))
	}

	for _, f := range zr.File {
		if f.Name != "xl/worksheets/sheet1.xml" {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("mở sheet1.xml lỗi = %v", err)
		}
		raw, _ := io.ReadAll(rc)
		_ = rc.Close()

		var ws parsedWorksheet
		if err := xml.Unmarshal(raw, &ws); err != nil {
			t.Fatalf("parse sheet1.xml lỗi = %v", err)
		}
		if len(ws.Rows) != 1 || len(ws.Rows[0].Cells) != 10 {
			t.Errorf("sheet rỗng phải có đúng 1 dòng tiêu đề 10 cột, nhận %d dòng (%d cột)", len(ws.Rows), len(ws.Rows[0].Cells))
		}
	}
}

func TestNewHTTPHandler_HeadersAndVietnamFilename(t *testing.T) {
	// 2026-12-30 18:05:09 UTC -> 2026-12-31 01:05:09 giờ Việt Nam (UTC+7)
	fixedNow := func() time.Time {
		return time.Date(2026, 12, 30, 18, 5, 9, 0, time.UTC)
	}

	handler := NewHTTPHandler(fixedNow)
	req := httptest.NewRequest(http.MethodGet, "/tasks/export", nil)
	rec := httptest.NewRecorder()

	handler(rec, req, []model.Task{
		{ID: "2026.12.31.001", Date: "2026-12-31", Summary: "Test", Status: model.StatusNew, UpdatedDate: "2026-12-31"},
	})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; mong muốn 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != XLSXContentType {
		t.Errorf("Content-Type = %q; mong muốn %q", got, XLSXContentType)
	}
	wantDisp := `attachment; filename="tasks_20261231_010509.xlsx"`
	if got := rec.Header().Get("Content-Disposition"); got != wantDisp {
		t.Errorf("Content-Disposition = %q; mong muốn %q", got, wantDisp)
	}
	if _, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len())); err != nil {
		t.Errorf("body HTTP không phải tệp ZIP .xlsx hợp lệ: %v", err)
	}
}
