package postgres

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

const locationRequestRoomsMigration = "00016_add_location_request_rooms.sql"

func TestLocationRequestRoomsMigration(t *testing.T) {
	pool := testPoolAtVersion(t, 15)
	seedRooms(t, pool)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_A')`, migrationUserID)
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "APPROVED")
	execSQL(t, pool, insertRequestSQL, migrationMissingID, migrationUserID, "LOCATION", "PENDING")
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type, purpose, remark, requests_extended_hours, extended_hours_remark)
		VALUES ($1, 'CONTINUOUS_DAYS', 'Practice', 'General note', false, NULL),
			($2, 'WEEKLY', NULL, NULL, true, 'Cleanup after meeting')`, migrationRequestID, migrationMissingID)
	execSQL(t, pool, `INSERT INTO location_request_occurrences
			(id, location_request_id, room_id, start_at, end_at, attendee_count, remark, requested_equipment)
		VALUES
			(gen_random_uuid(), $1, $2, '2027-01-04 09:00+07', '2027-01-04 10:00+07', 30, 'Side door', ARRAY['Screen']),
			(gen_random_uuid(), $1, $2, '2027-01-05 09:00+07', '2027-01-05 10:00+07', 20, 'Side door', ARRAY['Screen']),
			(gen_random_uuid(), $1, $3, '2027-01-05 09:00+07', '2027-01-05 10:00+07', 10, NULL, ARRAY['Microphone'])`,
		migrationRequestID, room305, room306)
	execSQL(t, pool, `INSERT INTO location_request_weekly_rules
			(location_request_id, room_id, start_date, weekdays, start_time, end_time, remark, requested_equipment)
		VALUES ($1, $2, '2027-01-04', ARRAY[1]::smallint[], '19:00', '21:00', 'Weekly note', ARRAY['Speakers'])`,
		migrationMissingID, room306)
	if err := applyMigration(t, pool, "00014_add_location_request_weekly_rules.sql", "Down"); err == nil ||
		!strings.Contains(err.Error(), "would discard weekly location request schedules") {
		t.Fatalf("expected rollback to protect the old weekly rule, got %v", err)
	}
	before := schemaDefinition(t, pool)
	if err := applyMigration(t, pool, locationRequestRoomsMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_room_conflicts`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms rr
		JOIN location_request_occurrences o ON o.location_request_room_id = rr.id
		JOIN location_requests l ON l.request_id = rr.location_request_id
		WHERE rr.room_id = '`+room305+`' AND rr.remark = 'Side door' AND rr.requested_equipment = ARRAY['Screen']
		AND o.attendee_count IN (20, 30) AND l.purpose = 'Practice' AND l.remark = 'General note'`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms rr
		JOIN location_request_occurrences o ON o.location_request_room_id = rr.id
		WHERE rr.room_id = '`+room306+`' AND rr.requested_equipment = ARRAY['Microphone'] AND o.attendee_count = 10`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms rr
		JOIN location_request_weekly_rules w ON w.location_request_room_id = rr.id
		WHERE w.start_date = '2027-01-04' AND rr.requested_equipment = ARRAY['Speakers'] AND rr.remark = 'Weekly note'
		AND rr.requests_extended_hours AND rr.extended_hours_remark = 'Cleanup after meeting'`, 1)

	wantSQLError(t, pool, "23514", `UPDATE location_request_rooms SET requests_extended_hours = true, extended_hours_remark = '  '`)
	wantSQLError(t, pool, "23503", `UPDATE location_request_occurrences SET room_id = $1 WHERE room_id = $2`, room306, room305)
	execSQL(t, pool, `UPDATE location_request_rooms SET equipment_remark = 'Extra cable' WHERE room_id = $1`, room305)
	if err := applyMigration(t, pool, locationRequestRoomsMigration, "Down"); err == nil ||
		!strings.Contains(err.Error(), "would discard location request room details") {
		t.Fatalf("expected rollback to protect a room-only change, got %v", err)
	}
	execSQL(t, pool, `UPDATE location_request_rooms SET equipment_remark = NULL WHERE room_id = $1`, room305)
	execSQL(t, pool, `INSERT INTO location_request_weekly_rules
			(location_request_room_id, location_request_id, room_id, start_date, weekdays, start_time, end_time)
		SELECT id, location_request_id, room_id, '2027-01-04', ARRAY[1]::smallint[], '11:00', '12:00'
		FROM location_request_rooms WHERE location_request_id = $1`, migrationRequestID)
	if err := applyMigration(t, pool, locationRequestRoomsMigration, "Down"); err == nil ||
		!strings.Contains(err.Error(), "cannot represent multiple weekly rules") {
		t.Fatalf("expected rollback to preserve multiple weekly rules, got %v", err)
	}
	execSQL(t, pool, `DELETE FROM location_request_weekly_rules WHERE location_request_id = $1`, migrationRequestID)
	if err := applyMigration(t, pool, locationRequestRoomsMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the version 00015 schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules`, 1)
}

