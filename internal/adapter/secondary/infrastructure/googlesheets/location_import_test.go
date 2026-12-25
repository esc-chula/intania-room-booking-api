package googlesheets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/api/option"
	"google.golang.org/api/sheets/v4"
)

func locationTestHeader() []any {
	const header = "รายการที่|ประเภท|ชื่อโครงการ|รหัสโครงการ|คำขึ้นต้น|ชื่อ - สกุล|ชื่อเล่น|รหัสนิสิต|ชั้นปี|ภาค|กรูป|เบอร์โทรศัพท์|LineID|สถานที่ใช้งาน|รูปแบบ|วันที่เริ่มใช้|วันที่สิ้นสุด|เวลาเริ่ม|เวลาสิ้นสุด|วัตถุประสงค์การใช้งาน|อุปกรณ์ที่ใช้ภายในห้อง||||||||หมายเหตุ|รายละเอียดอื่น ๆ|สถานะเอกสาร|ผู้รับผิดชอบ|เอกสาร|หมายเหตุ (ฝ่ายสถานที่กวศ. 69)|Timestamp|ตอบกลับที่ mail"
	var cells []any
	for name := range strings.SplitSeq(header, "|") {
		cells = append(cells, name)
	}
	return cells
}

func locationTestRow(number string) []any {
	row := make([]any, 36)
	for i := range row {
		row[i] = ""
	}
	row[0], row[2], row[3], row[4], row[5] = number, "Project A", "P1", "Ms.", "Sample Test Person"
	row[7], row[8], row[9], row[10], row[11], row[12] = "6800000121", "ชั้นปีที่ 2 (รุ่น 109)", "Computer", "A", "012-345-6789", "-"
	row[13], row[14] = "ENG 100/Large Meeting Room", "ภายใน 1 วัน / Single Day"
	row[15], row[16], row[17], row[18] = "2/11/2026", "2/11/2026", "8:00", "10:00"
	row[19], row[20], row[28], row[30] = "Practice", "Speakers, Screen\nMicrophone", "Please open the doors", "อนุมัติแล้ว"
	row[34], row[35] = "31/10/2026, 8:23:40", "contact@example.com"
	return row
}

var locationTestRunAt = time.Date(2026, 11, 5, 17, 30, 0, 0, time.UTC)

func TestParseLocationRows(t *testing.T) {
	single := locationTestRow("001")
	single[29] = "Use the side entrance"
	multi := locationTestRow("2")
	multi[14], multi[16], multi[30] = "ต่อเนื่องหลายวัน / Multi Day", "4/11/2026", "ยกเลิกเอกสาร"
	weekly := locationTestRow("3")
	weekly[14], weekly[16], weekly[30] = "ประจำสัปดาห์ (จันทร์, พุธ) / Weekly (Mon, Wed)", "9/11/2026", "ส่งเอกสารแล้ว"
	custom := locationTestRow("4")
	custom[4], custom[5], custom[9], custom[10], custom[11], custom[34], custom[35] = "", "-", "", "", "", "", "-"
	custom[14], custom[30] = "การใช้งานรูปแบบอื่น / Other Patterns", ""
	timeline := locationTestRow("5")
	timeline[30] = "ลง TIMELINE แล้ว"
	rows := [][]any{{""}, locationTestHeader(), {"", "", "Legend"}, single, multi, weekly, custom, timeline}
	tab, err := parseLocationRows("sheet-id", 0, "21", rows, locationTestRunAt)
	if err != nil || tab.Timeline != 1 || len(tab.Rows) != 4 {
		t.Fatalf("unexpected parse result: %+v, %v", tab, err)
	}
	if got := tab.Rows[2].EndDate.Format("2006-01-02 -0700"); got != "2026-11-09 +0700" {
		t.Fatalf("weekly row end date = %s", got)
	}
	for i, want := range []struct {
		kind, status string
		days         []string
	}{
		{"ONE_DAY", "APPROVED", []string{"2026-11-02"}},
		{"CONTINUOUS_DAYS", "CANCELLED", []string{"2026-11-02", "2026-11-03", "2026-11-04"}},
		{"WEEKLY", "PENDING", []string{"2026-11-02", "2026-11-04", "2026-11-09"}},
		{"CUSTOM", "PENDING", []string{"2026-11-02"}},
	} {
		entry := tab.Rows[i]
		r := entry.Request
		if entry.Problem != "" || entry.Number != i+4 || r.BookingType != want.kind || r.Status != want.status {
			t.Fatalf("row %d: %+v", i, entry)
		}
		var days []string
		for _, slot := range r.Slots {
			days = append(days, slot.Start.Format("2006-01-02"))
			if !strings.HasSuffix(slot.Start.Format(time.RFC3339), "T08:00:00+07:00") || slot.End.Sub(slot.Start) != 2*time.Hour {
				t.Errorf("wrong Bangkok interval: %+v", slot)
			}
		}
		if !reflect.DeepEqual(days, want.days) {
			t.Errorf("days = %v, want %v", days, want.days)
		}
	}
	r := tab.Rows[0].Request
	if r.ProjectName != "Project A" || r.ProjectCode != "P1" || r.Title != "Ms." || r.FirstName != "Sample" || r.LastName != "Test Person" ||
		r.StudentID != "6800000121" || r.Year != 2 || r.Department != "Computer" || r.Group != "A" || r.Phone != "012-345-6789" ||
		r.Email != "contact@example.com" || r.LineID != "" || r.Room != "ENG 100/Large Meeting Room" || r.Purpose != "Practice" ||
		r.Remark != "Please open the doors" || r.OccurrenceRemark != "Use the side entrance" ||
		!reflect.DeepEqual(r.Equipment, []string{"Speakers", "Screen", "Microphone"}) ||
		r.SubmittedAt == nil || r.SubmittedAt.Format(time.RFC3339) != "2026-10-31T08:23:40+07:00" {
		t.Fatalf("wrong column mapping: %+v", r)
	}
	if r := tab.Rows[3].Request; r.Email != "" || r.FirstName != "" || r.LastName != "" || r.SubmittedAt != nil {
		t.Fatalf("blank contacts and timestamp: %+v", r)
	}
	single[0] = "1"
	again, _ := parseLocationRows("sheet-id", 0, "21", [][]any{locationTestHeader(), single}, locationTestRunAt)
	otherTab, _ := parseLocationRows("sheet-id", 52, "21", [][]any{locationTestHeader(), single}, locationTestRunAt)
	if again.Rows[0].Request.ID != r.ID || otherTab.Rows[0].Request.ID == r.ID {
		t.Fatal("source IDs must be stable by request number and scoped to the tab")
	}
}

