package postgres

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRoomImportIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	catalog := map[string][]string{"ENG 100": {"301", "Large meeting"}, "ลานกิจกรรม": {"ลานเกียร์"}}
	execSQL(t, pool, `
		INSERT INTO buildings (id, name, code) VALUES (gen_random_uuid(), 'ENG 100', 'existing-building');
		INSERT INTO rooms (id, building_id, name, capacity, active)
		SELECT gen_random_uuid(), id, '301', 50, false FROM buildings WHERE name = 'ENG 100'`)
	want := RoomImportResult{BuildingsAdded: 1, BuildingsReused: 1, RoomsAdded: 2, RoomsReused: 1}
	preview, err := ImportRooms(ctx, pool, catalog, true)
	if err != nil || preview != want {
		t.Fatalf("room preview = %+v, %v; want %+v", preview, err, want)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms`, 1)
	result, err := ImportRooms(ctx, pool, catalog, false)
	if err != nil || result != preview {
		t.Fatalf("room import = %+v, %v; want %+v", result, err, preview)
	}
	if result, err = ImportRooms(ctx, pool, catalog, false); err != nil || result != (RoomImportResult{BuildingsReused: 2, RoomsReused: 3}) {
		t.Fatalf("room rerun = %+v, %v", result, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE code = 'existing-building'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = '301' AND capacity = 50 AND NOT active`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Large meeting' AND capacity IS NULL AND description IS NULL AND code IS NULL`, 1)
	execSQL(t, pool, `INSERT INTO rooms (id, building_id, name) SELECT gen_random_uuid(), id, ' 301 ' FROM buildings WHERE name = 'ENG 100'`)
	catalog["A new building"] = []string{"New room"}
	if _, err := ImportRooms(ctx, pool, catalog, false); err == nil || !strings.Contains(err.Error(), "ambiguous database room") {
		t.Fatalf("wanted ambiguity error, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE name = 'A new building'`, 0)
}

func TestLocationImportIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if _, err := ImportRooms(ctx, pool, map[string][]string{"ENG 100": {"Large meeting"}}, false); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `
		INSERT INTO users (id, student_id, email, role, first_name, active) VALUES
		(gen_random_uuid(), '6800000121', 'existing@example.com', 'ADMIN', 'Existing', false),
		(gen_random_uuid(), NULL, ' 6800000321@STUDENT.CHULA.AC.TH ', 'OS', 'Occupied', true)`)

	const domain = "student.chula.ac.th"
	start := time.Date(2026, 11, 2, 8, 0, 0, 0, time.FixedZone("ICT", 7*60*60))
	createRow := func(number int, studentID, status string, at time.Time) booking.LegacyLocationRow {
		return booking.LegacyLocationRow{Number: number, Request: booking.LegacyLocation{
			ID: uuid.NewString(), Room: "ENG 100/Large Meeting Room", Status: status, StudentID: studentID,
			BookingType: "ONE_DAY", FirstName: "Sample", LastName: "Person", Year: 2, Email: "contact@example.com",
			Slots: []booking.LegacySlot{{Start: at, End: at.Add(time.Hour)}},
		}}
	}
	a := createRow(2, "6800000121", "APPROVED", start)
	a.Request.BookingType = "CONTINUOUS_DAYS"
	a.Request.Slots = append(a.Request.Slots, booking.LegacySlot{Start: start.AddDate(0, 0, 1), End: start.AddDate(0, 0, 1).Add(time.Hour)})
	a.Request.SubmittedAt, a.Request.Equipment, a.Request.Purpose, a.Request.Remark = &start, []string{"Screen"}, "Practice", "Open doors"
	a.Request.ProjectCode, a.Request.ProjectName = "P1", "Project A"
	b := createRow(3, "6800000221", "APPROVED", start.Add(30*time.Minute))
	b.Request.Email = ""
	c := createRow(4, "6800000221", "PENDING", start.Add(20*time.Minute))
	conflict := createRow(5, "6800000321", "CANCELLED", start)
	unknown := createRow(6, "6800000421", "CANCELLED", start)
	unknown.Request.Room = "Unlisted room"
	tab := booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{a, b, c, conflict, unknown}, Timeline: 3}
	preview, err := ImportLocations(ctx, pool, tab, domain, true)
	if err != nil || preview.RequestsAdded != 3 || preview.UsersAdded != 1 || preview.OccurrencesAdded != 4 || len(preview.Overlaps) != 1 ||
		preview.Overlaps[0].Row != 3 || !strings.Contains(preview.Overlaps[0].Reason, "Sheet row 2") || len(preview.Skipped) != 2 ||
		preview.Skipped[0].Row != 5 || preview.Skipped[1].Row != 6 {
		t.Fatalf("location preview = %+v, %v", preview, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM users`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM requests`, 0)
	result, err := ImportLocations(ctx, pool, tab, domain, false)
	if err != nil || result.RequestsAdded != 3 || result.UsersAdded != 1 || result.OccurrencesAdded != 4 || len(result.Skipped) != 2 || len(result.Overlaps) != 1 {
		t.Fatalf("location import = %+v, %v", result, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM users WHERE role = 'USER_A' AND active AND email = '6800000221@student.chula.ac.th' AND first_name IS NULL`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM users WHERE role = 'ADMIN' AND NOT active AND email = 'existing@example.com' AND first_name = 'Existing'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM requests r JOIN users u ON u.id = r.requester_id
		WHERE u.student_id = '6800000121' AND r.status = 'APPROVED' AND r.request_type = 'LOCATION'
		AND r.contact_email = 'contact@example.com' AND r.project_code = 'P1' AND r.project_name = 'Project A'
		AND r.submitted_at = '2026-11-02 01:00:00+00'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM requests r WHERE r.status = 'APPROVED' AND r.contact_email = '' AND r.submitted_at = r.created_at`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences o JOIN location_requests l ON l.request_id = o.location_request_id
		WHERE l.booking_type = 'CONTINUOUS_DAYS' AND l.purpose = 'Practice' AND o.remark = 'Open doors'
		AND o.requested_equipment = ARRAY['Screen'] AND o.attendee_count IS NULL`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE status = 'APPROVED'`, 2)

	tab.Rows[0].Problem = "edited source row is now invalid"
	tab.Rows[4].Request.Room = b.Request.Room
	future := createRow(7, "6800000221", "APPROVED", start.AddDate(0, 0, 1))
	tab.Rows = append(tab.Rows, future)
	runAgain, err := ImportLocations(ctx, pool, tab, domain, false)
	if err != nil || runAgain.RequestsAdded != 2 || runAgain.AlreadyImported != 3 || runAgain.UsersAdded != 1 || len(runAgain.Overlaps) != 1 ||
		!strings.Contains(runAgain.Overlaps[0].Reason, a.Request.ID) || len(runAgain.Skipped) != 1 {
		t.Fatalf("rerun = %+v, %v", runAgain, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE status = 'CANCELLED'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences`, 6)

	execSQL(t, pool, `ALTER TABLE location_request_occurrences ADD CHECK (remark <> 'reject this occurrence')`)
	bad := createRow(8, "6800000521", "APPROVED", start)
	bad.Request.Remark = "reject this occurrence"
	if _, err := ImportLocations(ctx, pool, booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{bad}}, domain, false); err == nil {
		t.Fatal("an occurrence write failure should abort the import")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM users WHERE student_id = '6800000521'`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM requests`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences`, 6)
}

func assertImportCount(t *testing.T, pool *pgxpool.Pool, query string, want int) {
	t.Helper()
	var got int
	if err := pool.QueryRow(context.Background(), query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d, want %d (%v)", query, got, want, err)
	}
}
