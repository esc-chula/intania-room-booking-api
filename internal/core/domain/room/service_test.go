package room

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

type fakeRepository struct {
	rooms     []Room
	hours     map[string]Hours
	intervals map[string][]Interval
	role      string
	filter    Filter
	scheduled bool
	err       error
}

func (f *fakeRepository) ListCatalog(_ context.Context, role string, filter Filter) ([]Room, error) {
	f.role, f.filter = role, filter
	return f.rooms, f.err
}

func (f *fakeRepository) ListHours(context.Context, string, []string, time.Time) (map[string]Hours, error) {
	f.scheduled = true
	return f.hours, nil
}

func (f *fakeRepository) ListIntervals(context.Context, []string, time.Time, time.Time) (map[string][]Interval, error) {
	return f.intervals, nil
}

func at(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func testService(t *testing.T, repo Repository) *service {
	// 00:30 on 2027-01-01 in Bangkok is still the previous date in UTC.
	now := at(t, "2026-12-31T17:30:00Z")
	return &service{repository: repo, now: func() time.Time { return now }}
}

func TestAvailability(t *testing.T) {
	window := func(open, close int) *Window {
		return &Window{Open: time.Duration(open) * time.Hour, Close: time.Duration(close) * time.Hour}
	}
	booking := func(start, end, status string) Interval {
		return Interval{StartAt: at(t, "2027-01-15T"+start+":00+07:00"), EndAt: at(t, "2027-01-15T"+end+":00+07:00"), Status: status}
	}
	// 2027-01-15 is a Friday, exactly 14 days after today.
	const friday, saturday = "2027-01-15", "2027-01-16"
	for _, tc := range []struct {
		name             string
		role             string
		date, start, end string
		hours            Hours
		bookings         []Interval
		status, reason   string
		opens, closes    string
	}{
		{name: "earliest date with weekday default", date: friday, start: "08:00", end: "20:00", status: StatusAvailable, opens: "08:00", closes: "20:00"},
		{name: "one day too soon", role: user.RoleUserA, date: "2027-01-14", start: "10:00", end: "11:00", status: StatusUnavailable, reason: ReasonAdvanceNotice, opens: "08:00", closes: "20:00"},
		{name: "too soon wins over closed", role: user.RoleUserA, date: "2027-01-14", start: "10:00", end: "11:00", hours: Hours{Closed: true}, status: StatusUnavailable, reason: ReasonAdvanceNotice},
		{name: "closed wins over hours and bookings", date: friday, start: "21:00", end: "22:00", hours: Hours{Closed: true, Override: window(8, 20)}, bookings: []Interval{booking("21:00", "22:00", "APPROVED")}, status: StatusUnavailable, reason: ReasonRoomClosed},
		{name: "starts before opening", date: friday, start: "07:59", end: "09:00", status: StatusUnavailable, reason: ReasonOutsideHours, opens: "08:00", closes: "20:00"},
		{name: "ends after weekend default", date: saturday, start: "15:00", end: "16:01", status: StatusUnavailable, reason: ReasonOutsideHours, opens: "08:00", closes: "16:00"},
		{name: "outside hours wins over booking", date: friday, start: "19:00", end: "21:00", bookings: []Interval{booking("19:00", "20:00", "APPROVED")}, status: StatusUnavailable, reason: ReasonOutsideHours, opens: "08:00", closes: "20:00"},
		{name: "regular hours replace default", date: friday, start: "15:00", end: "17:00", hours: Hours{Regular: window(16, 20)}, status: StatusUnavailable, reason: ReasonOutsideHours, opens: "16:00", closes: "20:00"},
		{name: "override replaces regular hours", date: friday, start: "10:00", end: "11:00", hours: Hours{Override: window(9, 12), Regular: window(16, 20)}, status: StatusAvailable, opens: "09:00", closes: "12:00"},
		{name: "USER_A closes by 20:00", role: user.RoleUserA, date: friday, start: "20:00", end: "21:00", hours: Hours{Override: window(8, 22)}, status: StatusUnavailable, reason: ReasonOutsideHours, opens: "08:00", closes: "20:00"},
		{name: "USER_A late override is closed", role: user.RoleUserA, date: friday, start: "20:00", end: "21:00", hours: Hours{Override: window(20, 22)}, status: StatusUnavailable, reason: ReasonRoomClosed},
		{name: "USER_B keeps late override", date: friday, start: "20:00", end: "21:00", hours: Hours{Override: window(8, 22)}, status: StatusAvailable, opens: "08:00", closes: "22:00"},
		{name: "approved overlap", date: friday, start: "10:00", end: "12:00", bookings: []Interval{booking("11:59", "13:00", "APPROVED")}, status: StatusBooked, reason: ReasonApprovedOverlap, opens: "08:00", closes: "20:00"},
		{name: "pending overlap stays selectable", date: friday, start: "10:00", end: "12:00", bookings: []Interval{booking("10:00", "12:00", "PENDING")}, status: StatusAvailable, opens: "08:00", closes: "20:00"},
		{name: "adjacent approved bookings", date: friday, start: "10:00", end: "12:00", bookings: []Interval{booking("09:00", "10:00", "APPROVED"), booking("12:00", "13:00", "APPROVED")}, status: StatusAvailable, opens: "08:00", closes: "20:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			role := tc.role
			if role == "" {
				role = user.RoleUserB
			}
			repo := &fakeRepository{rooms: []Room{{ID: "room"}}, hours: map[string]Hours{"room": tc.hours}, intervals: map[string][]Interval{"room": tc.bookings}}
			result, err := testService(t, repo).Search(context.Background(), role, Query{Range: &TimeRange{
				Start: at(t, tc.date+"T"+tc.start+":00+07:00"), End: at(t, tc.date+"T"+tc.end+":00+07:00")}})
			earliest := "2027-01-01"
			if role == user.RoleUserA {
				earliest = friday
			}
			if err != nil || result.EarliestBookingDate != earliest || len(result.Items) != 1 {
				t.Fatalf("search: %+v %v", result, err)
			}
			got := result.Items[0].Availability
			reason := ""
			if got.Reason != nil {
				reason = *got.Reason
			}
			if got.Date != tc.date || got.Status != tc.status || reason != tc.reason || len(got.Intervals) != len(tc.bookings) {
				t.Fatalf("availability: %+v reason=%q", got, reason)
			}
			for _, hour := range []struct {
				got  *time.Time
				want string
			}{{got.OpensAt, tc.opens}, {got.ClosesAt, tc.closes}} {
				if (hour.got == nil) != (hour.want == "") || hour.got != nil && hour.got.Format(time.RFC3339) != tc.date+"T"+hour.want+":00+07:00" {
					t.Fatalf("hours: opens=%v closes=%v", got.OpensAt, got.ClosesAt)
				}
			}
		})
	}
}

