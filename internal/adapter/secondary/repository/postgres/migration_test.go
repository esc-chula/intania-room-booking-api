package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const requestSchemaMigration = "00005_expand_request_schema.sql"
const roomEquipmentMigration = "00007_move_room_equipment_to_access.sql"
const roomRemarksMigration = "00008_move_access_remarks_to_rooms.sql"
const buildingCodeMigration = "00009_drop_building_code.sql"
const roomRuleRoleMigration = "00010_drop_room_rule_role.sql"
const externalIdentitiesMigration = "00011_drop_external_identities.sql"
const sharedRequestDetailsMigration = "00012_share_request_details.sql"
const locationRemarksMigration = "00013_move_request_purpose_and_add_location_remarks.sql"
const roomCodeMigration = "00015_drop_room_code.sql"

const (
	migrationUserID      = "11111111-1111-4111-8111-111111111111"
	migrationRoomID      = "22222222-2222-4222-8222-222222222222"
	migrationRequestID   = "33333333-3333-4333-8333-333333333333"
	migrationMissingID   = "44444444-4444-4444-8444-444444444444"
	migrationProjectID   = "55555555-5555-4555-8555-555555555555"
	migrationEquipmentID = "66666666-6666-4666-8666-666666666666"
)

func execSQL(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func wantSQLError(t *testing.T, pool *pgxpool.Pool, code, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != code {
		t.Fatalf("want SQLSTATE %s, got %v", code, err)
	}
}

func seedMigrationResources(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	execSQL(t, pool, `INSERT INTO users (id, student_id, first_name, last_name, email, phone, role, active, created_at, updated_at)
		VALUES ('`+migrationUserID+`', '6500000021', 'First', 'Last', '6500000021@student.chula.ac.th', '0123', 'ADMIN', false,
		'2026-01-02 03:04:05', '2026-01-03 03:04:05');
		INSERT INTO buildings (id, name) VALUES ('`+migrationRoomID+`', 'Building');
		INSERT INTO rooms (id, building_id, name, created_at) VALUES ('`+migrationRoomID+`', '`+migrationRoomID+`', 'Room', '2026-01-02 03:04:05')`)
}

// Compare schema behavior independently of column order and recreated OIDs.
func schemaDefinition(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var definition string
	err := pool.QueryRow(context.Background(), `SELECT string_agg(line, E'\n' ORDER BY line) FROM (
		SELECT concat_ws('|', 'column', c.relname, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull,
			COALESCE(pg_get_expr(d.adbin, d.adrelid), '')) AS line
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
		LEFT JOIN pg_attrdef d ON d.adrelid = c.oid AND d.adnum = a.attnum
		WHERE n.nspname = current_schema() AND c.relkind = 'r'
		UNION ALL
		SELECT concat_ws('|', 'constraint', c.relname, k.conname, pg_get_constraintdef(k.oid))
		FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema()
		UNION ALL
		SELECT concat_ws('|', 'index', tablename, indexname, indexdef) FROM pg_indexes WHERE schemaname = current_schema()
		UNION ALL
		SELECT concat_ws('|', 'enum', t.typname, e.enumsortorder, e.enumlabel)
		FROM pg_enum e JOIN pg_type t ON t.oid = e.enumtypid
		JOIN pg_namespace n ON n.oid = t.typnamespace WHERE n.nspname = current_schema()
	) definitions`).Scan(&definition)
	if err != nil {
		t.Fatal(err)
	}
	return definition
}

func TestRoomCodeMigrationUpgradeAndRollback(t *testing.T) {
	pool := testPoolAtVersion(t, 14)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `INSERT INTO projects (id, code, name) VALUES ($1, '1001', 'Project')`, migrationProjectID)
	execSQL(t, pool, `UPDATE rooms SET code = 'E3-305' WHERE id = $1`, migrationRoomID)
	before := schemaDefinition(t, pool)

	if err := applyMigration(t, pool, roomCodeMigration, "Up"); err == nil || !strings.Contains(err.Error(), "would discard room codes") {
		t.Fatalf("expected room code guard error, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE code = 'E3-305'`, 1)

	execSQL(t, pool, `UPDATE rooms SET code = NULL WHERE id = $1`, migrationRoomID)
	if err := applyMigration(t, pool, roomCodeMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT code FROM rooms`)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Room'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '1001'`, 1)
	if err := applyMigration(t, pool, roomCodeMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE code IS NULL`, 1)
	if after := schemaDefinition(t, pool); after != before {
		t.Fatal("rollback schema differs from migration 00014")
	}
}

func TestRequestSchemaMigrationUpgradeAndRollback(t *testing.T) {
	pool := testPoolAtVersion(t, 4)
	ctx := context.Background()
	seedMigrationResources(t, pool)
	execSQL(t, pool, `INSERT INTO audit_logs (id, actor_user_id, action, entity_type, created_at)
		VALUES ('`+migrationUserID+`', '`+migrationUserID+`', 'TEST', 'user', '2026-01-02 03:04:05');
		INSERT INTO oauth_states (state_hash, verifier, expires_at) VALUES (decode('01', 'hex'), 'preserved-verifier', now() + interval '1 hour');
		INSERT INTO room_opening_hours (id, room_id, day_of_week) VALUES (gen_random_uuid(), '`+migrationRoomID+`', 1);
		INSERT INTO room_hour_overrides (id, room_id, override_date) VALUES (gen_random_uuid(), '`+migrationRoomID+`', '2026-01-02')`)
	before := schemaDefinition(t, pool)
	if err := applyMigration(t, pool, requestSchemaMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	u, err := NewUsers(pool).FindUserByID(ctx, migrationUserID)
	if err != nil || u.ID != migrationUserID || u.FirstName != "First" || u.LastName != "Last" ||
		u.Email != "6500000021@student.chula.ac.th" || u.StudentID != "6500000021" || u.Role != user.RoleAdmin || u.Active {
		t.Fatalf("user changed during upgrade: %+v %v", u, err)
	}
	var phone string
	var title *string
	if err := pool.QueryRow(ctx, `SELECT phone, title FROM users WHERE id = $1`, migrationUserID).Scan(&phone, &title); err != nil || phone != "0123" || title != nil {
		t.Fatalf("profile changed during upgrade: phone=%q title=%v err=%v", phone, title, err)
	}
	wantCreated := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, table := range []string{"users", "rooms", "audit_logs"} {
		var created time.Time
		if err := pool.QueryRow(ctx, `SELECT created_at FROM `+table).Scan(&created); err != nil || !created.Equal(wantCreated) {
			t.Fatalf("%s UTC conversion: %v %v", table, created, err)
		}
	}
	var updated time.Time
	var roomUpdated *time.Time
	if err := pool.QueryRow(ctx, `SELECT users.updated_at, rooms.updated_at FROM users CROSS JOIN rooms`).Scan(&updated, &roomUpdated); err != nil ||
		!updated.Equal(wantCreated.Add(24*time.Hour)) || roomUpdated != nil {
		t.Fatalf("updated timestamps: %v %v %v", updated, roomUpdated, err)
	}
	for _, table := range []string{"buildings", "rooms", "room_opening_hours", "room_hour_overrides", "audit_logs"} {
		var count int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s not preserved: count=%d err=%v", table, count, err)
		}
	}
	wantSQLError(t, pool, "23505", `INSERT INTO users (id, email) VALUES (gen_random_uuid(), ' 6500000021@STUDENT.CHULA.AC.TH ')`)
	if err := applyMigration(t, pool, requestSchemaMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if after := schemaDefinition(t, pool); after != before {
		t.Fatalf("rollback schema differs from migration 00004\nbefore:\n%s\nafter:\n%s", before, after)
	}
	for _, table := range []string{"users", "rooms", "audit_logs"} {
		var created string
		if err := pool.QueryRow(ctx, `SELECT created_at::text FROM `+table).Scan(&created); err != nil || created != "2026-01-02 03:04:05" {
			t.Fatalf("%s rollback timestamp: %q %v", table, created, err)
		}
	}
	if err := applyMigration(t, pool, requestSchemaMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	verifier, found, err := NewOAuthStates(pool).Consume(ctx, []byte{1})
	if err != nil || !found || verifier != "preserved-verifier" {
		t.Fatalf("OAuth state lost during round trip: %q %t %v", verifier, found, err)
	}
}

func TestRequestSchemaMigrationUpGuards(t *testing.T) {
	for _, table := range []string{"booking_requests", "booking_occurrences", "room_rules", "duplicate_opening_hours"} {
		t.Run(table, func(t *testing.T) {
			pool := testPoolAtVersion(t, 4)
			seedMigrationResources(t, pool)
			switch table {
			case "booking_requests", "booking_occurrences":
				execSQL(t, pool, `INSERT INTO booking_requests (id, requester_id, booking_type) VALUES ('`+migrationRequestID+`', '`+migrationUserID+`', 'ONE_DAY')`)
				if table == "booking_occurrences" {
					execSQL(t, pool, `INSERT INTO booking_occurrences (id, booking_request_id, room_id, start_at, end_at)
						VALUES (gen_random_uuid(), '`+migrationRequestID+`', '`+migrationRoomID+`', now(), now() + interval '1 hour')`)
				}
			case "room_rules":
				execSQL(t, pool, `INSERT INTO room_rules (id, room_id, rule_type, value) VALUES (gen_random_uuid(), '`+migrationRoomID+`', 'LEGACY', 'preserve')`)
			case "duplicate_opening_hours":
				execSQL(t, pool, `INSERT INTO room_opening_hours (id, room_id, day_of_week) VALUES
					(gen_random_uuid(), '`+migrationRoomID+`', 1), (gen_random_uuid(), '`+migrationRoomID+`', 1)`)
			}
			before := schemaDefinition(t, pool)
			err := applyMigration(t, pool, requestSchemaMigration, "Up")
			var pgErr *pgconn.PgError
			wantCode := "P0001"
			if table == "duplicate_opening_hours" {
				wantCode = "23505"
			}
			if !errors.As(err, &pgErr) || pgErr.Code != wantCode {
				t.Fatalf("expected atomic upgrade refusal (%s), got %v", wantCode, err)
			}
			if schemaDefinition(t, pool) != before {
				t.Fatal("failed upgrade changed schema")
			}
			checkTable, wantCount := table, 1
			if table == "duplicate_opening_hours" {
				checkTable, wantCount = "room_opening_hours", 2
			}
			var count int
			if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+checkTable).Scan(&count); err != nil || count != wantCount {
				t.Fatalf("failed upgrade lost rows: %d %v", count, err)
			}
		})
	}
}

const insertRequestSQL = `INSERT INTO requests (id, requester_id, request_type, status,
	contact_title, contact_first_name, contact_last_name, contact_student_id, contact_year,
	contact_department, contact_group, contact_phone, contact_email)
	VALUES ($1, $2, $3, $4, 'Mx', 'Contact', 'Person', '6500000021', 3, 'Engineering', 'Club', '0123', 'contact@example.test')`

func TestRequestSchemaStatusAndDefaults(t *testing.T) {
	pool := testPool(t)
	seedMigrationResources(t, pool)
	ctx := context.Background()
	for _, requestType := range []string{"LOCATION", "EQUIPMENT", "PARKING", "ROUTE_CHANGE", "OTHER"} {
		t.Run(requestType, func(t *testing.T) {
			for _, status := range []any{nil, "PENDING", "APPROVED", "CANCELLED"} {
				valid := requestType == "OTHER" && status == nil || requestType != "OTHER" && status != nil
				if valid {
					execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, requestType, status)
					execSQL(t, pool, `DELETE FROM requests`)
				} else {
					wantSQLError(t, pool, "23514", insertRequestSQL, migrationRequestID, migrationUserID, requestType, status)
				}
			}
		})
	}
	wantSQLError(t, pool, "22P02", insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "REJECTED")
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "PENDING")
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ('`+migrationRequestID+`', 'ONE_DAY');
		INSERT INTO location_request_rooms (id, location_request_id, room_id)
		VALUES ('`+migrationRequestID+`', '`+migrationRequestID+`', '`+migrationRoomID+`');
		INSERT INTO location_request_occurrences (id, location_request_room_id, start_at, end_at)
		VALUES ('`+migrationRequestID+`', '`+migrationRequestID+`', now(), now() + interval '1 hour');
		INSERT INTO projects (id, code, name) VALUES ('`+migrationProjectID+`', 'PROJECT', 'Project');
		INSERT INTO borrowable_equipment (id, name, unit) VALUES ('`+migrationEquipmentID+`', 'Microphone', 'piece')`)
	for _, table := range []string{"projects", "borrowable_equipment", "requests", "location_request_occurrences"} {
		var created, updated time.Time
		if err := pool.QueryRow(ctx, `SELECT created_at, updated_at FROM `+table).Scan(&created, &updated); err != nil || created.IsZero() || !created.Equal(updated) || time.Since(created).Abs() > time.Minute {
			t.Fatalf("%s timestamp defaults: %v %v %v", table, created, updated, err)
		}
		for _, column := range []string{"created_at", "updated_at"} {
			wantSQLError(t, pool, "23502", `UPDATE `+table+` SET `+column+` = NULL`)
		}
	}
	var submitted time.Time
	if err := pool.QueryRow(ctx, `SELECT submitted_at FROM requests`).Scan(&submitted); err != nil || submitted.IsZero() || time.Since(submitted).Abs() > time.Minute {
		t.Fatalf("submitted_at default: %v %v", submitted, err)
	}
	wantSQLError(t, pool, "23502", `UPDATE requests SET submitted_at = NULL`)
	var equipment []string
	if err := pool.QueryRow(ctx, `SELECT requested_equipment FROM location_request_occurrences`).Scan(&equipment); err != nil || equipment == nil || len(equipment) != 0 {
		t.Fatalf("requested equipment array default: %v %v", equipment, err)
	}
	wantSQLError(t, pool, "23502", `UPDATE location_request_occurrences SET requested_equipment = NULL`)
	// Defaults do not act as update triggers.
	execSQL(t, pool, `UPDATE projects SET updated_at = '2000-01-01T00:00:00Z'; UPDATE projects SET name = 'Changed'`)
	var maintained bool
	if err := pool.QueryRow(ctx, `SELECT updated_at = '2000-01-01T00:00:00Z'::timestamptz FROM projects`).Scan(&maintained); err != nil || !maintained {
		t.Fatalf("unexpected updated_at trigger: %t %v", maintained, err)
	}
}

func TestRoomEquipmentMovesToRoleAccess(t *testing.T) {
	pool := testPoolAtVersion(t, 6)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `UPDATE rooms SET equipment = ARRAY['Projector']`)
	if err := applyMigration(t, pool, roomEquipmentMigration, "Up"); err == nil || !strings.Contains(err.Error(), "requires reviewed room access") {
		t.Fatalf("wanted a guard for shared equipment with no eligible roles, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE equipment = ARRAY['Projector']`, 1)
	execSQL(t, pool, `INSERT INTO room_access (room_id, role, equipment)
		VALUES ($1, 'USER_A', NULL), ($1, 'USER_B', '{}'::text[])`, migrationRoomID)
	if err := applyMigration(t, pool, roomEquipmentMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT equipment FROM rooms`)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE role = 'USER_A' AND equipment = ARRAY['Projector']`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE role = 'USER_B' AND equipment = '{}'::text[]`, 1)

	if err := applyMigration(t, pool, roomEquipmentMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE equipment = '{}'::text[]`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE role = 'USER_A' AND equipment = ARRAY['Projector']`, 1)
}

func TestAccessRemarksMoveToRooms(t *testing.T) {
	pool := testPoolAtVersion(t, 7)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `
		INSERT INTO rooms (id, building_id, name, remark)
		SELECT gen_random_uuid(), b.id, notes.name, notes.remark
		FROM buildings b CROSS JOIN (VALUES
			('Access only', NULL), ('Both notes', 'Renovation'),
			('Same note', 'Bring ID'), ('Blank note', NULL)
		) AS notes(name, remark);

		INSERT INTO room_access (room_id, role, remark)
		SELECT r.id, notes.role::user_role, notes.remark
		FROM rooms r JOIN (VALUES
			('Access only', 'USER_B', 'Guest access only'),
			('Both notes', 'USER_A', 'Different weekend fee'),
			('Both notes', 'USER_B', 'Weekend fee'),
			('Same note', 'USER_A', 'Bring ID'),
			('Same note', 'USER_B', 'Bring ID'),
			('Blank note', 'USER_B', E' \n ')
		) AS notes(name, role, remark) ON notes.name = r.name`)
	if err := applyMigration(t, pool, roomRemarksMigration, "Up"); err == nil || !strings.Contains(err.Error(), "conflicting access remarks for room") {
		t.Fatalf("wanted conflicting access remarks to block migration, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Access only' AND remark IS NULL`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE remark = 'Different weekend fee'`, 1)

	execSQL(t, pool, `UPDATE room_access SET remark = 'Weekend fee' WHERE remark = 'Different weekend fee'`)
	if err := applyMigration(t, pool, roomRemarksMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT remark FROM room_access`)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Access only' AND remark = 'Guest access only'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Both notes' AND remark = E'Renovation\n\nWeekend fee'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Same note' AND remark = 'Bring ID'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Blank note' AND remark IS NULL`, 1)

	if err := applyMigration(t, pool, roomRemarksMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM room_access WHERE remark IS NOT NULL`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE name = 'Both notes' AND remark = E'Renovation\n\nWeekend fee'`, 1)
}

func TestBuildingCodeRemoval(t *testing.T) {
	pool := testPoolAtVersion(t, 8)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `UPDATE buildings SET code = 'ENG 3'`)
	if err := applyMigration(t, pool, buildingCodeMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT code FROM buildings`)
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE id = '`+migrationRoomID+`' AND name = 'Building'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM rooms WHERE id = '`+migrationRoomID+`'
		AND building_id = '`+migrationRoomID+`' AND name = 'Room'`, 1)
	if err := applyMigration(t, pool, buildingCodeMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM buildings WHERE id = '`+migrationRoomID+`' AND code IS NULL`, 1)
}

func TestRoomRulesBecomeShared(t *testing.T) {
	pool := testPoolAtVersion(t, 9)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `INSERT INTO room_access (room_id, role) VALUES ($1, 'USER_A')`, migrationRoomID)
	execSQL(t, pool, `INSERT INTO room_rules (id, room_id, role, description, active) VALUES
		(gen_random_uuid(), $1, NULL, 'Return the key', true),
		(gen_random_uuid(), $1, 'USER_A', 'Return the key', false),
		(gen_random_uuid(), $1, 'USER_A', 'Ask staff', true)`, migrationRoomID)

	snapshot := func() string {
		t.Helper()
		var result string
		err := pool.QueryRow(context.Background(), `SELECT
			jsonb_agg(jsonb_build_array(id, room_id, description, active) ORDER BY id)::text
			FROM room_rules`).Scan(&result)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	before := snapshot()
	if err := applyMigration(t, pool, roomRuleRoleMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT role FROM room_rules`)
	if got := snapshot(); got != before {
		t.Fatalf("room rules changed after migration: %s", got)
	}

	if err := applyMigration(t, pool, roomRuleRoleMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM room_rules WHERE role IS NULL`, 3)
	wantSQLError(t, pool, "23503", `UPDATE room_rules SET role = 'USER_B'`)
	if got := snapshot(); got != before {
		t.Fatalf("room rules changed after rollback: %s", got)
	}
}

func TestExternalIdentitiesRemoval(t *testing.T) {
	pool := testPoolAtVersion(t, 10)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES ($1, $2, 'google', 'subject')`, migrationRequestID, migrationUserID)
	execSQL(t, pool, `INSERT INTO oauth_states (state_hash, verifier, expires_at)
		VALUES (decode('01', 'hex'), 'preserved-verifier', now() + interval '1 hour')`)

	snapshot := func() string {
		t.Helper()
		var result string
		err := pool.QueryRow(context.Background(), `SELECT jsonb_build_array(
			(SELECT jsonb_agg(to_jsonb(u) ORDER BY id) FROM users u),
			(SELECT jsonb_agg(to_jsonb(s) ORDER BY state_hash) FROM oauth_states s))::text`).Scan(&result)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	beforeData, beforeSchema := snapshot(), schemaDefinition(t, pool)
	if err := applyMigration(t, pool, externalIdentitiesMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42P01", `SELECT * FROM external_identities`)
	if got := snapshot(); got != beforeData {
		t.Fatalf("users or OAuth states changed after migration: %s", got)
	}

	if err := applyMigration(t, pool, externalIdentitiesMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != beforeSchema {
		t.Fatal("rollback did not restore the original schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM external_identities`, 0)
	if got := snapshot(); got != beforeData {
		t.Fatalf("users or OAuth states changed after rollback: %s", got)
	}

	execSQL(t, pool, `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES ($1, $2, 'google', 'subject')`, migrationRequestID, migrationUserID)
	wantSQLError(t, pool, "23505", `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES ($1, $2, 'google', 'another-subject')`, migrationRequestID, migrationUserID)
	wantSQLError(t, pool, "23505", `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES (gen_random_uuid(), $1, 'google', 'subject')`, migrationUserID)
	wantSQLError(t, pool, "23503", `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES (gen_random_uuid(), $1, 'google', 'missing')`, migrationMissingID)
	for _, column := range []string{"id", "user_id", "provider", "provider_user_id"} {
		wantSQLError(t, pool, "23502", `UPDATE external_identities SET `+column+` = NULL`)
	}
	if err := applyMigration(t, pool, externalIdentitiesMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42P01", `SELECT * FROM external_identities`)
}

func TestExternalIdentitiesRemovalPreservesDependencies(t *testing.T) {
	pool := testPoolAtVersion(t, 10)
	seedMigrationResources(t, pool)
	execSQL(t, pool, `INSERT INTO external_identities (id, user_id, provider, provider_user_id)
		VALUES (gen_random_uuid(), $1, 'google', 'subject')`, migrationUserID)
	execSQL(t, pool, `CREATE VIEW identity_providers AS SELECT provider FROM external_identities`)
	before := schemaDefinition(t, pool)
	err := applyMigration(t, pool, externalIdentitiesMigration, "Up")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "2BP01" {
		t.Fatalf("expected dependent-object refusal, got %v", err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("failed migration changed schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM external_identities`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM identity_providers WHERE provider = 'google'`, 1)
}

func TestExternalIdentitiesAbsentFromLatestSchema(t *testing.T) {
	pool := testPool(t)
	wantSQLError(t, pool, "42P01", `SELECT * FROM external_identities`)
}

func TestSharedRequestDetailsUpgradeAndRollback(t *testing.T) {
	pool := testPoolAtVersion(t, 11)
	seedMigrationResources(t, pool)
	const parkingID = "77777777-7777-4777-8777-777777777777"
	const otherID = "88888888-8888-4888-8888-888888888888"
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "APPROVED")
	execSQL(t, pool, insertRequestSQL, parkingID, migrationUserID, "PARKING", "PENDING")
	execSQL(t, pool, insertRequestSQL, otherID, migrationUserID, "OTHER", nil)
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type, purpose) VALUES
		($1, 'ONE_DAY', 'Room purpose'), ($2, 'ONE_DAY', 'Mismatched purpose')`, migrationRequestID, otherID)
	execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES ($1, 'Parking area')`, migrationRoomID)
	execSQL(t, pool, `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at, purpose)
		VALUES ($1, $2, 'AA 1', now(), now() + interval '1 hour', 'Parking purpose')`, parkingID, migrationRoomID)
	execSQL(t, pool, `INSERT INTO location_request_occurrences (id, location_request_id, room_id, start_at, end_at, attendee_count)
		VALUES (gen_random_uuid(), $1, $2, now(), now() + interval '1 hour', 21)`, migrationRequestID, migrationRoomID)
	before := schemaDefinition(t, pool)
	if err := applyMigration(t, pool, sharedRequestDetailsMigration, "Up"); err == nil || !strings.Contains(err.Error(), "match its request type") {
		t.Fatalf("expected upgrade to refuse mismatched purpose, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests WHERE purpose = 'Mismatched purpose'`, 1)
	execSQL(t, pool, `DELETE FROM location_requests WHERE request_id = $1`, otherID)
	if err := applyMigration(t, pool, sharedRequestDetailsMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE organization_type IS NULL AND attendee_count IS NULL`, 3)
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE (request_type = 'LOCATION' AND purpose = 'Room purpose')
		OR (request_type = 'PARKING' AND purpose = 'Parking purpose') OR (request_type = 'OTHER' AND purpose IS NULL)`, 3)
	wantSQLError(t, pool, "42703", `SELECT purpose FROM location_requests`)
	wantSQLError(t, pool, "42703", `SELECT purpose FROM parking_requests`)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences WHERE attendee_count = 21`, 1)

	for _, guard := range []struct{ set, clear string }{
		{`UPDATE requests SET organization_type = 'PROJECT' WHERE request_type = 'LOCATION'`, `UPDATE requests SET organization_type = NULL`},
		{`UPDATE requests SET attendee_count = 0 WHERE request_type = 'LOCATION'`, `UPDATE requests SET attendee_count = NULL`},
		{`UPDATE requests SET purpose = 'New purpose' WHERE request_type = 'OTHER'`, `UPDATE requests SET purpose = NULL WHERE request_type = 'OTHER'`},
	} {
		execSQL(t, pool, guard.set)
		if err := applyMigration(t, pool, sharedRequestDetailsMigration, "Down"); err == nil || !strings.Contains(err.Error(), "would discard") {
			t.Fatalf("expected rollback to protect %q, got %v", guard.set, err)
		}
		execSQL(t, pool, guard.clear)
	}

	execSQL(t, pool, `UPDATE requests SET purpose = 'Updated parking purpose' WHERE request_type = 'PARKING'`)
	if err := applyMigration(t, pool, sharedRequestDetailsMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the original schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests WHERE purpose = 'Room purpose'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM parking_requests WHERE purpose = 'Updated parking purpose'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences WHERE attendee_count = 21`, 1)
}

func TestLocationRemarksUpgradeAndRollback(t *testing.T) {
	pool := testPoolAtVersion(t, 12)
	seedMigrationResources(t, pool)
	const parkingID = "77777777-7777-4777-8777-777777777777"
	const otherID = "88888888-8888-4888-8888-888888888888"
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "APPROVED")
	execSQL(t, pool, insertRequestSQL, parkingID, migrationUserID, "PARKING", "PENDING")
	execSQL(t, pool, insertRequestSQL, otherID, migrationUserID, "OTHER", nil)
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, migrationRequestID)
	execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES ($1, 'Parking area')`, migrationRoomID)
	execSQL(t, pool, `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at)
		VALUES ($1, $2, 'AA 1', now(), now() + interval '1 hour')`, parkingID, migrationRoomID)
	execSQL(t, pool, `INSERT INTO location_request_occurrences (id, location_request_id, room_id, start_at, end_at, remark)
		VALUES (gen_random_uuid(), $1, $2, now(), now() + interval '1 hour', E'Old AC\nOld AD')`, migrationRequestID, migrationRoomID)
	execSQL(t, pool, `UPDATE requests SET purpose = 'Room purpose', organization_type = 'PROJECT', attendee_count = 21 WHERE id = $1`, migrationRequestID)
	execSQL(t, pool, `UPDATE requests SET purpose = 'Parking purpose' WHERE id = $1`, parkingID)
	execSQL(t, pool, `UPDATE requests SET purpose = 'Unmapped purpose' WHERE id = $1`, otherID)

	before := schemaDefinition(t, pool)
	if err := applyMigration(t, pool, locationRemarksMigration, "Up"); err == nil || !strings.Contains(err.Error(), "requires a matching") {
		t.Fatalf("expected upgrade to protect an unmapped purpose, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE purpose = 'Unmapped purpose'`, 1)
	execSQL(t, pool, `UPDATE requests SET purpose = NULL WHERE id = $1`, otherID)
	if err := applyMigration(t, pool, locationRemarksMigration, "Up"); err != nil {
		t.Fatal(err)
	}
	wantSQLError(t, pool, "42703", `SELECT purpose FROM requests`)
	assertImportCount(t, pool, `SELECT count(*) FROM location_requests WHERE purpose = 'Room purpose'
		AND NOT requests_extended_hours AND extended_hours_remark IS NULL AND remark IS NULL`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM parking_requests WHERE purpose = 'Parking purpose'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM location_request_occurrences WHERE remark = E'Old AC\nOld AD'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE organization_type = 'PROJECT' AND attendee_count = 21`, 1)

	execSQL(t, pool, `UPDATE location_requests SET remark = 'General remark'`)
	for _, remark := range []any{nil, "", " \t\r\n"} {
		wantSQLError(t, pool, "23514", `UPDATE location_requests SET requests_extended_hours = true, extended_hours_remark = $1`, remark)
	}
	if err := applyMigration(t, pool, locationRemarksMigration, "Down"); err == nil || !strings.Contains(err.Error(), "would discard") {
		t.Fatalf("expected rollback to protect a general remark, got %v", err)
	}
	execSQL(t, pool, `UPDATE location_requests SET remark = NULL, requests_extended_hours = true,
		extended_hours_remark = 'เก็บอุปกรณ์เสร็จเวลา 20:30'`)
	if err := applyMigration(t, pool, locationRemarksMigration, "Down"); err == nil || !strings.Contains(err.Error(), "would discard") {
		t.Fatalf("expected rollback to protect an extended-hours remark, got %v", err)
	}
	execSQL(t, pool, `UPDATE location_requests SET requests_extended_hours = false, extended_hours_remark = NULL`)
	if err := applyMigration(t, pool, locationRemarksMigration, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the version 00012 schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM requests WHERE (request_type = 'LOCATION' AND purpose = 'Room purpose')
		OR (request_type = 'PARKING' AND purpose = 'Parking purpose') OR (request_type = 'OTHER' AND purpose IS NULL)`, 3)
}

