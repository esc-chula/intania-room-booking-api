package sheetbooking

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"

	domain "github.com/MadManJJ/room-reservation-api/internal/core/domain/sheetbooking"
	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"google.golang.org/api/googleapi"
)

type rows []domain.Booking

func (r rows) List(context.Context) ([]domain.Booking, error) { return []domain.Booking(r), nil }

type stubService struct {
	query domain.Query
	err   error
}

func (*stubService) ValidBuilding(string) bool { return true }
func (s *stubService) List(_ context.Context, query domain.Query) (domain.Page, error) {
	s.query = query
	return domain.Page{Items: []domain.Booking{}, Page: query.Page, PageSize: query.PageSize}, s.err
}
func (s *stubService) Calendar(context.Context, int, int, string) (domain.CalendarResult, error) {
	return domain.CalendarResult{Days: []domain.Day{}}, s.err
}
func (s *stubService) Weekly(context.Context, string, string, string) (domain.WeeklyResult, error) {
	return domain.WeeklyResult{Rooms: []domain.WeeklyRoom{}}, s.err
}

func TestFetchErrorLogsSafeCause(t *testing.T) {
	const secret = "query-secret"
	for _, tc := range []struct {
		name, path, category, errorType, causeType string
		err                                        error
		status                                     int
	}{
		{"dns", "/api/v1/admin/sheet-bookings", "dns", "*url.Error", "*net.DNSError", &url.Error{Op: "Get", URL: "https://sheets.googleapis.com/?token=" + secret, Err: &net.DNSError{Err: "lookup " + secret, Name: secret}}, 0},
		{"timeout", "/api/v1/admin/sheet-bookings/calendar?year=2026&month=11", "timeout", "*url.Error", "context.deadlineExceededError", &url.Error{Op: "Get", URL: "https://" + secret, Err: context.DeadlineExceeded}, 0},
		{"connection refused", "/api/v1/admin/sheet-bookings/weekly?start_date=2026-11-02", "connection_refused", "*url.Error", "syscall.Errno", &url.Error{Op: "Get", URL: "https://" + secret, Err: syscall.ECONNREFUSED}, 0},
		{"tls", "/api/v1/admin/sheet-bookings", "tls", "*url.Error", "x509.UnknownAuthorityError", &url.Error{Op: "Get", URL: "https://" + secret, Err: x509.UnknownAuthorityError{}}, 0},
		{"upstream HTTP", "/api/v1/admin/sheet-bookings", "upstream_http", "*googleapi.Error", "*googleapi.Error", &googleapi.Error{Code: 403, Message: secret}, 403},
		{"unknown", "/api/v1/admin/sheet-bookings", "unknown", "*errors.errorString", "*errors.errorString", errors.New(secret), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			h := New(&stubService{err: tc.err}, slog.New(slog.NewJSONHandler(&output, nil)))
			router := chi.NewRouter()
			router.Use(chimiddleware.RequestID)
			router.Get("/api/v1/admin/sheet-bookings", h.List)
			router.Get("/api/v1/admin/sheet-bookings/calendar", h.Calendar)
			router.Get("/api/v1/admin/sheet-bookings/weekly", h.Weekly)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if w.Code != http.StatusBadGateway || strings.TrimSpace(w.Body.String()) != `{"error":"failed to fetch sheet bookings"}` {
				t.Fatalf("response: %d %s", w.Code, w.Body.String())
			}
			if strings.Contains(output.String(), secret) || strings.Contains(w.Body.String(), secret) {
				t.Fatal("error details leaked into log or response")
			}
			var entry map[string]any
			if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
				t.Fatal(err)
			}
			if entry["failure_category"] != tc.category || entry["error_type"] != tc.errorType || entry["cause_type"] != tc.causeType || entry["request_id"] == "" {
				t.Fatalf("diagnostic fields: %v", entry)
			}
			if tc.status != 0 && entry["upstream_status"] != float64(tc.status) || tc.status == 0 && entry["upstream_status"] != nil {
				t.Fatalf("upstream status: %v", entry)
			}
		})
	}
}

