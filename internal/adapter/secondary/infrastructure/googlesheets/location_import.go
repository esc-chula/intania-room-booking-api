package googlesheets

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
	"github.com/google/uuid"
	"google.golang.org/api/sheets/v4"
)

var (
	spreadsheetIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	digits               = regexp.MustCompile(`^[0-9]+$`)
	studentYear          = regexp.MustCompile(`^(?:ชั้นปีที่\s*)?([1-9][0-9]*)(?:\s*\([^()]+\))?$`)
	scheduleInNotes      = regexp.MustCompile(`(?i)\b[0-9]{1,2}[:.][0-9]{2}\b|\b[0-9]{1,2}/[0-9]{1,2}/[0-9]{2,4}\b|\bENG\s+[0-9]+/|\b(?:different|another|new) (?:room|date|time)\b|\breschedul|(?:เวลา|ห้อง|วัน)ใหม่|เปลี่ยน(?:เวลา|ห้อง|วัน)|ย้ายห้อง`)
	legacyWeekdays       = map[string]time.Weekday{
		"Sun": time.Sunday, "Mon": time.Monday, "Tue": time.Tuesday, "Wed": time.Wednesday,
		"Thu": time.Thursday, "Fri": time.Friday, "Sat": time.Saturday,
	}
)

type locationSource struct {
	spreadsheetID string
	gid           *int64
}

func parseLocationLink(link string) (locationSource, error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.Scheme != "https" || u.Host != "docs.google.com" || u.User != nil {
		return locationSource{}, errors.New("SHEET_URL must be an HTTPS Google Sheets link")
	}
	path, hasPrefix := strings.CutPrefix(u.Path, "/spreadsheets/d/")
	id, _, _ := strings.Cut(path, "/")
	if !hasPrefix || !spreadsheetIDPattern.MatchString(id) {
		return locationSource{}, errors.New("SHEET_URL must contain a spreadsheet ID after /spreadsheets/d/")
	}
	source := locationSource{spreadsheetID: id}
	fragment, err := url.ParseQuery(u.Fragment)
	if err != nil {
		return locationSource{}, errors.New("SHEET_URL has an invalid fragment")
	}
	for _, values := range [][]string{u.Query()["gid"], fragment["gid"]} {
		if len(values) == 0 {
			continue
		}
		gid, err := strconv.ParseInt(values[0], 10, 32)
		if len(values) != 1 || err != nil || !digits.MatchString(values[0]) || source.gid != nil && *source.gid != gid {
			return locationSource{}, errors.New("SHEET_URL must specify one unambiguous numeric gid")
		}
		source.gid = &gid
	}
	return source, nil
}

// ReadLocationTab reads a fresh, formatted snapshot with the same ADC and scope as the API reader.
func ReadLocationTab(ctx context.Context, link, studentSuffix string) (booking.LegacyLocationTab, error) {
	source, err := parseLocationLink(link)
	if err != nil {
		return booking.LegacyLocationTab{}, err
	}
	service, err := newReadOnlyService(ctx)
	if err != nil {
		return booking.LegacyLocationTab{}, errors.New("cannot initialize read-only Sheets client; check Application Default Credentials")
	}
	return readLocationTab(ctx, service, source, studentSuffix)
}

func readLocationTab(ctx context.Context, service *sheets.Service, source locationSource, studentSuffix string) (booking.LegacyLocationTab, error) {
	book, err := service.Spreadsheets.Get(source.spreadsheetID).Fields("sheets(properties(sheetId,title))").Context(ctx).Do()
	if err != nil {
		return booking.LegacyLocationTab{}, errors.New("cannot read spreadsheet tabs; check the link, Sheets API, and credentials")
	}
	if source.gid == nil && len(book.Sheets) != 1 {
		return booking.LegacyLocationTab{}, errors.New("use a link with the location tab's gid when the spreadsheet has multiple tabs")
	}
	for _, sheet := range book.Sheets {
		if sheet == nil {
			continue
		}
		tab := sheet.Properties
		if tab == nil || source.gid != nil && *source.gid != tab.SheetId {
			continue
		}
		a1 := "'" + strings.ReplaceAll(tab.Title, "'", "''") + "'!A:AJ"
		values, err := service.Spreadsheets.Values.Get(source.spreadsheetID, a1).
			ValueRenderOption("FORMATTED_VALUE").Context(ctx).Do()
		if err != nil {
			return booking.LegacyLocationTab{}, errors.New("cannot read location tab values; check the source and credentials")
		}
		return parseLocationRows(source.spreadsheetID, tab.SheetId, studentSuffix, values.Values)
	}
	return booking.LegacyLocationTab{}, errors.New("the linked tab was not found in the spreadsheet")
}