func TestParseOpenEndedWeeklyRows(t *testing.T) {
	for _, tc := range []struct {
		name, start, end, submitted, wantDate, wantProblem string
	}{
		{name: "explicit start", start: "2/11/2026", submitted: "31/10/2026, 08:23:40", wantDate: "2026-11-02"},
		{name: "submitted at Bangkok date", submitted: "2026-11-01T17:00:00Z", wantDate: "2026-11-02"},
		{name: "run date fallback", wantDate: "2026-11-06"},
		{name: "invalid start", start: "31/2/2026", wantProblem: "reservation dates"},
		{name: "invalid end", end: "later", wantProblem: "reservation dates"},
		{name: "invalid timestamp", submitted: "yesterday", wantProblem: "submission timestamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := locationTestRow("42")
			row[14], row[15], row[16], row[34] = "ประจำสัปดาห์ / Weekly (Mon, Fri)", tc.start, tc.end, tc.submitted
			tab, err := parseLocationRows("sheet-id", 0, "21", [][]any{locationTestHeader(), row}, locationTestRunAt)
			if err != nil || len(tab.Rows) != 1 {
				t.Fatalf("unexpected tab: %+v, %v", tab, err)
			}
			entry := tab.Rows[0]
			if tc.wantProblem != "" {
				if !strings.Contains(entry.Problem, tc.wantProblem) || entry.Request.WeeklyRule != nil {
					t.Fatalf("unexpected invalid row: %+v", entry)
				}
				return
			}
			rule := entry.Request.WeeklyRule
			if entry.Problem != "" || !entry.EndDate.IsZero() || entry.Request.BookingType != "WEEKLY" || len(entry.Request.Slots) != 0 || rule == nil {
				t.Fatalf("unexpected weekly row: %+v", entry)
			}
			if rule.StartDate.Format("2006-01-02 -0700") != tc.wantDate+" +0700" || !reflect.DeepEqual(rule.Weekdays, []int16{1, 5}) ||
				rule.StartTime != 8*time.Hour || rule.EndTime != 10*time.Hour {
				t.Fatalf("unexpected rule: %+v", rule)
			}
		})
	}
}

