package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRemoveUnusedLocationBookingFields(t *testing.T) {
	pool := testPoolAtVersion(t, 17)
	seedRooms(t, pool)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_A')`, migrationUserID)
	const multiRoomRequestID = "77777777-7777-4777-8777-777777777777"
	for _, id := range []string{migrationRequestID, migrationMissingID, multiRoomRequestID} {
		execSQL(t, pool, insertRequestSQL, id, migrationUserID, "LOCATION", "APPROVED")
	}
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type, remark, requests_extended_hours, extended_hours_remark)
		VALUES ($1, 'ONE_DAY', 'General request note', true, 'Single room reason'),
			($2, 'ONE_DAY', NULL, false, 'Unchecked reason'),
			($3, 'ONE_DAY', NULL, true, 'Multi-room reason')`, migrationRequestID, migrationMissingID, multiRoomRequestID)
	execSQL(t, pool, `INSERT INTO location_request_rooms
			(location_request_id, room_id, remark, equipment_remark, requests_extended_hours, extended_hours_remark)
		VALUES ($1, $3, 'Room note', 'Equipment note', true, 'Different reason'),
			($2, $3, NULL, NULL, true, 'Multi-room reason'),
			($2, $4, NULL, NULL, false, NULL)`, migrationRequestID, multiRoomRequestID, room305, room306)
	execSQL(t, pool, `INSERT INTO location_request_occurrences (id, location_request_room_id, start_at, end_at, remark)
		SELECT gen_random_uuid(), id, '2027-01-04 09:00+07', '2027-01-04 10:00+07',
			CASE WHEN location_request_id = $1 THEN 'Different note' ELSE 'Room note' END
		FROM location_request_rooms`, migrationRequestID)

	before := schemaDefinition(t, pool)
	const migrationName = "00018_remove_unused_location_booking_fields.sql"
	err := applyMigration(t, pool, migrationName, "Up")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || !strings.Contains(pgErr.Message, "without a matching retained copy") {
		t.Fatalf("expected migration to report unmatched values, got %v", err)
	}
	for _, detail := range []string{
		"5 affected", migrationRequestID, migrationMissingID, multiRoomRequestID, room305, room306,
		"location_request_rooms.remark", "location_requests.requests_extended_hours / extended_hours_remark",
	} {
		if !strings.Contains(pgErr.Detail, detail) {
			t.Errorf("missing %q in migration detail: %s", detail, pgErr.Detail)
		}
	}
	for _, value := range []string{"Room note", "Single room reason", "Unchecked reason", "Multi-room reason"} {
		if strings.Contains(pgErr.Detail, value) {
			t.Errorf("migration report exposed stored text %q", value)
		}
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("blocked migration changed the version 00017 schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms WHERE remark = 'Room note'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests
		WHERE extended_hours_remark IN ('Single room reason', 'Unchecked reason', 'Multi-room reason')`, 3)

	execSQL(t, pool, `INSERT INTO location_request_weekly_rules
			(location_request_room_id, start_date, weekdays, start_time, end_time, remark, requested_equipment)
		SELECT id, '2027-01-04', ARRAY[1]::smallint[], '11:00', '12:00', remark, ARRAY['Screen']
		FROM location_request_rooms WHERE location_request_id = $1`, migrationRequestID)
	execSQL(t, pool, `UPDATE location_request_rooms SET extended_hours_remark = 'Single room reason'
		WHERE location_request_id = $1`, migrationRequestID)
	execSQL(t, pool, `INSERT INTO location_request_rooms (location_request_id, room_id, extended_hours_remark)
		VALUES ($1, $2, 'Unchecked reason')`, migrationMissingID, room306)
	// Room 305 already holds the reviewed multi-room request's reason.
	execSQL(t, pool, `UPDATE location_requests SET requests_extended_hours = false, extended_hours_remark = NULL
		WHERE request_id = $1`, multiRoomRequestID)

	if err := applyMigration(t, pool, migrationName, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT remark FROM location_request_rooms`)
	wantSQLError(t, pool, "42703", `SELECT requests_extended_hours FROM location_requests`)
	wantSQLError(t, pool, "42703", `SELECT extended_hours_remark FROM location_requests`)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests WHERE remark = 'General request note'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms
		WHERE extended_hours_remark IN ('Single room reason', 'Unchecked reason', 'Multi-room reason')`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms WHERE equipment_remark = 'Equipment note'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_weekly_rules WHERE remark = 'Room note'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_room_conflicts
		WHERE location_request_id = '`+migrationRequestID+`' AND room_id = '`+room305+`'
		AND field IN ('remark', 'requested_equipment')`, 2)

	if err := applyMigration(t, pool, migrationName, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the version 00017 schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_rooms WHERE remark IS NOT NULL`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests
		WHERE requests_extended_hours OR extended_hours_remark IS NOT NULL`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_room_conflicts`, 2)
}
