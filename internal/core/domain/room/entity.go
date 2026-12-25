package room

import "time"

const (
	StatusAvailable   = "AVAILABLE"
	StatusBooked      = "BOOKED"
	StatusUnavailable = "UNAVAILABLE"

	ReasonAdvanceNotice    = "ADVANCE_NOTICE_REQUIRED"
	ReasonRoomClosed       = "ROOM_CLOSED"
	ReasonOutsideHours     = "OUTSIDE_OPENING_HOURS"
	ReasonApprovedOverlap  = "APPROVED_OVERLAP"
	bookingStatusApproved  = "APPROVED"
	advanceNoticeDays      = 14
	userALatestClosingTime = 20 * time.Hour
)

// Query holds validated search filters. Zero values mean no filter.
type Query struct {
	Filter
	Range *TimeRange
}

type Filter struct {
	BuildingID   string
	MinCapacity  int
	Equipment    []string
	Search       string
	LocationType string
}

type TimeRange struct {
	Start, End time.Time
}

type Result struct {
	EarliestBookingDate string `json:"earliest_booking_date"`
	Items               []Room `json:"items"`
}

type Room struct {
	ID           string        `json:"id"`
	Code         *string       `json:"code"`
	Name         string        `json:"name"`
	Building     Building      `json:"building"`
	LocationType *string       `json:"location_type"`
	Capacity     *int          `json:"capacity"`
	Equipment    []string      `json:"equipment"`
	Description  *string       `json:"description"`
	Rules        []string      `json:"rules"`
	Availability *Availability `json:"availability"`
}

type Building struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Availability struct {
	Date      string     `json:"date"`
	OpensAt   *time.Time `json:"opens_at"`
	ClosesAt  *time.Time `json:"closes_at"`
	Status    string     `json:"status"`
	Reason    *string    `json:"reason"`
	Intervals []Interval `json:"intervals"`
}

type Interval struct {
	StartAt time.Time `json:"start_at"`
	EndAt   time.Time `json:"end_at"`
	Status  string    `json:"status"`
}

// Window is an opening period measured from midnight in Bangkok.
type Window struct {
	Open, Close time.Duration
}

// Hours holds the configured hours for one room on one date. Nil windows are not configured.
type Hours struct {
	Closed   bool
	Override *Window
	Regular  *Window
}