func TestLocationRequestRoomConflicts(t *testing.T) {
	pool := testPoolAtVersion(t, 15)
	seedRooms(t, pool)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_A')`, migrationUserID)
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "APPROVED")
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type, requests_extended_hours, extended_hours_remark)
		VALUES ($1, 'CONTINUOUS_DAYS', true, 'Unspecified room')`, migrationRequestID)
	execSQL(t, pool, `INSERT INTO location_request_occurrences
			(id, location_request_id, room_id, start_at, end_at, remark, requested_equipment)
		VALUES
			(gen_random_uuid(), $1, $2, '2027-01-04 09:00+07', '2027-01-04 10:00+07', 'Side door', ARRAY['Screen']),
			(gen_random_uuid(), $1, $2, '2027-01-05 09:00+07', '2027-01-05 10:00+07', NULL, ARRAY['Microphone']),
			(gen_random_uuid(), $1, $3, '2027-01-05 09:00+07', '2027-01-05 10:00+07', 'Main door', ARRAY['Screen'])`,
		migrationRequestID, room305, room306)
	execSQL(t, pool, `INSERT INTO location_request_weekly_rules
			(location_request_id, room_id, start_date, weekdays, start_time, end_time, remark, requested_equipment)
		VALUES ($1, $2, '2027-01-04', ARRAY[1]::smallint[], '11:00', '12:00', 'Main door', ARRAY['Screen'])`,
		migrationRequestID, room306)
	if err := applyMigration(t, pool, locationRequestRoomsMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	const conflictCount = `SELECT count(*) FROM location_request_room_conflicts
		WHERE location_request_id = '` + migrationRequestID + `'
		AND ((room_id = '` + room305 + `' AND field IN ('remark', 'requested_equipment')) OR (room_id IS NULL AND field = 'extended_hours'))`
	assertImportCount(t, pool, conflictCount, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_room_conflicts`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms
		WHERE room_id = '`+room305+`' AND remark IS NULL AND requested_equipment = '{}'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences
		WHERE room_id = '`+room305+`' AND ((remark = 'Side door' AND requested_equipment = ARRAY['Screen'])
		OR (remark IS NULL AND requested_equipment = ARRAY['Microphone']))`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms WHERE NOT requests_extended_hours AND extended_hours_remark IS NULL`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests
		WHERE requests_extended_hours AND extended_hours_remark = 'Unspecified room'`, 1)

	before := schemaDefinition(t, pool)
	day := time.Date(2027, 1, 4, 0, 0, 0, 0, time.FixedZone("ICT", 7*60*60))
	repo := NewRooms(pool)
	roomIDs := []string{room305, room306}
	want, err := repo.ListIntervals(context.Background(), roomIDs, day, day.AddDate(0, 0, 1))
	if err != nil || len(want[room305]) != 1 || len(want[room306]) != 1 {
		t.Fatalf("expected one dated and one weekly interval, got %+v, %v", want, err)
	}

	const migrationName = "00017_normalize_location_request_schedules.sql"
	if err := applyMigration(t, pool, migrationName, "Up"); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ListIntervals(context.Background(), roomIDs, day, day.AddDate(0, 0, 1))
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("intervals changed after normalization: got %+v, want %+v, err %v", got, want, err)
	}
	assertImportCount(t, pool, conflictCount, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_room_conflicts`, 3)
	for _, table := range []string{"location_request_occurrences", "location_request_weekly_rules"} {
		wantSQLError(t, pool, "42703", `SELECT location_request_id FROM `+table)
		wantSQLError(t, pool, "42703", `SELECT room_id FROM `+table)
		wantSQLError(t, pool, "23503", `UPDATE `+table+` SET location_request_room_id = $1`, migrationMissingID)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences o
		JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
		WHERE rr.room_id = '`+room305+`' AND ((o.remark = 'Side door' AND o.requested_equipment = ARRAY['Screen'])
		OR (o.remark IS NULL AND o.requested_equipment = ARRAY['Microphone']))`, 2)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules
		WHERE remark = 'Main door' AND requested_equipment = ARRAY['Screen']`, 1)

	if err := applyMigration(t, pool, migrationName, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the version 00016 schema")
	}
	assertImportCount(t, pool, conflictCount, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences o
		JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
		WHERE o.location_request_id = rr.location_request_id AND o.room_id = rr.room_id`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules w
		JOIN location_request_rooms rr ON rr.id = w.location_request_room_id
		WHERE w.location_request_id = rr.location_request_id AND w.room_id = rr.room_id`, 1)
}
