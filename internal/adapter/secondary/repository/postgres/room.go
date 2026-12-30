package postgres

import (
	"context"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Rooms struct{ pool *pgxpool.Pool }

var _ room.Repository = (*Rooms)(nil)

func NewRooms(pool *pgxpool.Pool) *Rooms { return &Rooms{pool: pool} }

func (r *Rooms) ListCatalog(ctx context.Context, role string, filter room.Filter) ([]room.Room, error) {
	rows, err := r.pool.Query(ctx, `
		SELECT r.id::text, r.name, b.id::text, b.name, r.capacity,
			COALESCE(array_remove(a.equipment, NULL), '{}'), r.description,
			COALESCE((SELECT array_agg(DISTINCT description ORDER BY description)
				FROM room_rules WHERE room_id = r.id AND active), '{}')
		FROM rooms r
		JOIN buildings b ON b.id = r.building_id
		JOIN room_access a ON a.room_id = r.id AND a.role = @role::user_role
		WHERE r.active
			AND (@building_id::text = '' OR r.building_id = NULLIF(@building_id::text, '')::uuid)
			AND (@min_capacity::int = 0 OR r.capacity >= @min_capacity::int)
			AND (strpos(lower(r.name), lower(@search::text)) > 0
				OR strpos(lower(b.name), lower(@search::text)) > 0)
			AND NOT EXISTS (
				SELECT 1 FROM unnest(@equipment::text[]) AS wanted(label)
				WHERE NOT EXISTS (
					SELECT 1 FROM unnest(a.equipment) AS item(label)
					WHERE lower(btrim(item.label)) = lower(btrim(wanted.label))))
		ORDER BY b.name, b.id, r.name, r.id`, pgx.NamedArgs{
		"role": role, "building_id": filter.BuildingID, "min_capacity": filter.MinCapacity,
		"search": filter.Search, "equipment": filter.Equipment,
	})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (room.Room, error) {
		var item room.Room
		err := row.Scan(&item.ID, &item.Name, &item.Building.ID, &item.Building.Name,
			&item.Capacity, &item.Equipment, &item.Description, &item.Rules)
		return item, err
	})
}

func (r *Rooms) ListHours(ctx context.Context, role string, roomIDs []string, day time.Time) (map[string]room.Hours, error) {
	// Rows without a role predate role-specific hours and stay unassigned.
	isoWeekday := (int(day.Weekday())+6)%7 + 1
	rows, err := r.pool.Query(ctx, `
		SELECT r.id::text, COALESCE(o.is_closed, false),
			EXTRACT(EPOCH FROM o.open_time)::int, EXTRACT(EPOCH FROM o.close_time)::int,
			EXTRACT(EPOCH FROM h.open_time)::int, EXTRACT(EPOCH FROM h.close_time)::int
		FROM unnest($1::text[]::uuid[]) AS r(id)
		LEFT JOIN room_hour_overrides o ON o.room_id = r.id AND o.override_date = ($2::text)::date
		LEFT JOIN room_opening_hours h ON h.room_id = r.id AND h.role = $3::user_role AND h.day_of_week = $4`,
		roomIDs, day.Format(time.DateOnly), role, isoWeekday)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]room.Hours, len(roomIDs))
	for rows.Next() {
		var id string
		var hours room.Hours
		var overrideOpen, overrideClose, regularOpen, regularClose *int
		if err := rows.Scan(&id, &hours.Closed, &overrideOpen, &overrideClose, &regularOpen, &regularClose); err != nil {
			return nil, err
		}
		hours.Override = hourWindow(overrideOpen, overrideClose)
		hours.Regular = hourWindow(regularOpen, regularClose)
		result[id] = hours
	}
	return result, rows.Err()
}

func hourWindow(open, close *int) *room.Window {
	if open == nil || close == nil {
		return nil
	}
	return &room.Window{Open: time.Duration(*open) * time.Second, Close: time.Duration(*close) * time.Second}
}

func (r *Rooms) ListIntervals(ctx context.Context, roomIDs []string, from, to time.Time) (map[string][]room.Interval, error) {
	rows, err := r.pool.Query(ctx, `
		WITH search_day AS (
			SELECT ($2::timestamptz AT TIME ZONE 'Asia/Bangkok')::date AS day
		), selected_rooms AS (
			SELECT rr.id, rr.room_id, q.status
			FROM location_request_rooms rr
			JOIN requests q ON q.id = rr.location_request_id
			WHERE rr.room_id = ANY($1::text[]::uuid[]) AND q.status IN ('PENDING', 'APPROVED')
		), intervals AS (
			SELECT rr.room_id, o.start_at, o.end_at, rr.status, o.id
			FROM selected_rooms rr
			JOIN location_request_occurrences o ON o.location_request_room_id = rr.id
			UNION ALL
			SELECT rr.room_id, (d.day + w.start_time) AT TIME ZONE 'Asia/Bangkok',
				(d.day + w.end_time) AT TIME ZONE 'Asia/Bangkok', rr.status, rr.id
			FROM selected_rooms rr
			JOIN location_request_weekly_rules w ON w.location_request_room_id = rr.id
			CROSS JOIN search_day d
			WHERE w.start_date <= d.day AND extract(dow FROM d.day)::smallint = ANY(w.weekdays)
		)
		SELECT room_id::text, start_at, end_at, status::text FROM intervals
		WHERE start_at < $3 AND end_at > $2
		ORDER BY start_at, end_at, intervals.status, id`, roomIDs, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]room.Interval)
	for rows.Next() {
		var id string
		var interval room.Interval
		if err := rows.Scan(&id, &interval.StartAt, &interval.EndAt, &interval.Status); err != nil {
			return nil, err
		}
		result[id] = append(result[id], interval)
	}
	return result, rows.Err()
}
