package postgres

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type LocationImportResult struct {
	RequestsAdded, OccurrencesAdded, UsersAdded, AlreadyImported int
	Skipped, Overlaps                                            []LocationImportNote
}

type LocationImportNote struct {
	Row    int
	Reason string
}

type approvedSlot struct {
	booking.LegacySlot
	requestRef string
}

var legacyRoomAliases = map[string]string{
	"eng 100/large meeting room": "eng 100/large meeting",
	"eng 100/โถงชั้น12":          "eng 100/โถงชั้น 12",
	"eng 100/โถงชั้น 1":          "ลานกิจกรรม/โถงตึก 100 ชั้น 1",
	"eng 4/โถงตึก 4 ชั้น 1":      "ลานกิจกรรม/โถงตึก 4 ชั้น 1",
	"eng 3/wellness":             "eng 3/ห้อง wellness",
}

// ImportLocations records a snapshot. Existing source IDs are skipped even if the Sheet changed.
func ImportLocations(ctx context.Context, pool *pgxpool.Pool, tab booking.LegacyLocationTab, domain string, dryRun bool) (LocationImportResult, error) {
	tx, err := beginImport(ctx, pool, dryRun)
	if err != nil {
		return LocationImportResult{}, errors.New("cannot start location import transaction")
	}
	defer tx.Rollback(ctx)
	if !dryRun {
		// Serialize actual imports and keep the approved-room overlap report consistent with writes.
		if _, err := tx.Exec(ctx, `LOCK TABLE requests, location_request_occurrences IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return LocationImportResult{}, errors.New("cannot lock request tables; check applied migrations")
		}
	}
	existing, err := importedLocationIDs(ctx, tx, tab)
	if err != nil {
		return LocationImportResult{}, errors.New("cannot check previously imported requests; check applied migrations")
	}
	rooms, err := readCatalogIndex(ctx, tx, `
		SELECT btrim(b.name) || '/' || btrim(r.name), r.id::text FROM rooms r JOIN buildings b ON b.id = r.building_id
		UNION
		SELECT name, id::text FROM rooms`)
	if err != nil {
		return LocationImportResult{}, errors.New("cannot read the room catalog; run the room import first")
	}
	if len(rooms) == 0 && len(tab.Rows) > 0 {
		return LocationImportResult{}, errors.New("room catalog is empty; run the room import first")
	}
	approved, err := approvedRoomSlots(ctx, tx)
	if err != nil {
		return LocationImportResult{}, errors.New("cannot read approved room reservations")
	}
	result := LocationImportResult{}
	users := make(map[string]string)
	for _, entry := range tab.Rows {
		r := entry.Request
		if existing[r.ID] {
			result.AlreadyImported++
			continue
		}
		if entry.Problem != "" {
			result.Skipped = append(result.Skipped, LocationImportNote{entry.Number, entry.Problem})
			continue
		}
		key := catalogKey(r.Room)
		matches := rooms[key]
		if len(matches) == 0 {
			matches = rooms[legacyRoomAliases[key]]
		}
		if len(matches) != 1 {
			problem := "unknown room (N)"
			if len(matches) > 1 {
				problem = "ambiguous room (N)"
			}
			result.Skipped = append(result.Skipped, LocationImportNote{entry.Number, problem})
			continue
		}
		roomID := matches[0]
		userID, cached := users[r.StudentID]
		if !cached {
			id, added, err := importRequester(ctx, tx, r.StudentID, r.StudentID+"@"+domain, dryRun)
			if err != nil {
				return LocationImportResult{}, fmt.Errorf("cannot resolve requester for Sheet row %d", entry.Number)
			}
			userID = id
			users[r.StudentID] = id
			if added {
				result.UsersAdded++
			}
		}
		if userID == "" {
			result.Skipped = append(result.Skipped, LocationImportNote{entry.Number, "derived Chula email is already linked to a different account"})
			continue
		}
		if !dryRun {
			if err := insertLocation(ctx, tx, r, userID, roomID); err != nil {
				return LocationImportResult{}, fmt.Errorf("cannot insert request and occurrences for Sheet row %d; transaction rolled back", entry.Number)
			}
		}
		if r.Status == "APPROVED" {
			conflicts := overlappingRequests(r.Slots, approved[roomID])
			for _, ref := range conflicts {
				result.Overlaps = append(result.Overlaps, LocationImportNote{entry.Number, "approved room/time overlap with " + ref})
			}
			for _, slot := range r.Slots {
				approved[roomID] = append(approved[roomID], approvedSlot{slot, "Sheet row " + strconv.Itoa(entry.Number)})
			}
		}
		result.RequestsAdded++
		result.OccurrencesAdded += len(r.Slots)
	}
	if err := tx.Commit(ctx); err != nil {
		return LocationImportResult{}, errors.New("cannot commit location import transaction")
	}
	return result, nil
}

func importedLocationIDs(ctx context.Context, tx pgx.Tx, tab booking.LegacyLocationTab) (map[string]bool, error) {
	ids := make([]string, 0, len(tab.Rows))
	for _, entry := range tab.Rows {
		if entry.Request.ID != "" {
			ids = append(ids, entry.Request.ID)
		}
	}
	rows, err := tx.Query(ctx, `SELECT id::text FROM requests WHERE id IN (SELECT unnest($1::text[])::uuid)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result[id] = true
	}
	return result, rows.Err()
}

func importRequester(ctx context.Context, tx pgx.Tx, studentID, email string, dryRun bool) (id string, added bool, err error) {
	const byStudentID = `SELECT id::text FROM users WHERE student_id = $1`
	if err := tx.QueryRow(ctx, byStudentID, studentID).Scan(&id); !errors.Is(err, pgx.ErrNoRows) {
		return id, false, err
	}
	if dryRun {
		var occupied bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE lower(btrim(email)) = $1)`, email).Scan(&occupied); err != nil || occupied {
			return "", false, err
		}
		return "preview", true, nil
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO users (id, student_id, email, role, active)
		VALUES (gen_random_uuid(), $1, $2, 'USER_A', true)
		ON CONFLICT DO NOTHING
		RETURNING id::text`, studentID, email).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err == nil, err
	}
	// A concurrent login or bootstrap may have created the same student during the insert.
	err = tx.QueryRow(ctx, byStudentID, studentID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return id, false, err
}

