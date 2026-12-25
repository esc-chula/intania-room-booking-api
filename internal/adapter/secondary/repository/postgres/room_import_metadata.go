package postgres

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
	"github.com/jackc/pgx/v5"
)

func importRoomMetadata(ctx context.Context, tx pgx.Tx, roomID *string, room RoomSeed, dryRun bool) (bool, error) {
	changed := false
	apply := func(label, compare, write string, args ...any) error {
		args = append([]any{roomID}, args...)
		var needsWrite bool
		if err := tx.QueryRow(ctx, compare, args...).Scan(&needsWrite); err != nil {
			return fmt.Errorf("cannot compare %s; check applied migrations", label)
		}
		if needsWrite && !dryRun {
			if _, err := tx.Exec(ctx, write, args...); err != nil {
				return fmt.Errorf("cannot write %s", label)
			}
		}
		changed = changed || needsWrite
		return nil
	}

	if room.Capacity != nil {
		if *room.Capacity < 1 {
			return false, fmt.Errorf("capacity must be positive")
		}
		if err := apply("room capacity", `
			SELECT NOT EXISTS (SELECT 1 FROM rooms WHERE id = $1::uuid AND capacity = $2)`, `
			UPDATE rooms SET capacity = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1::uuid`, *room.Capacity); err != nil {
			return false, err
		}
	}
	if room.LocationType != nil {
		locationType := strings.TrimSpace(*room.LocationType)
		if locationType == "" {
			return false, fmt.Errorf("empty location type")
		}
		if err := apply("room location type", `
			SELECT NOT EXISTS (SELECT 1 FROM rooms WHERE id = $1::uuid AND location_type = $2)`, `
			UPDATE rooms SET location_type = $2, updated_at = CURRENT_TIMESTAMP WHERE id = $1::uuid`, locationType); err != nil {
			return false, err
		}
	}
	if room.Floor != nil || room.Remark != nil {
		if err := apply("room details", `
			SELECT NOT EXISTS (SELECT 1 FROM rooms WHERE id = $1::uuid
				AND floor IS NOT DISTINCT FROM COALESCE($2, floor)
				AND remark IS NOT DISTINCT FROM COALESCE($3, remark))`, `
			UPDATE rooms SET floor = COALESCE($2, floor), remark = COALESCE($3, remark),
				updated_at = CURRENT_TIMESTAMP
			WHERE id = $1::uuid`, room.Floor, room.Remark); err != nil {
			return false, err
		}
	}

	if len(room.Rules) > 0 {
		for _, rule := range room.Rules {
			if strings.TrimSpace(rule) == "" {
				return false, fmt.Errorf("empty room rule")
			}
		}
		const missingRules = `FROM unnest($2::text[]) AS rule(description)
			WHERE NOT EXISTS (SELECT 1 FROM room_rules
				WHERE room_id = $1::uuid AND description = rule.description)`
		if err := apply("room rules", `SELECT EXISTS (SELECT 1 `+missingRules+`)`, `
			INSERT INTO room_rules (id, room_id, description)
			SELECT gen_random_uuid(), $1::uuid, description FROM
				(SELECT DISTINCT description `+missingRules+`) AS missing`, room.Rules); err != nil {
			return false, err
		}
	}

	for _, role := range slices.Sorted(maps.Keys(room.Access)) {
		if role != user.RoleUserA && role != user.RoleUserB {
			return false, fmt.Errorf("unsupported requester role %q", role)
		}
		access := room.Access[role]
		if err := apply("room access for "+role, `
			SELECT NOT EXISTS (SELECT 1 FROM room_access WHERE room_id = $1::uuid AND role = $2::user_role
				AND equipment IS NOT DISTINCT FROM COALESCE($3, equipment))`, `
			INSERT INTO room_access (room_id, role, equipment)
			VALUES ($1::uuid, $2::user_role, $3)
			ON CONFLICT (room_id, role) DO UPDATE
			SET equipment = COALESCE(EXCLUDED.equipment, room_access.equipment)`, role, access.Equipment); err != nil {
			return false, err
		}
		seenDays := map[int32]bool{}
		for _, group := range slices.Sorted(maps.Keys(access.Hours)) {
			window := access.Hours[group]
			days := roomHourDays(group)
			if len(days) == 0 || !validRoomHourWindow(window) {
				return false, fmt.Errorf("invalid hours for %s %q: expected a day group and two increasing HH:MM times", role, group)
			}
			for _, day := range days {
				if seenDays[day] {
					return false, fmt.Errorf("repeated opening hours for %s day %d", role, day)
				}
				seenDays[day] = true
			}
			if err := apply("opening hours for "+role+" "+group, `
				SELECT count(*) <> cardinality($3::int[]) FROM room_opening_hours
				WHERE room_id = $1::uuid AND role = $2::user_role AND day_of_week = ANY($3::int[])
					AND open_time = ($4::text)::time AND close_time = ($5::text)::time`, `
				INSERT INTO room_opening_hours (id, room_id, role, day_of_week, open_time, close_time)
				SELECT gen_random_uuid(), $1::uuid, $2::user_role, day, ($4::text)::time, ($5::text)::time
				FROM unnest($3::int[]) AS days(day)
				ON CONFLICT (room_id, role, day_of_week) DO UPDATE
				SET open_time = EXCLUDED.open_time, close_time = EXCLUDED.close_time
				WHERE (room_opening_hours.open_time, room_opening_hours.close_time)
					IS DISTINCT FROM (EXCLUDED.open_time, EXCLUDED.close_time)`, role, days, window[0], window[1]); err != nil {
				return false, err
			}
		}
	}
	return changed, nil
}

func roomHourDays(group string) []int32 {
	switch group {
	case "weekdays":
		return []int32{1, 2, 3, 4, 5}
	case "weekends":
		return []int32{6, 7}
	case "saturday":
		return []int32{6}
	case "sunday":
		return []int32{7}
	default:
		return nil
	}
}

func validRoomHourWindow(window []string) bool {
	if len(window) != 2 {
		return false
	}
	open, openErr := time.Parse("15:04", window[0])
	close, closeErr := time.Parse("15:04", window[1])
	return openErr == nil && closeErr == nil && open.Format("15:04") == window[0] &&
		close.Format("15:04") == window[1] && open.Before(close)
}