func TestIntervalsAreClippedToBangkokDate(t *testing.T) {
	repo := &fakeRepository{rooms: []Room{{ID: "room"}}, intervals: map[string][]Interval{"room": {
		{StartAt: at(t, "2027-01-14T10:00:00Z"), EndAt: at(t, "2027-01-16T10:00:00Z"), Status: "PENDING"},
	}}}
	result, err := testService(t, repo).Search(context.Background(), user.RoleUserB, Query{Range: &TimeRange{
		Start: at(t, "2027-01-15T03:00:00Z"), End: at(t, "2027-01-15T04:00:00Z")}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(result.Items[0].Availability.Intervals)
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"start_at":"2027-01-15T00:00:00+07:00","end_at":"2027-01-16T00:00:00+07:00","status":"PENDING"}]`; string(data) != want {
		t.Fatalf("intervals = %s, want %s", data, want)
	}
}

func TestSearchRange(t *testing.T) {
	for _, tc := range []struct {
		name, start, end string
		valid            bool
	}{
		{"one Bangkok date across UTC dates", "2027-01-14T18:00:00Z", "2027-01-15T10:00:00Z", true},
		{"until midnight", "2027-01-15T18:00:00+07:00", "2027-01-16T00:00:00+07:00", true},
		{"past midnight", "2027-01-15T18:00:00+07:00", "2027-01-16T00:01:00+07:00", false},
		{"same UTC date but two Bangkok dates", "2027-01-15T16:00:00Z", "2027-01-15T18:00:00Z", false},
		{"equal", "2027-01-15T18:00:00+07:00", "2027-01-15T18:00:00+07:00", false},
		{"reversed", "2027-01-15T18:00:00+07:00", "2027-01-15T17:00:00+07:00", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := testService(t, &fakeRepository{}).Search(context.Background(), user.RoleUserB, Query{Range: &TimeRange{Start: at(t, tc.start), End: at(t, tc.end)}})
			if tc.valid && err != nil || !tc.valid && !errors.Is(err, ErrInvalidRange) {
				t.Fatalf("error = %v, valid = %v", err, tc.valid)
			}
		})
	}
}

func TestCatalogWithoutRange(t *testing.T) {
	for role, want := range map[string]string{
		user.RoleUserA: user.RoleUserA, user.RoleUserB: user.RoleUserB, user.RoleOS: user.RoleUserB, user.RoleAdmin: user.RoleUserB, "UNKNOWN": user.RoleUserA,
	} {
		repo := &fakeRepository{rooms: []Room{{ID: "room"}}}
		result, err := testService(t, repo).Search(context.Background(), role, Query{Filter: Filter{MinCapacity: 30}})
		if err != nil || repo.role != want || repo.filter.MinCapacity != 30 || repo.scheduled || len(result.Items) != 1 || result.Items[0].Availability != nil {
			t.Errorf("%s: role=%s result=%+v err=%v", role, repo.role, result, err)
		}
	}
	empty, err := testService(t, &fakeRepository{}).Search(context.Background(), user.RoleUserA, Query{})
	if data, _ := json.Marshal(empty); err != nil || string(data) != `{"earliest_booking_date":"2027-01-15","items":[]}` {
		t.Fatalf("empty result = %s, %v", data, err)
	}
	failure := errors.New("database unavailable")
	if _, err := testService(t, &fakeRepository{err: failure}).Search(context.Background(), user.RoleUserA, Query{}); !errors.Is(err, failure) {
		t.Fatalf("repository error = %v", err)
	}
}

func TestAdvanceNoticeByRole(t *testing.T) {
	for _, role := range []string{user.RoleUserA, user.RoleUserB, user.RoleOS, user.RoleAdmin} {
		for _, date := range []string{"2027-01-01", "2027-01-14", "2027-01-15"} {
			t.Run(role+"/"+date, func(t *testing.T) {
				repo := &fakeRepository{rooms: []Room{{ID: "room"}}}
				result, err := testService(t, repo).Search(context.Background(), role, Query{Range: &TimeRange{
					Start: at(t, date+"T10:00:00+07:00"), End: at(t, date+"T11:00:00+07:00"),
				}})
				if err != nil {
					t.Fatal(err)
				}
				earliest, status := "2027-01-01", StatusAvailable
				if role == user.RoleUserA {
					earliest = "2027-01-15"
					if date < earliest {
						status = StatusUnavailable
					}
				}
				got := result.Items[0].Availability
				if result.EarliestBookingDate != earliest || got.Status != status {
					t.Fatalf("earliest=%s availability=%+v", result.EarliestBookingDate, got)
				}
				if status == StatusUnavailable && (got.Reason == nil || *got.Reason != ReasonAdvanceNotice) {
					t.Fatalf("reason=%v", got.Reason)
				}
			})
		}
	}
}