func TestLocationRowsForReview(t *testing.T) {
	for _, tc := range []struct {
		name, value, reason string
		column              int
	}{
		{"missing number", "", "request number", 0},
		{"malformed student", "not a student", "student ID", 7},
		{"missing year", "-", "student year", 8},
		{"missing room", "ระบุในข้อความ", "room must be specified", 13},
		{"ambiguous custom", "ระบุในข้อความการใช้งานรูปแบบอื่น / Other Patterns", "custom booking", 14},
		{"weekly no matching days", "ประจำสัปดาห์ / Weekly (Tue)", "no matching weekday", 14},
		{"invalid date", "31/2/2026", "reservation dates", 15},
		{"single-day missing start", "", "reservation dates", 15},
		{"single-day missing end", "", "reservation dates", 16},
		{"reversed time", "07:00", "reservation times", 18},
		{"note overrides", "Please start at 09:30", "notes may override", 28},
		{"invalid timestamp", "yesterday", "submission timestamp", 34},
		{"malformed contact email", "someone@example.com,other@example.com", "reply email", 35},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := locationTestRow("42")
			row[tc.column] = tc.value
			result, err := parseLocationRows("sheet-id", 0, "21", [][]any{locationTestHeader(), row}, locationTestRunAt)
			if err != nil || len(result.Rows) != 1 || !strings.Contains(result.Rows[0].Problem, tc.reason) {
				t.Fatalf("unexpected result: %+v, %v", result, err)
			}
		})
	}
	duplicate, err := parseLocationRows("sheet-id", 0, "21", [][]any{locationTestHeader(), locationTestRow("3"), locationTestRow("03")}, locationTestRunAt)
	if err != nil || len(duplicate.Rows) != 2 || duplicate.Rows[0].Problem != "duplicate request number (A)" || duplicate.Rows[1].Problem != duplicate.Rows[0].Problem {
		t.Fatalf("duplicate could be imported: %+v, %v", duplicate, err)
	}
	badHeader := locationTestHeader()
	badHeader[35] = "Unknown"
	if _, err := parseLocationRows("sheet-id", 0, "21", [][]any{badHeader, locationTestRow("1")}, locationTestRunAt); err == nil || !strings.Contains(err.Error(), "column AJ") {
		t.Fatalf("a changed column must fail validation: %v", err)
	}
}

func TestReadLocationTabUsesSelectedTab(t *testing.T) {
	ctx := context.Background()
	var valueCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v4/spreadsheets/example-id":
			_, _ = w.Write([]byte(`{"sheets":[{"properties":{"title":"Different tab","sheetId":1}},{"properties":{"title":"Bookings","sheetId":42}},{"properties":{"title":"Location's rows!Spring","sheetId":0}}]}`))
		case "/v4/spreadsheets/example-id/values/'Bookings'!A:AJ", "/v4/spreadsheets/example-id/values/'Location''s rows!Spring'!A:AJ":
			valueCalls.Add(1)
			if r.Method != "GET" || r.URL.Query().Get("valueRenderOption") != "FORMATTED_VALUE" {
				t.Errorf("unexpected values request: %s %s", r.Method, r.URL)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"values": [][]any{locationTestHeader(), locationTestRow("23")}})
		default:
			t.Errorf("unexpected request path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	service, err := sheets.NewService(ctx, option.WithEndpoint(server.URL+"/"), option.WithoutAuthentication())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ sheetRange, previousID string }{
		{"Bookings!A9:AM", "57bd6f4c-5479-5647-a8c2-cb524e1e0d4c"},
		{"'Location''s rows!Spring'!A9:AM", "34483d2a-d72a-57e6-b18a-169274e07dc5"},
	} {
		source, err := parseLocationSource("example-id", tc.sheetRange)
		if err != nil {
			t.Fatal(err)
		}
		tab, err := readLocationTab(ctx, service, source, "21", locationTestRunAt)
		if err != nil || len(tab.Rows) != 1 || tab.Rows[0].Problem != "" || tab.Rows[0].Number != 2 || tab.Rows[0].Request.ID != tc.previousID {
			t.Fatalf("wrong rows or changed import identity for %s: %+v, %v", tc.sheetRange, tab, err)
		}
	}
	source, err := parseLocationSource("example-id", "Missing!A9:AM")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readLocationTab(ctx, service, source, "21", locationTestRunAt); err == nil || !strings.Contains(err.Error(), "tab in GOOGLE_SHEET_RANGE was not found") {
		t.Fatalf("unknown tab should fail before reading values, got %v", err)
	}
	if got := valueCalls.Load(); got != 2 {
		t.Fatalf("expected two fresh value reads, got %d", got)
	}
}

func TestLocationSourceRejectsInvalidSettings(t *testing.T) {
	for _, tc := range []struct{ id, sheetRange, setting string }{
		{"", "Bookings!A9:AM", "GOOGLE_SPREADSHEET_ID"},
		{"https://docs.google.com/spreadsheets/d/example-id/edit", "Bookings!A9:AM", "GOOGLE_SPREADSHEET_ID"},
		{"example-id", "", "GOOGLE_SHEET_RANGE"},
		{"example-id", "A9:AM", "GOOGLE_SHEET_RANGE"},
		{"example-id", "!A9:AM", "GOOGLE_SHEET_RANGE"},
		{"example-id", "Bookings!", "GOOGLE_SHEET_RANGE"},
		{"example-id", "'Bookings!A9:AM", "GOOGLE_SHEET_RANGE"},
		{"example-id", "'Location's rows'!A9:AM", "GOOGLE_SHEET_RANGE"},
	} {
		if _, err := parseLocationSource(tc.id, tc.sheetRange); err == nil || !strings.Contains(err.Error(), tc.setting) {
			t.Errorf("invalid source (%q, %q): expected error for %s, got %v", tc.id, tc.sheetRange, tc.setting, err)
		}
	}
}