// Check every imported column against the location form layout before reading any records.
var locationHeaders = map[int]string{
	0: "รายการที่", 2: "ชื่อโครงการ", 3: "รหัสโครงการ", 4: "คำขึ้นต้น", 5: "ชื่อ - สกุล",
	7: "รหัสนิสิต", 8: "ชั้นปี", 9: "ภาค", 10: "กรูป", 11: "เบอร์โทรศัพท์", 12: "LineID",
	13: "สถานที่ใช้งาน", 14: "รูปแบบ", 15: "วันที่เริ่มใช้", 16: "วันที่สิ้นสุด", 17: "เวลาเริ่ม", 18: "เวลาสิ้นสุด",
	19: "วัตถุประสงค์การใช้งาน", 20: "อุปกรณ์ที่ใช้ภายในห้อง", 28: "หมายเหตุ", 29: "รายละเอียดอื่น ๆ",
	30: "สถานะเอกสาร", 34: "Timestamp", 35: "ตอบกลับที่ mail",
}

func parseLocationRows(spreadsheetID string, gid int64, studentSuffix string, rows [][]any) (booking.LegacyLocationTab, error) {
	header := -1
	for i, row := range rows {
		if strings.TrimSpace(cell(row, 0)) != locationHeaders[0] {
			continue
		}
		for col := 0; col <= 35; col++ {
			if expected, ok := locationHeaders[col]; ok && !strings.EqualFold(strings.TrimSpace(cell(row, col)), expected) {
				return booking.LegacyLocationTab{}, fmt.Errorf("location tab header on row %d does not match expected column %s", i+1, columnName(col))
			}
		}
		header = i
		break
	}
	if header < 0 {
		return booking.LegacyLocationTab{}, errors.New("location tab header was not found in columns A:AJ")
	}
	zone, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		return booking.LegacyLocationTab{}, errors.New("Asia/Bangkok time zone data is unavailable")
	}
	result := booking.LegacyLocationTab{}
	seen := make(map[string]int)
	for i, row := range rows[header+1:] {
		status := strings.TrimSpace(cell(row, 30))
		if status == legacyTimelineStatus || strings.EqualFold(status, "TIMELINE") {
			result.Timeline++
			continue
		}
		number := strings.TrimSpace(cell(row, 0))
		if number == "" && !containsBookingData(row) {
			continue
		}
		entry := booking.LegacyLocationRow{Number: header + i + 2}
		key := strings.TrimLeft(number, "0")
		if key == "" || !digits.MatchString(number) {
			entry.Problem = "missing or invalid request number (A)"
		} else {
			entry.Request.ID = uuid.NewSHA1(uuid.NameSpaceURL, fmt.Appendf(nil, "https://docs.google.com/spreadsheets/d/%s#gid=%d&location-request=%s", spreadsheetID, gid, key)).String()
			if earlier, exists := seen[key]; exists {
				entry.Problem = "duplicate request number (A)"
				result.Rows[earlier].Problem = entry.Problem
			} else {
				seen[key] = len(result.Rows)
				entry.Problem = parseLocationRow(&entry.Request, row, status, studentSuffix, zone)
			}
		}
		result.Rows = append(result.Rows, entry)
	}
	return result, nil
}

func columnName(index int) string {
	if index < 26 {
		return string(rune('A' + index))
	}
	return "A" + string(rune('A'+index-26))
}

func containsBookingData(row []any) bool {
	for _, col := range []int{13, 14, 15, 16, 17, 18, 19, 20, 28, 29, 30, 34, 35} {
		if legacyText(cell(row, col)) != "" {
			return true
		}
	}
	return false
}

func legacyText(value string) string {
	value = strings.TrimSpace(value)
	switch value {
	case "-", "–", "—", ".", "ไม่มี":
		return ""
	default:
		return value
	}
}

