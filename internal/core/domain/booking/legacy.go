package booking

import "time"

// LegacyLocationTab carries parsed rows and row-level problems from a Sheets snapshot.
type LegacyLocationTab struct {
	Rows     []LegacyLocationRow
	Timeline int
}

type LegacyLocationRow struct {
	Number    int
	Request   LegacyLocation
	Problem   string
	StartDate time.Time
}

type LegacyLocation struct {
	ID, Status, BookingType, Room           string
	ProjectCode, ProjectName                string
	Title, FirstName, LastName, StudentID   string
	Year                                    int
	Department, Group, Phone, Email, LineID string
	Purpose, Remark, OccurrenceRemark       string
	Equipment                               []string
	SubmittedAt                             *time.Time
	Slots                                   []LegacySlot
}

type LegacySlot struct {
	Start, End time.Time
}
