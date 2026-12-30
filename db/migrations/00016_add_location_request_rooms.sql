-- +goose Up
LOCK TABLE requests IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE location_requests, location_request_occurrences, location_request_weekly_rules IN ACCESS EXCLUSIVE MODE;

CREATE TABLE location_request_rooms (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    location_request_id uuid NOT NULL REFERENCES location_requests (request_id),
    room_id uuid NOT NULL REFERENCES rooms (id),
    room_access_name_en text,
    remark text,
    requested_equipment text[] NOT NULL DEFAULT '{}'::text[],
    equipment_remark text,
    requests_extended_hours boolean NOT NULL DEFAULT false,
    extended_hours_remark text,
    UNIQUE (location_request_id, room_id),
    -- Enforce agreement with the old request and room columns during rollout.
    UNIQUE (id, location_request_id, room_id),
    CONSTRAINT location_request_rooms_extended_hours_remark_check CHECK (
        NOT requests_extended_hours OR (extended_hours_remark IS NOT NULL AND extended_hours_remark ~ '[^[:space:]]')
    )
);

CREATE INDEX location_request_rooms_room_id_idx ON location_request_rooms (room_id);

CREATE VIEW location_request_room_conflicts AS
WITH schedules AS (
    SELECT location_request_id, room_id, remark, requested_equipment FROM location_request_occurrences
    UNION ALL
    SELECT location_request_id, room_id, remark, requested_equipment FROM location_request_weekly_rules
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

WITH schedules AS (
    SELECT location_request_id, room_id, remark, requested_equipment FROM location_request_occurrences
    UNION ALL
    SELECT location_request_id, room_id, remark, requested_equipment FROM location_request_weekly_rules
), details AS (
    SELECT location_request_id, room_id,
        CASE WHEN count(DISTINCT (remark IS NULL, remark)) = 1 THEN min(remark) END AS remark,
        CASE WHEN count(DISTINCT requested_equipment) = 1 THEN min(requested_equipment::text)::text[]
            ELSE '{}'::text[] END AS requested_equipment,
        count(*) OVER (PARTITION BY location_request_id) AS room_count
    FROM schedules
    GROUP BY location_request_id, room_id
)
INSERT INTO location_request_rooms (location_request_id, room_id, remark, requested_equipment,
    requests_extended_hours, extended_hours_remark)
SELECT d.location_request_id, d.room_id, d.remark, d.requested_equipment,
    d.room_count = 1 AND l.requests_extended_hours,
    CASE WHEN d.room_count = 1 THEN l.extended_hours_remark END
FROM details d JOIN location_requests l ON l.request_id = d.location_request_id;

-- +goose StatementBegin
DO $$
DECLARE
    conflict_count bigint;
BEGIN
    SELECT count(*) INTO conflict_count FROM location_request_room_conflicts;
    IF conflict_count > 0 THEN
        RAISE WARNING 'migration 00016 found % legacy field conflicts; review location_request_room_conflicts before removing legacy fields',
            conflict_count;
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE location_request_occurrences ADD COLUMN location_request_room_id uuid;
UPDATE location_request_occurrences o SET location_request_room_id = rr.id
FROM location_request_rooms rr WHERE rr.location_request_id = o.location_request_id AND rr.room_id = o.room_id;
ALTER TABLE location_request_occurrences
    ALTER COLUMN location_request_room_id SET NOT NULL,
    ADD CONSTRAINT location_request_occurrences_room_fkey
        FOREIGN KEY (location_request_room_id, location_request_id, room_id)
        REFERENCES location_request_rooms (id, location_request_id, room_id);

CREATE INDEX location_request_occurrences_room_time_idx
    ON location_request_occurrences (location_request_room_id, start_at, end_at);

ALTER TABLE location_request_weekly_rules ADD COLUMN location_request_room_id uuid;
UPDATE location_request_weekly_rules w SET location_request_room_id = rr.id
FROM location_request_rooms rr WHERE rr.location_request_id = w.location_request_id AND rr.room_id = w.room_id;
ALTER TABLE location_request_weekly_rules
    DROP CONSTRAINT location_request_weekly_rules_pkey,
    ADD PRIMARY KEY (location_request_room_id),
    ADD CONSTRAINT location_request_weekly_rules_room_fkey
        FOREIGN KEY (location_request_room_id, location_request_id, room_id)
        REFERENCES location_request_rooms (id, location_request_id, room_id);

-- +goose Down
LOCK TABLE requests IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE location_requests, location_request_rooms, location_request_occurrences, location_request_weekly_rules IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM location_request_weekly_rules GROUP BY location_request_id HAVING count(*) > 1
    ) THEN
        RAISE EXCEPTION 'migration 00016 rollback cannot represent multiple weekly rules for one request';
    END IF;

    IF EXISTS (
        WITH schedules AS (
            SELECT location_request_room_id, remark, requested_equipment FROM location_request_occurrences
            UNION ALL
            SELECT location_request_room_id, remark, requested_equipment FROM location_request_weekly_rules
        )
        SELECT 1 FROM location_request_rooms rr
        JOIN location_requests l ON l.request_id = rr.location_request_id
        WHERE rr.room_access_name_en IS NOT NULL OR rr.equipment_remark IS NOT NULL
            OR rr.requests_extended_hours IS DISTINCT FROM l.requests_extended_hours
            OR rr.extended_hours_remark IS DISTINCT FROM l.extended_hours_remark
            OR NOT EXISTS (
                SELECT 1 FROM schedules s WHERE s.location_request_room_id = rr.id
                    AND s.remark IS NOT DISTINCT FROM rr.remark AND s.requested_equipment = rr.requested_equipment
            )
    ) THEN
        RAISE EXCEPTION 'migration 00016 rollback would discard location request room details';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP VIEW location_request_room_conflicts;

ALTER TABLE location_request_weekly_rules
    DROP CONSTRAINT location_request_weekly_rules_room_fkey,
    DROP CONSTRAINT location_request_weekly_rules_pkey,
    DROP COLUMN location_request_room_id,
    ADD PRIMARY KEY (location_request_id);

ALTER TABLE location_request_occurrences
    DROP CONSTRAINT location_request_occurrences_room_fkey,
    DROP COLUMN location_request_room_id;

DROP TABLE location_request_rooms;