func parseLocationRow(r *booking.LegacyLocation, row []any, rawStatus, studentSuffix string, zone *time.Location) string {
	value := func(col int) string { return legacyText(cell(row, col)) }
	r.StudentID = value(7)
	if !digits.MatchString(r.StudentID) || !strings.HasSuffix(r.StudentID, studentSuffix) {
		return "missing or malformed student ID (H)"
	}
	year := studentYear.FindStringSubmatch(value(8))
	if year == nil {
		return "missing or invalid student year (I)"
	}
	n, err := strconv.ParseInt(year[1], 10, 32)
	if err != nil {
		return "invalid student year (I)"
	}
	r.Year = int(n)
	r.Email = value(35)
	if r.Email != "" {
		address, err := mail.ParseAddress(r.Email)
		if err != nil || address.Address != r.Email {
			return "malformed reply email (AJ)"
		}
	}
	if raw := strings.TrimSpace(cell(row, 34)); raw != "" {
		submitted, err := parseLegacyTime(raw, zone, "2/1/2006, 15:04:05", "2/1/2006 15:04:05", "2006-01-02 15:04:05", time.RFC3339)
		if err != nil {
			return "invalid submission timestamp (AI)"
		}
		r.SubmittedAt = &submitted
	}
	r.Room = value(13)
	if r.Room == "" || r.Room == "ระบุในข้อความ" {
		return "room must be specified in the room column (N)"
	}
	remark, details := value(28), value(29)
	if problem := parseSlots(r, value(14), value(15), value(16), value(17), value(18), remark, details, zone); problem != "" {
		return problem
	}
	r.Status = strings.ToUpper(status(rawStatus))
	r.ProjectName, r.ProjectCode, r.Title = value(2), value(3), value(4)
	r.FirstName, r.LastName, _ = strings.Cut(strings.Join(strings.Fields(value(5)), " "), " ")
	r.Department, r.Group, r.Phone, r.LineID = value(9), value(10), value(11), value(12)
	r.Purpose, r.Remark = value(19), strings.TrimSpace(remark+"\n"+details)
	r.Equipment = []string{}
	for _, item := range strings.FieldsFunc(value(20), func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if item = legacyText(item); item != "" {
			r.Equipment = append(r.Equipment, item)
		}
	}
	return ""
}

func parseLegacyTime(raw string, zone *time.Location, layouts ...string) (time.Time, error) {
	for _, layout := range layouts {
		if value, err := time.ParseInLocation(layout, raw, zone); err == nil && value.Year() > 0 {
			return value, nil
		}
	}
	return time.Time{}, errors.New("invalid date or time")
}

func parseSlots(r *booking.LegacyLocation, pattern, startDate, endDate, startTime, endTime, remark, details string, zone *time.Location) string {
	if scheduleInNotes.MatchString(remark) || scheduleInNotes.MatchString(details) {
		return "notes may override the room or schedule (AC/AD)"
	}
	start, startErr := parseLegacyTime(startDate, zone, "2/1/2006", "2006-01-02")
	end, endErr := parseLegacyTime(endDate, zone, "2/1/2006", "2006-01-02")
	if startErr != nil || endErr != nil || end.Before(start) {
		return "missing, invalid, or reversed reservation dates (P/Q)"
	}
	from, fromErr := time.Parse("15:04", startTime)
	to, toErr := time.Parse("15:04", endTime)
	if fromErr != nil || toErr != nil || !to.After(from) {
		return "missing, invalid, or reversed reservation times (R/S)"
	}
	var days map[time.Weekday]bool
	switch {
	case strings.HasSuffix(pattern, "/ Single Day"):
		if !start.Equal(end) {
			return "single-day booking has different start and end dates (O/P/Q)"
		}
		r.BookingType = "ONE_DAY"
	case strings.HasSuffix(pattern, "/ Multi Day"):
		r.BookingType = "CONTINUOUS_DAYS"
	case strings.Contains(pattern, "/ Weekly (") && strings.HasSuffix(pattern, ")"):
		_, weekdayList, _ := strings.Cut(pattern, "/ Weekly (")
		days = make(map[time.Weekday]bool)
		for name := range strings.SplitSeq(strings.TrimSuffix(weekdayList, ")"), ",") {
			weekday, ok := legacyWeekdays[strings.TrimSpace(name)]
			if !ok {
				return "invalid weekly booking weekdays (O)"
			}
			days[weekday] = true
		}
		r.BookingType = "WEEKLY"
	case strings.HasSuffix(pattern, "/ Other Patterns"):
		if !start.Equal(end) || details != "" || strings.Contains(pattern, "ระบุในข้อความ") || strings.Contains(pattern, "ไม่ต้องติ้ก") {
			return "custom booking needs a reviewed room and schedule (O/AD)"
		}
		r.BookingType = "CUSTOM"
	default:
		return "missing or unrecognized booking pattern (O)"
	}
	for day := start; !day.After(end); day = day.AddDate(0, 0, 1) {
		if days != nil && !days[day.Weekday()] {
			continue
		}
		r.Slots = append(r.Slots, booking.LegacySlot{
			Start: day.Add(time.Duration(from.Hour())*time.Hour + time.Duration(from.Minute())*time.Minute),
			End:   day.Add(time.Duration(to.Hour())*time.Hour + time.Duration(to.Minute())*time.Minute),
		})
	}
	if len(r.Slots) == 0 {
		return "weekly booking has no matching weekday in its date range (O/P/Q)"
	}
	return ""
}