func TestHandlerAcceptsServicePort(t *testing.T) {
	service := &stubService{}
	handler := New(service, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	response := httptest.NewRecorder()
	handler.List(response, httptest.NewRequest(http.MethodGet, "/api/v1/admin/sheet-bookings?building=ENG+100", nil))
	if response.Code != http.StatusOK || service.query.Building != "ENG 100" {
		t.Fatalf("status=%d query=%+v", response.Code, service.query)
	}
}

func TestHandlers(t *testing.T) {
	h := New(domain.New(rows{{ID: "1", Room: "ENG 100/A", StartDate: "16/7/2026", EndDate: "16/7/2026", StartTime: "09:00", EndTime: "10:00", Status: "approved"}}, map[string][]string{"ENG 100": {"A"}}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for _, tc := range []struct {
		path     string
		calendar bool
		want     int
	}{
		{"/api/v1/admin/sheet-bookings?page=bad", false, 400},
		{"/api/v1/admin/sheet-bookings?month=7", false, 400},
		{"/api/v1/admin/sheet-bookings?building=Other", false, 400},
		{"/api/v1/admin/sheet-bookings/calendar?year=2026&month=13", true, 400},
		{"/api/v1/admin/sheet-bookings/calendar?year=2026&month=7&building=ENG%20100", true, 200},
		{"/api/v1/admin/sheet-bookings?page=1&page_size=1", false, 200},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		if tc.calendar {
			h.Calendar(w, r)
		} else {
			h.List(w, r)
		}
		if w.Code != tc.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d", tc.path, w.Code)
		}
		if w.Code == 200 {
			var body map[string]any
			if e := json.Unmarshal(w.Body.Bytes(), &body); e != nil {
				t.Fatal(e)
			}
			if tc.calendar && body["days"] == nil || !tc.calendar && body["items"] == nil {
				t.Errorf("body: %v", body)
			}
		}
	}
}

func TestWeeklyHandler(t *testing.T) {
	h := New(domain.New(rows{{ID: "1", Title: "Event", Room: "ENG 100/A", StartDate: "2026-11-02", EndDate: "2026-11-02", StartTime: "09:00", EndTime: "10:00", Status: "approved"}}, map[string][]string{"ENG 100": {"A", "B"}}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"?start_date=2026-11-02&end_date=2026-11-02", 200},
		{"?start_date=2026-11-02", 200},
		{"", 200},
		{"?end_date=2026-11-02", 400},
		{"?start_date=2026-11-02&end_date=2026-11-09", 400},
		{"?start_date=2026-11-03&end_date=2026-11-02", 400},
		{"?start_date=wrong", 400},
		{"?building=unknown", 400},
	} {
		w := httptest.NewRecorder()
		h.Weekly(w, httptest.NewRequest(http.MethodGet, "/api/v1/admin/sheet-bookings/weekly"+tc.query, nil))
		if w.Code != tc.want {
			t.Errorf("%s: status %d", tc.query, w.Code)
		}
		if tc.query == "?start_date=2026-11-02&end_date=2026-11-02" {
			var result domain.WeeklyResult
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.StartDate != "2026-11-02" || len(result.Rooms) != 2 || len(result.Rooms[0].Bookings) != 1 || len(result.Rooms[1].Bookings) != 0 {
				t.Fatalf("response: %+v %v", result, err)
			}
		}
	}
}

func TestWeeklyHandlerResolvesLegacyRoomAliases(t *testing.T) {
	const date = "2026-11-02"
	bookings := rows{
		{ID: "1", Room: "ENG 100/Large Meeting Room", StartDate: date, EndDate: date, StartTime: "09:00", EndTime: "11:00", Status: "approved"},
		{ID: "2", Room: "ENG 100/Large meeting", StartDate: date, EndDate: date, StartTime: "10:00", EndTime: "12:00", Status: "pending"},
		{ID: "3", Room: "Large Meeting Room", StartDate: date, EndDate: date, StartTime: "10:00", EndTime: "12:00", Status: "approved"},
		{ID: "4", Room: " eng 100/โถงชั้น 1 ", StartDate: date, EndDate: date, StartTime: "09:00", EndTime: "11:00", Status: "approved"},
	}
	h := New(domain.New(bookings, map[string][]string{
		"ENG 100":    {"Large meeting"},
		"ลานกิจกรรม": {"โถงตึก 100 ชั้น 1"},
	}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for _, tc := range []struct {
		building, room string
		bookingIDs     []string
		conflict       bool
	}{
		{"ENG 100", "Large meeting", []string{"1", "2"}, true},
		{"ลานกิจกรรม", "โถงตึก 100 ชั้น 1", []string{"4"}, false},
	} {
		t.Run(tc.building, func(t *testing.T) {
			path := "/api/v1/admin/sheet-bookings/weekly?start_date=" + date + "&building=" + url.QueryEscape(tc.building)
			w := httptest.NewRecorder()
			h.Weekly(w, httptest.NewRequest(http.MethodGet, path, nil))
			var result domain.WeeklyResult
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK || len(result.Rooms) != 1 {
				t.Fatalf("response: %d %s (%v)", w.Code, w.Body.String(), err)
			}
			room := result.Rooms[0]
			if room.Building != tc.building || room.Name != tc.room || len(room.Bookings) != len(tc.bookingIDs) {
				t.Fatalf("room: %+v", room)
			}
			for i, booking := range room.Bookings {
				if booking.ID != tc.bookingIDs[i] || booking.HasConflict != tc.conflict {
					t.Errorf("booking %d: %+v, want ID %s and conflict %t", i, booking, tc.bookingIDs[i], tc.conflict)
				}
			}
		})
	}
}

func TestHandlersAcceptPlainRoomBuildings(t *testing.T) {
	h := New(domain.New(rows{}, map[string][]string{
		"ห้องพิเศษ + ห้องภาค": {"True Lab"},
		"ลานกิจกรรม":          {"ลานเกียร์"},
	}), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for _, building := range []string{"ห้องพิเศษ + ห้องภาค", "ลานกิจกรรม", "unknown"} {
		want := http.StatusOK
		if building == "unknown" {
			want = http.StatusBadRequest
		}
		for _, endpoint := range []struct {
			path string
			call func(http.ResponseWriter, *http.Request)
		}{
			{"/api/v1/admin/sheet-bookings?", h.List},
			{"/api/v1/admin/sheet-bookings/calendar?year=2026&month=11&", h.Calendar},
			{"/api/v1/admin/sheet-bookings/weekly?start_date=2026-11-02&", h.Weekly},
		} {
			path := endpoint.path + "building=" + url.QueryEscape(building)
			w := httptest.NewRecorder()
			endpoint.call(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != want {
				t.Errorf("%s: status %d, want %d", path, w.Code, want)
			}
		}
	}
}
