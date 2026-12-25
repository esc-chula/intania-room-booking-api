package room

import (
	"context"
	"time"
)

// Service is the inbound port used by the room HTTP adapter.
type Service interface {
	Search(ctx context.Context, role string, query Query) (Result, error)
}

type Repository interface {
	// ListCatalog returns active rooms that the catalog role may request.
	ListCatalog(ctx context.Context, role string, filter Filter) ([]Room, error)
	// ListHours returns configured hours by room ID for the calendar date of day.
	ListHours(ctx context.Context, role string, roomIDs []string, day time.Time) (map[string]Hours, error)
	// ListIntervals returns pending and approved bookings by room ID, sorted by start time.
	ListIntervals(ctx context.Context, roomIDs []string, from, to time.Time) (map[string][]Interval, error)
}