func TestEquipmentPurposeAndParkingRemarkMigration(t *testing.T) {
	pool := testPoolAtVersion(t, 18)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_B')`, migrationUserID)
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "EQUIPMENT", "PENDING")
	execSQL(t, pool, insertRequestSQL, migrationMissingID, migrationUserID, "PARKING", "APPROVED")
	execSQL(t, pool, `INSERT INTO equipment_requests (request_id, pickup_at, return_at, remark)
		VALUES ($1, now(), now() + interval '1 hour', 'Return to storage')`, migrationRequestID)
	execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES ($1, 'Parking area')`, migrationRoomID)
	execSQL(t, pool, `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at, purpose)
		VALUES ($1, $2, 'AA 1', now(), now() + interval '1 hour', 'Deliver equipment')`, migrationMissingID, migrationRoomID)
	before := schemaDefinition(t, pool)

	const migrationName = "00019_add_equipment_purpose_and_parking_remark.sql"
	if err := applyMigration(t, pool, migrationName, "Up"); err != nil {
		t.Fatal(err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM equipment_requests
		WHERE purpose IS NULL AND remark = 'Return to storage'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM parking_requests
		WHERE remark IS NULL AND purpose = 'Deliver equipment'`, 1)

	execSQL(t, pool, `UPDATE equipment_requests SET purpose = 'Club workshop'`)
	execSQL(t, pool, `UPDATE parking_requests SET remark = 'Use the side gate'`)
	if err := applyMigration(t, pool, migrationName, "Down"); err == nil ||
		!strings.Contains(err.Error(), "would discard equipment request purposes") {
		t.Fatalf("expected rollback to protect equipment purpose, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM equipment_requests WHERE purpose = 'Club workshop'`, 1)
	execSQL(t, pool, `UPDATE equipment_requests SET purpose = NULL`)
	if err := applyMigration(t, pool, migrationName, "Down"); err == nil ||
		!strings.Contains(err.Error(), "would discard parking request remarks") {
		t.Fatalf("expected rollback to protect parking remark, got %v", err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM parking_requests WHERE remark = 'Use the side gate'`, 1)

	execSQL(t, pool, `UPDATE parking_requests SET remark = NULL`)
	if err := applyMigration(t, pool, migrationName, "Down"); err != nil {
		t.Fatal(err)
	}
	if schemaDefinition(t, pool) != before {
		t.Fatal("rollback did not restore the version 00018 schema")
	}
	assertImportCount(t, pool, `SELECT count(*) FROM equipment_requests WHERE remark = 'Return to storage'`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM parking_requests WHERE purpose = 'Deliver equipment'`, 1)
}

func TestSharedRequestDetailsAllTypes(t *testing.T) {
	pool := testPool(t)
	seedMigrationResources(t, pool)
	for _, tc := range []struct {
		requestType, organizationType string
		status                        any
		attendeeCount                 int
	}{
		{"LOCATION", "PROJECT", "PENDING", 30},
		{"EQUIPMENT", "ESC69", "PENDING", 0},
		{"PARKING", "CLUB", "PENDING", 1},
		{"ROUTE_CHANGE", "ESC69", "PENDING", 8},
		{"OTHER", "CLUB", nil, 3},
	} {
		t.Run(tc.requestType, func(t *testing.T) {
			execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, tc.requestType, tc.status)
			execSQL(t, pool, `UPDATE requests SET organization_type = $1, attendee_count = $2`, tc.organizationType, tc.attendeeCount)
			var org string
			var count int
			err := pool.QueryRow(context.Background(), `SELECT organization_type, attendee_count FROM requests`).Scan(&org, &count)
			if err != nil || org != tc.organizationType || count != tc.attendeeCount {
				t.Fatalf("shared details = %q, %d (%v)", org, count, err)
			}
			wantSQLError(t, pool, "23514", `UPDATE requests SET organization_type = 'UNKNOWN'`)
			wantSQLError(t, pool, "23514", `UPDATE requests SET attendee_count = -1`)
			execSQL(t, pool, `DELETE FROM requests`)
		})
	}
}

func TestUserTimestampWritesInNonUTCTimezone(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	if _, err := repo.SeedUsers(ctx, []string{"6500000021"}, user.RoleOS, "student.chula.ac.th"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ResolveGoogleUser(ctx, "6500000021@student.chula.ac.th", "6500000021", "First", "Last"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ResolveGoogleUser(ctx, "john21@student.chula.ac.th", "", "John", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ResolveGoogleUser(ctx, "6600000021@student.chula.ac.th", "6600000021", "Other", "Student"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SeedUsers(ctx, []string{"6600000021"}, user.RoleAdmin, "student.chula.ac.th"); err != nil {
		t.Fatal(err)
	}
	var allCurrent bool
	if err := pool.QueryRow(ctx, `SELECT bool_and(abs(extract(epoch FROM (now() - created_at))) < 60
		AND abs(extract(epoch FROM (now() - updated_at))) < 60) FROM users`).Scan(&allCurrent); err != nil || !allCurrent {
		t.Fatalf("repository timestamps shifted by session timezone: %t %v", allCurrent, err)
	}
}

func TestRequestSchemaKeysAndRequiredFields(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	seedMigrationResources(t, pool)
	wantSQLError(t, pool, "23503", insertRequestSQL, migrationRequestID, migrationMissingID, "LOCATION", "PENDING")
	execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "PENDING")
	wantSQLError(t, pool, "23505", insertRequestSQL, migrationRequestID, migrationUserID, "LOCATION", "PENDING")
	for _, column := range []string{"requester_id", "request_type", "contact_title", "contact_first_name", "contact_last_name",
		"contact_student_id", "contact_year", "contact_department", "contact_group", "contact_phone", "contact_email"} {
		t.Run(column, func(t *testing.T) {
			wantSQLError(t, pool, "23502", `UPDATE requests SET `+column+` = NULL`)
		})
	}
	var noDefault bool
	if err := pool.QueryRow(ctx, `SELECT column_default IS NULL FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'requests' AND column_name = 'status'`).Scan(&noDefault); err != nil || !noDefault {
		t.Fatalf("status must have no default: %t %v", noDefault, err)
	}
	wantSQLError(t, pool, "23503", `UPDATE requests SET project_id = $1`, migrationMissingID)
	execSQL(t, pool, `INSERT INTO projects (id, code, name) VALUES ($1, 'PROJECT', 'Project')`, migrationProjectID)
	execSQL(t, pool, `UPDATE requests SET project_id = $1`, migrationProjectID)
	wantSQLError(t, pool, "23505", `INSERT INTO projects (id, code, name) VALUES (gen_random_uuid(), 'PROJECT', 'Duplicate')`)
	wantSQLError(t, pool, "23503", `DELETE FROM projects WHERE id = $1`, migrationProjectID)
	execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, migrationRequestID)
	wantSQLError(t, pool, "23505", `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, migrationRequestID)
	wantSQLError(t, pool, "23503", `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, migrationMissingID)
	wantSQLError(t, pool, "23503", `INSERT INTO location_request_rooms (location_request_id, room_id) VALUES ($1, $2)`,
		migrationRequestID, migrationMissingID)
	wantSQLError(t, pool, "23503", `INSERT INTO location_request_rooms (location_request_id, room_id) VALUES ($1, $2)`,
		migrationMissingID, migrationRoomID)
	wantSQLError(t, pool, "23503", `INSERT INTO location_request_occurrences
		(id, location_request_room_id, start_at, end_at)
		VALUES (gen_random_uuid(), $1, now(), now())`, migrationMissingID)
	wantSQLError(t, pool, "23503", `DELETE FROM requests WHERE id = $1`, migrationRequestID)
	execSQL(t, pool, `INSERT INTO room_opening_hours (id, room_id, day_of_week) VALUES (gen_random_uuid(), $1, 1)`, migrationRoomID)
	wantSQLError(t, pool, "23505", `INSERT INTO room_opening_hours (id, room_id, day_of_week) VALUES (gen_random_uuid(), $1, 1)`, migrationRoomID)
	wantSQLError(t, pool, "23502", `INSERT INTO room_rules (id, room_id) VALUES (gen_random_uuid(), $1)`, migrationRoomID)
	wantSQLError(t, pool, "23502", `INSERT INTO room_rules (id, room_id, description, active) VALUES (gen_random_uuid(), $1, 'Rule', NULL)`, migrationRoomID)

	// Exercise each subtype using a correctly typed parent.
	for _, requestType := range []string{"EQUIPMENT", "PARKING", "ROUTE_CHANGE", "OTHER"} {
		var requestID string
		if err := pool.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&requestID); err != nil {
			t.Fatal(err)
		}
		var status any = "PENDING"
		if requestType == "OTHER" {
			status = nil
		}
		execSQL(t, pool, insertRequestSQL, requestID, migrationUserID, requestType, status)
		switch requestType {
		case "EQUIPMENT":
			execSQL(t, pool, `INSERT INTO borrowable_equipment (id, name, unit) VALUES ($1, 'Microphone', 'piece')`, migrationEquipmentID)
			wantSQLError(t, pool, "23505", `INSERT INTO borrowable_equipment (id, name, unit) VALUES (gen_random_uuid(), 'Microphone', 'piece')`)
			execSQL(t, pool, `INSERT INTO equipment_requests (request_id, pickup_at, return_at) VALUES ($1, now(), now())`, requestID)
			execSQL(t, pool, `INSERT INTO equipment_request_items (request_id, equipment_id, quantity) VALUES ($1, $2, 2)`, requestID, migrationEquipmentID)
			wantSQLError(t, pool, "23505", `INSERT INTO equipment_request_items (request_id, equipment_id, quantity) VALUES ($1, $2, 2)`, requestID, migrationEquipmentID)
			wantSQLError(t, pool, "23503", `INSERT INTO equipment_request_items (request_id, equipment_id, quantity) VALUES ($1, $2, 2)`, requestID, migrationMissingID)
			wantSQLError(t, pool, "23503", `INSERT INTO equipment_request_items (request_id, equipment_id, quantity) VALUES ($1, $2, 2)`, migrationMissingID, migrationEquipmentID)
			wantSQLError(t, pool, "23502", `UPDATE equipment_request_items SET quantity = NULL`)
		case "PARKING":
			execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES ($1, 'Parking')`, migrationRoomID)
			wantSQLError(t, pool, "23505", `INSERT INTO parking_areas (id, name) VALUES (gen_random_uuid(), 'Parking')`)
			wantSQLError(t, pool, "23503", `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at)
				VALUES ($1, $2, 'TEST', now(), now())`, requestID, migrationMissingID)
			execSQL(t, pool, `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at)
				VALUES ($1, $2, 'TEST', now(), now())`, requestID, migrationRoomID)
		case "ROUTE_CHANGE":
			execSQL(t, pool, `INSERT INTO route_change_requests (request_id, start_at, end_at, route_description) VALUES ($1, now(), now(), 'Route')`, requestID)
		case "OTHER":
			execSQL(t, pool, `INSERT INTO other_requests (request_id, subject, description) VALUES ($1, 'Subject', 'Description')`, requestID)
		}
	}
	for _, index := range []string{"requests_requester_id_submitted_at_idx", "requests_request_type_status_idx",
		"location_request_occurrences_room_time_idx", "location_request_rooms_room_id_idx", "oauth_states_expires_at_idx"} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1)`, index).Scan(&exists); err != nil || !exists {
			t.Fatalf("missing index %s: %v", index, err)
		}
	}
}

