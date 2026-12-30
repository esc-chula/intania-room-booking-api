package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRoomImportIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testPoolAtVersion(t, 5)
	floor, remark := int32(3), "ข้อควรระวัง"
	catalog := map[string][]RoomSeed{
		"ENG 100": {
			{
				Name: "301", Floor: &floor, Remark: &remark,
				Rules: []string{"Return the key", "Ask staff"},
				Access: map[string]RoomAccessSeed{
					"USER_A": {Equipment: []string{"Projector"}, Hours: map[string][]string{"weekdays": {"16:00", "20:00"}, "weekends": {"08:00", "16:00"}}},
					"USER_B": {Equipment: []string{"Screen"},
						Hours: map[string][]string{"weekdays": {"08:00", "20:00"}}},
				},
			},
			{Name: "Large meeting", Access: map[string]RoomAccessSeed{"USER_B": {}}},
		},
		"ลานกิจกรรม": {{Name: "ลานเกียร์"}},
	}
	execSQL(t, pool, `
		INSERT INTO buildings (id, name) VALUES ('`+migrationRoomID+`', 'ENG 100');
		INSERT INTO rooms (id, building_id, name, capacity, active)
		SELECT '`+migrationRoomID+`', id, '301', 50, false FROM buildings WHERE name = 'ENG 100';
		INSERT INTO room_opening_hours (id, room_id, day_of_week, open_time, close_time)
		VALUES (gen_random_uuid(), '`+migrationRoomID+`', 1, '09:00', '18:00')`)
	if err := applyMigration(t, pool, "00006_room_access.sql", "Up"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, roomEquipmentMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, roomRemarksMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, buildingCodeMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, roomRuleRoleMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	execSQL(t, pool, `INSERT INTO room_rules (id, room_id, description, active)
		VALUES (gen_random_uuid(), $1, 'Ask staff', false)`, migrationRoomID)
	want := RoomImportResult{BuildingsAdded: 1, BuildingsReused: 1, RoomsAdded: 2, RoomsReused: 1, RoomsWithMetadataChanges: 2}
	preview, err := ImportRooms(ctx, pool, catalog, true)
	if err != nil || preview != want {
		t.Fatalf("room preview = %+v, %v; want %+v", preview, err, want)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE remark IS NOT NULL`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM room_rules`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_opening_hours`, 1)
	result, err := ImportRooms(ctx, pool, catalog, false)
	if err != nil || result != preview {
		t.Fatalf("room import = %+v, %v; want %+v", result, err, preview)
	}
	if result, err = ImportRooms(ctx, pool, catalog, false); err != nil || result != (RoomImportResult{BuildingsReused: 2, RoomsReused: 3}) {
		t.Fatalf("room rerun = %+v, %v", result, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE id = '`+migrationRoomID+`' AND name = 'ENG 100'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE id = '`+migrationRoomID+`' AND name = '301' AND capacity = 50
		AND building_id = '`+migrationRoomID+`' AND NOT active AND floor = 3 AND remark = 'ข้อควรระวัง'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Large meeting' AND capacity IS NULL AND description IS NULL`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE room_id = '`+migrationRoomID+`'
		AND role = 'USER_A' AND equipment = ARRAY['Projector']`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE room_id = '`+migrationRoomID+`'
		AND role = 'USER_B' AND equipment = ARRAY['Screen']`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_rules WHERE room_id = '`+migrationRoomID+`'`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM room_rules WHERE room_id = '`+migrationRoomID+`'
		AND ((active AND description = 'Return the key') OR (NOT active AND description = 'Ask staff'))`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM room_opening_hours WHERE room_id = '`+migrationRoomID+`' AND day_of_week = 1
		AND ((role IS NULL AND open_time = '09:00') OR (role = 'USER_A' AND open_time = '16:00')
		OR (role = 'USER_B' AND open_time = '08:00'))`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM room_opening_hours WHERE role = 'USER_A'`, 7)
	wantSQLError(t, pool, "23503", `INSERT INTO room_opening_hours (id, room_id, role, day_of_week, open_time, close_time)
		SELECT gen_random_uuid(), id, 'USER_A', 1, '08:00', '16:00' FROM rooms WHERE name = 'Large meeting'`)

	// Backfill a changed role schedule and keep values that the newer seed omits.
	catalog["ENG 100"][0] = RoomSeed{Name: "301", Access: map[string]RoomAccessSeed{
		"USER_B": {Hours: map[string][]string{"weekdays": {"09:00", "19:00"}}},
	}}
	if preview, err = ImportRooms(ctx, pool, catalog, true); err != nil || preview.RoomsWithMetadataChanges != 1 {
		t.Fatalf("changed schedule preview = %+v, %v", preview, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM room_opening_hours WHERE role = 'USER_B' AND open_time = '08:00'`, 5)
	if result, err = ImportRooms(ctx, pool, catalog, false); err != nil || result != preview {
		t.Fatalf("changed schedule import = %+v, %v; want %+v", result, err, preview)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM room_opening_hours WHERE role = 'USER_B' AND open_time = '09:00' AND close_time = '19:00'`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE role = 'USER_B' AND equipment = ARRAY['Screen']`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE remark = 'ข้อควรระวัง'`, 1)
	execSQL(t, pool, `INSERT INTO rooms (id, building_id, name) SELECT gen_random_uuid(), id, ' 301 ' FROM buildings WHERE name = 'ENG 100'`)
	catalog["A new building"] = []RoomSeed{{Name: "New room"}}
	if _, err := ImportRooms(ctx, pool, catalog, false); err == nil || !strings.Contains(err.Error(), "ambiguous database room") {
		t.Fatalf("wanted ambiguity error, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE name = 'A new building'`, 0)
	if err := applyMigration(t, pool, roomRuleRoleMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, buildingCodeMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, roomRemarksMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, roomEquipmentMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigration(t, pool, "00006_room_access.sql", "Down"); err == nil || !strings.Contains(err.Error(), "rollback requires empty room_access") {
		t.Fatalf("wanted catalog rollback guard, got %v", err)
	}
}

func TestRoomCatalogAccess(t *testing.T) {
	data, err := os.ReadFile("../../../../../rooms.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string][]RoomSeed
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatal(err)
	}
	count := 0
	for building, rooms := range catalog {
		for _, room := range rooms {
			if _, ok := room.Access["USER_B"]; !ok {
				t.Errorf("missing USER_B access for %s/%s", building, room.Name)
			}
			a, hasA := room.Access["USER_A"]
			wantA := building == "ENG 3" && (room.Name == "204" || room.Name == "205" || room.Name == "206" ||
				strings.HasPrefix(room.Name, "3") || strings.HasPrefix(room.Name, "4"))
			if hasA != wantA {
				t.Errorf("USER_A access for %s/%s = %v; want %v", building, room.Name, hasA, wantA)
			}
			if hasA {
				count++
				if len(a.Hours) != 2 || strings.Join(a.Hours["weekdays"], "-") != "16:00-20:00" ||
					strings.Join(a.Hours["weekends"], "-") != "08:00-16:00" {
					t.Errorf("USER_A hours for %s/%s = %v", building, room.Name, a.Hours)
				}
			}
		}
	}
	if count != 32 {
		t.Errorf("USER_A rooms = %d; want 32", count)
	}
}

func TestLocationImportIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if _, err := ImportRooms(ctx, pool, map[string][]RoomSeed{"ENG 100": {{Name: "Large meeting"}}}, false); err != nil {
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
	a.Request.SubmittedAt, a.Request.Equipment = &start, []string{"Screen"}
	a.Request.Purpose, a.Request.Remark, a.Request.OccurrenceRemark = "Practice", "Open doors", "Use the side entrance"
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
		JOIN location_requests l ON l.request_id = r.id
		WHERE u.student_id = '6800000121' AND r.status = 'APPROVED' AND r.request_type = 'LOCATION'
		AND r.contact_email = 'contact@example.com' AND r.project_code = 'P1' AND r.project_name = 'Project A'
		AND l.purpose = 'Practice' AND l.remark = 'Open doors' AND NOT l.requests_extended_hours AND l.extended_hours_remark IS NULL
		AND r.organization_type IS NULL AND r.attendee_count IS NULL
		AND r.submitted_at = '2026-11-02 01:00:00+00'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM requests r JOIN location_requests l ON l.request_id = r.id
		WHERE r.status = 'APPROVED' AND r.contact_email = '' AND r.submitted_at = r.created_at
		AND l.purpose IS NULL AND l.remark IS NULL AND NOT l.requests_extended_hours AND l.extended_hours_remark IS NULL`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences o
		JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
		JOIN location_requests l ON l.request_id = rr.location_request_id
		WHERE l.booking_type = 'CONTINUOUS_DAYS' AND o.remark = 'Use the side entrance'
		AND o.requested_equipment = ARRAY['Screen'] AND o.attendee_count IS NULL`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms rr
		JOIN location_requests l ON l.request_id = rr.location_request_id
		WHERE l.booking_type = 'CONTINUOUS_DAYS' AND rr.remark = 'Use the side entrance'
		AND rr.requested_equipment = ARRAY['Screen'] AND rr.room_access_name_en IS NULL AND rr.equipment_remark IS NULL
		AND NOT rr.requests_extended_hours AND rr.extended_hours_remark IS NULL
		AND (SELECT count(*) FROM location_request_occurrences o WHERE o.location_request_room_id = rr.id) = 2`, 1)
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
	bad.Request.OccurrenceRemark = "reject this occurrence"
	if _, err := ImportLocations(ctx, pool, booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{bad}}, domain, false); err == nil {
		t.Fatal("an occurrence write failure should abort the import")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM users WHERE student_id = '6800000521'`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM requests`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences`, 6)
}

func TestOpenEndedWeeklyLocationImportIntegration(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	if _, err := ImportRooms(ctx, pool, map[string][]RoomSeed{"ENG 100": {{Name: "Large meeting"}}}, false); err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 2, 0, 0, 0, 0, zone)
	row := func(number int, kind string) booking.LegacyLocationRow {
		return booking.LegacyLocationRow{Number: number, Request: booking.LegacyLocation{
			ID: uuid.NewString(), Room: "ENG 100/Large Meeting Room", Status: "APPROVED", StudentID: "6800000121",
			BookingType: kind, Year: 2,
		}}
	}
	weekly := row(2, "WEEKLY")
	weekly.Request.WeeklyRule = &booking.LegacyWeeklyRule{StartDate: start, Weekdays: []int16{1}, StartTime: 8 * time.Hour, EndTime: 10 * time.Hour}
	weekly.Request.OccurrenceRemark, weekly.Request.Equipment = "Side entrance", []string{"Screen"}
	laterWeekly := row(3, "WEEKLY")
	laterWeekly.Request.WeeklyRule = &booking.LegacyWeeklyRule{StartDate: start.AddDate(0, 0, 7), Weekdays: []int16{1}, StartTime: 9 * time.Hour, EndTime: 11 * time.Hour}
	dated := row(4, "ONE_DAY")
	dated.Request.Slots = []booking.LegacySlot{{Start: start.Add(9 * time.Hour), End: start.Add(10 * time.Hour)}}
	const domain = "student.chula.ac.th"
	batch := booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{dated, weekly, laterWeekly}}
	preview, err := ImportLocations(ctx, pool, batch, domain, true)
	if err != nil || preview.RequestsAdded != 3 || preview.WeeklyRulesAdded != 2 || preview.OccurrencesAdded != 1 || len(preview.Overlaps) != 2 ||
		preview.Overlaps[0] != (LocationImportNote{2, "approved room/time overlap with Sheet row 4"}) ||
		preview.Overlaps[1] != (LocationImportNote{3, "approved room/time overlap with Sheet row 2"}) {
		t.Fatalf("weekly import preview = %+v, %v", preview, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM requests`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules`, 0)
	result, err := ImportLocations(ctx, pool, batch, domain, false)
	if err != nil || !reflect.DeepEqual(result, preview) {
		t.Fatalf("weekly import = %+v, %v; want preview %+v", result, err, preview)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules w
		JOIN location_request_rooms rr ON rr.id = w.location_request_room_id
		JOIN location_requests l ON l.request_id = rr.location_request_id
		WHERE l.booking_type = 'WEEKLY' AND w.start_date = DATE '2026-11-02' AND w.weekdays = ARRAY[1]::smallint[]
		AND w.start_time = TIME '08:00' AND w.end_time = TIME '10:00' AND w.remark = 'Side entrance'
		AND w.requested_equipment = ARRAY['Screen'] AND rr.remark = w.remark AND rr.requested_equipment = w.requested_equipment`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences`, 1)

	// A rerun keeps the original effective date and checks new slots against stored rules.
	weekly.Request.WeeklyRule.StartDate = start.AddDate(0, 0, 20)
	farFuture := row(5, "ONE_DAY")
	futureStart := start.AddDate(0, 0, 70).Add(9 * time.Hour)
	farFuture.Request.Slots = []booking.LegacySlot{{Start: futureStart, End: futureStart.Add(time.Hour)}}
	between := row(6, "ONE_DAY")
	between.Request.Slots = []booking.LegacySlot{{Start: start.AddDate(0, 0, -7).Add(9 * time.Hour), End: start.AddDate(0, 0, -7).Add(10 * time.Hour)}}
	result, err = ImportLocations(ctx, pool, booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{weekly, farFuture, between}}, domain, false)
	if err != nil || result.AlreadyImported != 1 || result.WeeklyRulesAdded != 0 || result.OccurrencesAdded != 2 || len(result.Overlaps) != 2 ||
		result.Overlaps[0].Row != 5 || result.Overlaps[1].Row != 5 {
		t.Fatalf("weekly rerun = %+v, %v", result, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules WHERE start_date = DATE '2026-11-02'`, 1)

	execSQL(t, pool, `UPDATE requests SET status = 'CANCELLED' WHERE id IN (
		SELECT rr.location_request_id FROM location_request_weekly_rules w
		JOIN location_request_rooms rr ON rr.id = w.location_request_room_id)`)
	afterCancellation := row(7, "ONE_DAY")
	next := futureStart.AddDate(0, 0, 7)
	afterCancellation.Request.Slots = []booking.LegacySlot{{Start: next, End: next.Add(time.Hour)}}
	result, err = ImportLocations(ctx, pool, booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{afterCancellation}}, domain, true)
	if err != nil || len(result.Overlaps) != 0 || result.OccurrencesAdded != 1 {
		t.Fatalf("post-cancellation preview = %+v, %v", result, err)
	}

	bad := row(8, "WEEKLY")
	bad.Request.WeeklyRule = &booking.LegacyWeeklyRule{StartDate: start, Weekdays: []int16{8}, StartTime: 8 * time.Hour, EndTime: 10 * time.Hour}
	if _, err := ImportLocations(ctx, pool, booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{bad}}, domain, false); err == nil {
		t.Fatal("an invalid weekday should abort the import")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms`, 5)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules`, 2)
}

func assertImportCount(t *testing.T, pool *pgxpool.Pool, query string, want int) {
	t.Helper()
	var got int
	if err := pool.QueryRow(context.Background(), query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %d, want %d (%v)", query, got, want, err)
	}
}
