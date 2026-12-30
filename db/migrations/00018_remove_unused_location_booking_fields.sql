-- +goose Up
LOCK TABLE requests, location_requests, location_request_rooms,
    location_request_occurrences, location_request_weekly_rules IN SHARE ROW EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
DECLARE
    blocker_count bigint;
    blocker_sample jsonb;
BEGIN
    WITH request_extensions AS (
        SELECT l.request_id, rr.room_id,
            count(rr.id) OVER (PARTITION BY l.request_id) AS room_count,
            rr.requests_extended_hours IS NOT DISTINCT FROM l.requests_extended_hours
                AND rr.extended_hours_remark IS NOT DISTINCT FROM l.extended_hours_remark AS matches_room
        FROM location_requests l
        LEFT JOIN location_request_rooms rr ON rr.location_request_id = l.request_id
        WHERE l.requests_extended_hours OR l.extended_hours_remark IS NOT NULL
    ), blockers AS (
        SELECT rr.location_request_id, rr.room_id, 'location_request_rooms.remark' AS field
        FROM location_request_rooms rr
        WHERE rr.remark IS NOT NULL
          AND NOT EXISTS (
              SELECT 1 FROM location_request_occurrences o
              WHERE o.location_request_room_id = rr.id AND o.remark = rr.remark
              UNION ALL
              SELECT 1 FROM location_request_weekly_rules w
              WHERE w.location_request_room_id = rr.id AND w.remark = rr.remark
          )
        UNION ALL
        SELECT request_id, room_id, 'location_requests.requests_extended_hours / extended_hours_remark'
        FROM request_extensions WHERE room_count <> 1 OR NOT matches_room
    ), sample AS (
        SELECT location_request_id, room_id, field
        FROM blockers ORDER BY location_request_id, room_id, field LIMIT 20
    )
    SELECT (SELECT count(*) FROM blockers),
        jsonb_agg(to_jsonb(sample) ORDER BY location_request_id, room_id, field)
    INTO blocker_count, blocker_sample
    FROM sample;

    IF blocker_count > 0 THEN
        RAISE EXCEPTION USING
            MESSAGE = 'migration 00018 found location booking details without a matching retained copy',
            DETAIL = format('%s affected request, room, and field entries. First 20: %s', blocker_count, blocker_sample),
            HINT = 'Run the migration 00018 preflight query in docs/database.md and review the affected values before retrying.';
    END IF;
END;
$$;
-- +goose StatementEnd

CREATE OR REPLACE VIEW location_request_room_conflicts AS
WITH schedules AS (
    SELECT rr.location_request_id, rr.room_id, o.remark, o.requested_equipment
    FROM location_request_occurrences o
    JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
    UNION ALL
    SELECT rr.location_request_id, rr.room_id, w.remark, w.requested_equipment
    FROM location_request_weekly_rules w
    JOIN location_request_rooms rr ON rr.id = w.location_request_room_id
), details AS (
    SELECT location_request_id, room_id,
        count(DISTINCT (remark IS NULL, remark)) > 1 AS conflicting_remark,
        count(DISTINCT requested_equipment) > 1 AS conflicting_equipment
    FROM schedules
    GROUP BY location_request_id, room_id
)
SELECT location_request_id, room_id, 'remark'::text AS field FROM details WHERE conflicting_remark
UNION ALL
SELECT location_request_id, room_id, 'requested_equipment' FROM details WHERE conflicting_equipment;

ALTER TABLE location_request_rooms DROP COLUMN remark;

ALTER TABLE location_requests
    DROP CONSTRAINT location_requests_extended_hours_remark_check,
    DROP COLUMN requests_extended_hours,
    DROP COLUMN extended_hours_remark;

-- +goose Down
LOCK TABLE requests, location_requests, location_request_rooms,
    location_request_occurrences, location_request_weekly_rules IN SHARE ROW EXCLUSIVE MODE;

ALTER TABLE location_request_rooms ADD COLUMN remark text;

ALTER TABLE location_requests
    ADD COLUMN requests_extended_hours boolean NOT NULL DEFAULT false,
    ADD COLUMN extended_hours_remark text,
    ADD CONSTRAINT location_requests_extended_hours_remark_check CHECK (
        NOT requests_extended_hours OR (extended_hours_remark IS NOT NULL AND extended_hours_remark ~ '[^[:space:]]')
    );

CREATE OR REPLACE VIEW location_request_room_conflicts AS
WITH schedules AS (
    SELECT rr.location_request_id, rr.room_id, o.remark, o.requested_equipment
    FROM location_request_occurrences o
    JOIN location_request_rooms rr ON rr.id = o.location_request_room_id
    UNION ALL
    SELECT rr.location_request_id, rr.room_id, w.remark, w.requested_equipment
    FROM location_request_weekly_rules w
    JOIN location_request_rooms rr ON rr.id = w.location_request_room_id
), details AS (
    SELECT location_request_id, room_id,
        count(DISTINCT (remark IS NULL, remark)) > 1 AS conflicting_remark,
        count(DISTINCT requested_equipment) > 1 AS conflicting_equipment
    FROM schedules
    GROUP BY location_request_id, room_id
)
SELECT location_request_id, room_id, 'remark'::text AS field FROM details WHERE conflicting_remark
UNION ALL
SELECT location_request_id, room_id, 'requested_equipment' FROM details WHERE conflicting_equipment
UNION ALL
SELECT l.request_id, NULL::uuid, 'extended_hours'
FROM location_requests l LEFT JOIN details d ON d.location_request_id = l.request_id
WHERE l.requests_extended_hours OR l.extended_hours_remark IS NOT NULL
GROUP BY l.request_id
HAVING count(d.room_id) <> 1;