func TestRequestSchemaMigrationDownGuards(t *testing.T) {
	for _, table := range []string{"external_identities", "projects", "borrowable_equipment", "parking_areas", "requests",
		"location_requests", "location_request_occurrences", "equipment_requests", "equipment_request_items",
		"parking_requests", "route_change_requests", "other_requests", "room_rules", "users"} {
		t.Run(table, func(t *testing.T) {
			pool := testPoolAtVersion(t, 5)
			seedMigrationResources(t, pool)
			switch table {
			case "external_identities":
				execSQL(t, pool, `INSERT INTO external_identities (id, user_id, provider, provider_user_id) VALUES (gen_random_uuid(), $1, 'google', 'subject')`, migrationUserID)
			case "projects":
				execSQL(t, pool, `INSERT INTO projects (id, code, name) VALUES (gen_random_uuid(), 'PROJECT', 'Project')`)
			case "borrowable_equipment":
				execSQL(t, pool, `INSERT INTO borrowable_equipment (id, name, unit) VALUES (gen_random_uuid(), 'Microphone', 'piece')`)
			case "parking_areas":
				execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES (gen_random_uuid(), 'Parking')`)
			case "room_rules":
				execSQL(t, pool, `INSERT INTO room_rules (id, room_id, description) VALUES (gen_random_uuid(), $1, 'Rule')`, migrationRoomID)
			case "users":
				execSQL(t, pool, `UPDATE users SET title = 'Mx'`)
			default:
				requestType := "LOCATION"
				switch table {
				case "equipment_requests", "equipment_request_items":
					requestType = "EQUIPMENT"
				case "parking_requests":
					requestType = "PARKING"
				case "route_change_requests":
					requestType = "ROUTE_CHANGE"
				case "other_requests":
					requestType = "OTHER"
				}
				var status any = "PENDING"
				if requestType == "OTHER" {
					status = nil
				}
				execSQL(t, pool, insertRequestSQL, migrationRequestID, migrationUserID, requestType, status)
				switch table {
				case "location_requests", "location_request_occurrences":
					execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, migrationRequestID)
					if table == "location_request_occurrences" {
						execSQL(t, pool, `INSERT INTO location_request_occurrences (id, location_request_id, room_id, start_at, end_at)
							VALUES (gen_random_uuid(), $1, $2, now(), now())`, migrationRequestID, migrationRoomID)
					}
				case "equipment_requests", "equipment_request_items":
					execSQL(t, pool, `INSERT INTO equipment_requests (request_id, pickup_at, return_at) VALUES ($1, now(), now())`, migrationRequestID)
					if table == "equipment_request_items" {
						execSQL(t, pool, `INSERT INTO borrowable_equipment (id, name, unit) VALUES ($1, 'Microphone', 'piece')`, migrationEquipmentID)
						execSQL(t, pool, `INSERT INTO equipment_request_items (request_id, equipment_id, quantity) VALUES ($1, $2, 1)`, migrationRequestID, migrationEquipmentID)
					}
				case "parking_requests":
					execSQL(t, pool, `INSERT INTO parking_areas (id, name) VALUES ($1, 'Parking')`, migrationRoomID)
					execSQL(t, pool, `INSERT INTO parking_requests (request_id, parking_area_id, license_plate, entry_at, exit_at) VALUES ($1, $2, 'TEST', now(), now())`, migrationRequestID, migrationRoomID)
				case "route_change_requests":
					execSQL(t, pool, `INSERT INTO route_change_requests (request_id, start_at, end_at, route_description) VALUES ($1, now(), now(), 'Route')`, migrationRequestID)
				case "other_requests":
					execSQL(t, pool, `INSERT INTO other_requests (request_id, subject, description) VALUES ($1, 'Subject', 'Description')`, migrationRequestID)
				}
			}
			before := schemaDefinition(t, pool)
			if err := applyMigration(t, pool, requestSchemaMigration, "Down"); err == nil || !strings.Contains(err.Error(), "rollback requires empty") {
				t.Fatalf("expected guarded rollback refusal, got %v", err)
			}
			if schemaDefinition(t, pool) != before {
				t.Fatal("failed rollback changed schema")
			}
			var count int
			if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&count); err != nil || count != 1 {
				t.Fatalf("failed rollback lost rows: %d %v", count, err)
			}
		})
	}
}