func insertLocation(ctx context.Context, tx pgx.Tx, r booking.LegacyLocation, userID, roomID string) error {
	args := pgx.StrictNamedArgs{
		"id": r.ID, "user_id": userID, "status": r.Status, "project_code": nullable(r.ProjectCode), "project_name": nullable(r.ProjectName),
		"title": r.Title, "first_name": r.FirstName, "last_name": r.LastName, "student_id": r.StudentID, "year": r.Year,
		"department": r.Department, "group_name": r.Group, "phone": r.Phone, "email": r.Email, "line_id": nullable(r.LineID),
	}
	var timestampColumn, timestampValue string
	if r.SubmittedAt != nil {
		timestampColumn, timestampValue = ", submitted_at", ", @submitted_at"
		args["submitted_at"] = *r.SubmittedAt
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO requests (id, requester_id, request_type, status, project_code, project_name,
			contact_title, contact_first_name, contact_last_name, contact_student_id, contact_year,
			contact_department, contact_group, contact_phone, contact_email, contact_line_id`+timestampColumn+`)
		VALUES (@id::uuid, @user_id::uuid, 'LOCATION', @status::request_status, @project_code, @project_name,
			@title, @first_name, @last_name, @student_id, @year, @department, @group_name, @phone, @email, @line_id`+timestampValue+`)`, args)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO location_requests (request_id, booking_type, purpose, remark)
		VALUES ($1::uuid, $2::booking_type, $3, $4)`,
		r.ID, r.BookingType, nullable(r.Purpose), nullable(r.Remark))
	if err != nil {
		return err
	}
	starts, ends := make([]time.Time, 0, len(r.Slots)), make([]time.Time, 0, len(r.Slots))
	for _, slot := range r.Slots {
		starts = append(starts, slot.Start)
		ends = append(ends, slot.End)
	}
	equipment := r.Equipment
	if equipment == nil {
		equipment = []string{}
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO location_request_occurrences (id, location_request_id, room_id, start_at, end_at, remark, requested_equipment)
		SELECT gen_random_uuid(), $1::uuid, $2::uuid, starts, ends, $3, $4
		FROM unnest($5::timestamptz[], $6::timestamptz[]) AS times(starts, ends)`,
		r.ID, roomID, nullable(r.OccurrenceRemark), equipment, starts, ends)
	return err
}

func approvedRoomSlots(ctx context.Context, tx pgx.Tx) (map[string][]approvedSlot, error) {
	rows, err := tx.Query(ctx, `
		SELECT o.room_id::text, o.location_request_id::text, o.start_at, o.end_at
		FROM location_request_occurrences o JOIN requests r ON r.id = o.location_request_id
		WHERE r.status = 'APPROVED'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]approvedSlot)
	for rows.Next() {
		var roomID, requestID string
		var slot booking.LegacySlot
		if err := rows.Scan(&roomID, &requestID, &slot.Start, &slot.End); err != nil {
			return nil, err
		}
		result[roomID] = append(result[roomID], approvedSlot{slot, "database request " + requestID})
	}
	return result, rows.Err()
}

func overlappingRequests(slots []booking.LegacySlot, approved []approvedSlot) []string {
	// ponytail: scan approved slots within one room for this one-off import. Use an interval index if a room's history grows large.
	refs := make(map[string]bool)
	for _, slot := range slots {
		for _, previous := range approved {
			if slot.Start.Before(previous.End) && previous.Start.Before(slot.End) {
				refs[previous.requestRef] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(refs))
}
