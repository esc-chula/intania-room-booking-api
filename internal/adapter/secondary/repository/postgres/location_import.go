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
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

type LocationImportResult struct {
	RequestsAdded, OccurrencesAdded, UsersAdded, AlreadyImported int
	WeeklyRulesAdded                                             int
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

type approvedWeeklyRule struct {
	booking.LegacyWeeklyRule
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
		if _, err := tx.Exec(ctx, `LOCK TABLE requests, location_request_rooms, location_request_occurrences, location_request_weekly_rules IN SHARE ROW EXCLUSIVE MODE`); err != nil {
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
	approvedWeekly, err := approvedRoomWeeklyRules(ctx, tx)
	if err != nil {
		return LocationImportResult{}, errors.New("cannot read approved weekly room schedules; check applied migrations")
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
				return LocationImportResult{}, fmt.Errorf("cannot insert request and schedule for Sheet row %d; transaction rolled back", entry.Number)
			}
		}
		if r.Status == "APPROVED" {
			conflicts := overlappingRequests(r, approved[roomID], approvedWeekly[roomID])
			for _, ref := range conflicts {
				result.Overlaps = append(result.Overlaps, LocationImportNote{entry.Number, "approved room/time overlap with " + ref})
			}
			ref := "Sheet row " + strconv.Itoa(entry.Number)
			for _, slot := range r.Slots {
				approved[roomID] = append(approved[roomID], approvedSlot{slot, ref})
			}
			if r.WeeklyRule != nil {
				approvedWeekly[roomID] = append(approvedWeekly[roomID], approvedWeeklyRule{*r.WeeklyRule, ref})
			}
		}
		result.RequestsAdded++
		result.OccurrencesAdded += len(r.Slots)
		if r.WeeklyRule != nil {
			result.WeeklyRulesAdded++
		}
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
	equipment := r.Equipment
	if equipment == nil {
		equipment = []string{}
	}
	remark := nullable(r.OccurrenceRemark)
	var requestRoomID string
	err = tx.QueryRow(ctx, `
		INSERT INTO location_request_rooms (location_request_id, room_id, remark, requested_equipment)
		VALUES ($1::uuid, $2::uuid, $3, $4) RETURNING id::text`,
		r.ID, roomID, remark, equipment).Scan(&requestRoomID)
	if err != nil {
		return err
	}
	// Keep the old relationship and details available until the cleanup release.
	if rule := r.WeeklyRule; rule != nil {
		_, err := tx.Exec(ctx, `
			INSERT INTO location_request_weekly_rules
				(location_request_room_id, location_request_id, room_id, start_date, weekdays, start_time, end_time, remark, requested_equipment)
			VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $7, $8, $9)`,
			requestRoomID, r.ID, roomID, rule.StartDate, rule.Weekdays,
			pgtype.Time{Microseconds: rule.StartTime.Microseconds(), Valid: true},
			pgtype.Time{Microseconds: rule.EndTime.Microseconds(), Valid: true}, remark, equipment)
		return err
	}
	starts, ends := make([]time.Time, 0, len(r.Slots)), make([]time.Time, 0, len(r.Slots))
	for _, slot := range r.Slots {
		starts = append(starts, slot.Start)
		ends = append(ends, slot.End)
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO location_request_occurrences
			(id, location_request_room_id, location_request_id, room_id, start_at, end_at, remark, requested_equipment)
		SELECT gen_random_uuid(), $1::uuid, $2::uuid, $3::uuid, starts, ends, $4, $5
		FROM unnest($6::timestamptz[], $7::timestamptz[]) AS times(starts, ends)`,
		requestRoomID, r.ID, roomID, remark, equipment, starts, ends)
	return err
}

func approvedRoomSlots(ctx context.Context, tx pgx.Tx) (map[string][]approvedSlot, error) {
	rows, err := tx.Query(ctx, `
		SELECT rr.room_id::text, rr.location_request_id::text, o.start_at, o.end_at
		FROM location_request_occurrences o
		JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
		JOIN requests r ON r.id = rr.location_request_id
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

func approvedRoomWeeklyRules(ctx context.Context, tx pgx.Tx) (map[string][]approvedWeeklyRule, error) {
	zone, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT rr.room_id::text, rr.location_request_id::text, w.start_date, w.weekdays, w.start_time, w.end_time
		FROM location_request_weekly_rules w
		JOIN location_request_rooms rr ON rr.id = w.location_request_room_id
		JOIN requests r ON r.id = rr.location_request_id
		WHERE r.status = 'APPROVED'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]approvedWeeklyRule)
	for rows.Next() {
		var roomID, requestID string
		var date time.Time
		var from, to pgtype.Time
		var rule booking.LegacyWeeklyRule
		if err := rows.Scan(&roomID, &requestID, &date, &rule.Weekdays, &from, &to); err != nil {
			return nil, err
		}
		rule.StartDate = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, zone)
		rule.StartTime = time.Duration(from.Microseconds) * time.Microsecond
		rule.EndTime = time.Duration(to.Microseconds) * time.Microsecond
		result[roomID] = append(result[roomID], approvedWeeklyRule{rule, "database request " + requestID})
	}
	return result, rows.Err()
}

func overlappingRequests(r booking.LegacyLocation, approved []approvedSlot, weekly []approvedWeeklyRule) []string {
	// ponytail: scan approved slots within one room for this one-off import. Use an interval index if a room's history grows large.
	refs := make(map[string]bool)
	for _, slot := range r.Slots {
		for _, previous := range approved {
			if slot.Start.Before(previous.End) && previous.Start.Before(slot.End) {
				refs[previous.requestRef] = true
			}
		}
		for _, previous := range weekly {
			if weeklyOverlapsSlot(previous.LegacyWeeklyRule, slot) {
				refs[previous.requestRef] = true
			}
		}
	}
	if rule := r.WeeklyRule; rule != nil {
		for _, previous := range approved {
			if weeklyOverlapsSlot(*rule, previous.LegacySlot) {
				refs[previous.requestRef] = true
			}
		}
		for _, previous := range weekly {
			if weeklyRulesOverlap(*rule, previous.LegacyWeeklyRule) {
				refs[previous.requestRef] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(refs))
}

func weeklyOverlapsSlot(rule booking.LegacyWeeklyRule, slot booking.LegacySlot) bool {
	start := slot.Start.In(rule.StartDate.Location())
	day := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, start.Location())
	if day.Before(rule.StartDate) {
		day = rule.StartDate
	}
	// After a partial first day, one full week covers every possible weekday.
	limit := day.AddDate(0, 0, 8)
	for ; day.Before(slot.End) && day.Before(limit); day = day.AddDate(0, 0, 1) {
		if slices.Contains(rule.Weekdays, int16(day.Weekday())) &&
			day.Add(rule.StartTime).Before(slot.End) && slot.Start.Before(day.Add(rule.EndTime)) {
			return true
		}
	}
	return false
}

func weeklyRulesOverlap(a, b booking.LegacyWeeklyRule) bool {
	if a.StartTime >= b.EndTime || b.StartTime >= a.EndTime {
		return false
	}
	// Both rules repeat indefinitely, so any shared weekday occurs after both start dates.
	for _, day := range a.Weekdays {
		if slices.Contains(b.Weekdays, day) {
			return true
		}
	}
	return false
}
