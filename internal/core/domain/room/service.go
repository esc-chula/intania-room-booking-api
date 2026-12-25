package room

import (
	"context"
	"errors"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
)

var ErrInvalidRange = errors.New("time range must be increasing and within one Bangkok date")

var bangkok = time.FixedZone("ICT", 7*60*60)

type service struct {
	repository Repository
	now        func() time.Time
}

var _ Service = (*service)(nil)

func New(repository Repository) Service {
	return &service{repository: repository, now: time.Now}
}

func (s *service) Search(ctx context.Context, role string, query Query) (Result, error) {
	role = catalogRole(role)
	earliest := startOfDay(s.now())
	if role == user.RoleUserA {
		earliest = earliest.AddDate(0, 0, advanceNoticeDays)
	}
	result := Result{EarliestBookingDate: earliest.Format(time.DateOnly)}
	var day time.Time
	if query.Range != nil {
		day = startOfDay(query.Range.Start)
		if !query.Range.Start.Before(query.Range.End) || query.Range.End.After(day.AddDate(0, 0, 1)) {
			return Result{}, ErrInvalidRange
		}
	}
	rooms, err := s.repository.ListCatalog(ctx, role, query.Filter)
	if err != nil {
		return Result{}, err
	}
	result.Items = make([]Room, 0, len(rooms))
	result.Items = append(result.Items, rooms...)
	if query.Range == nil || len(rooms) == 0 {
		return result, nil
	}
	ids := make([]string, len(rooms))
	for i, room := range rooms {
		ids[i] = room.ID
	}
	hours, err := s.repository.ListHours(ctx, role, ids, day)
	if err != nil {
		return Result{}, err
	}
	intervals, err := s.repository.ListIntervals(ctx, ids, day, day.AddDate(0, 0, 1))
	if err != nil {
		return Result{}, err
	}
	for i := range result.Items {
		id := result.Items[i].ID
		result.Items[i].Availability = availability(role, *query.Range, day, earliest, hours[id], intervals[id])
	}
	return result, nil
}

// catalogRole lets OS and ADMIN preview the USER_B catalog. Unknown roles get the smaller one.
func catalogRole(role string) string {
	switch role {
	case user.RoleUserB, user.RoleOS, user.RoleAdmin:
		return user.RoleUserB
	default:
		return user.RoleUserA
	}
}

func availability(role string, search TimeRange, day, earliest time.Time, hours Hours, bookings []Interval) *Availability {
	result := &Availability{Date: day.Format(time.DateOnly), Status: StatusAvailable, Intervals: make([]Interval, 0, len(bookings))}
	nextDay := day.AddDate(0, 0, 1)
	booked := false
	for _, booking := range bookings {
		if booking.Status == bookingStatusApproved && booking.StartAt.Before(search.End) && booking.EndAt.After(search.Start) {
			booked = true
		}
		if booking.StartAt.Before(day) {
			booking.StartAt = day
		}
		if booking.EndAt.After(nextDay) {
			booking.EndAt = nextDay
		}
		booking.StartAt, booking.EndAt = booking.StartAt.In(bangkok), booking.EndAt.In(bangkok)
		result.Intervals = append(result.Intervals, booking)
	}
	window, open := openWindow(role, day, hours)
	opensAt, closesAt := day.Add(window.Open), day.Add(window.Close)
	if open {
		result.OpensAt, result.ClosesAt = &opensAt, &closesAt
	}
	reason := ""
	switch {
	case day.Before(earliest):
		result.Status, reason = StatusUnavailable, ReasonAdvanceNotice
	case !open:
		result.Status, reason = StatusUnavailable, ReasonRoomClosed
	case search.Start.Before(opensAt) || search.End.After(closesAt):
		result.Status, reason = StatusUnavailable, ReasonOutsideHours
	case booked:
		result.Status, reason = StatusBooked, ReasonApprovedOverlap
	}
	if reason != "" {
		result.Reason = &reason
	}
	return result
}

// openWindow uses the date override first, then the role's weekday hours, then the defaults.
func openWindow(role string, day time.Time, hours Hours) (Window, bool) {
	if hours.Closed {
		return Window{}, false
	}
	window := Window{Open: 8 * time.Hour, Close: 20 * time.Hour}
	if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		window.Close = 16 * time.Hour
	}
	if hours.Override != nil {
		window = *hours.Override
	} else if hours.Regular != nil {
		window = *hours.Regular
	}
	if role == user.RoleUserA {
		window.Close = min(window.Close, userALatestClosingTime)
	}
	return window, window.Open < window.Close
}

func startOfDay(t time.Time) time.Time {
	year, month, day := t.In(bangkok).Date()
	return time.Date(year, month, day, 0, 0, 0, 0, bangkok)
}
