-- +goose Up
LOCK TABLE requests IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE location_request_rooms, location_request_occurrences, location_request_weekly_rules IN ACCESS EXCLUSIVE MODE;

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

ALTER TABLE location_request_occurrences
    DROP CONSTRAINT location_request_occurrences_room_fkey,
    ADD CONSTRAINT location_request_occurrences_room_fkey
        FOREIGN KEY (location_request_room_id) REFERENCES location_request_rooms (id),
    DROP COLUMN location_request_id,
    DROP COLUMN room_id;

ALTER TABLE location_request_weekly_rules
    DROP CONSTRAINT location_request_weekly_rules_room_fkey,
    ADD CONSTRAINT location_request_weekly_rules_room_fkey
        FOREIGN KEY (location_request_room_id) REFERENCES location_request_rooms (id),
    DROP COLUMN location_request_id,
    DROP COLUMN room_id;

ALTER TABLE location_request_rooms
    DROP CONSTRAINT location_request_rooms_id_location_request_id_room_id_key;

-- +goose Down
LOCK TABLE requests IN SHARE ROW EXCLUSIVE MODE;
LOCK TABLE location_request_rooms, location_request_occurrences, location_request_weekly_rules IN ACCESS EXCLUSIVE MODE;

ALTER TABLE location_request_rooms ADD UNIQUE (id, location_request_id, room_id);

ALTER TABLE location_request_occurrences
    ADD COLUMN location_request_id uuid,
    ADD COLUMN room_id uuid;

UPDATE location_request_occurrences o
SET location_request_id = rr.location_request_id, room_id = rr.room_id
FROM location_request_rooms rr WHERE rr.id = o.location_request_room_id;

ALTER TABLE location_request_occurrences
    ALTER COLUMN location_request_id SET NOT NULL,
    ALTER COLUMN room_id SET NOT NULL,
    ADD FOREIGN KEY (location_request_id) REFERENCES location_requests (request_id),
    ADD FOREIGN KEY (room_id) REFERENCES rooms (id),
    DROP CONSTRAINT location_request_occurrences_room_fkey,
    ADD CONSTRAINT location_request_occurrences_room_fkey
        FOREIGN KEY (location_request_room_id, location_request_id, room_id)
        REFERENCES location_request_rooms (id, location_request_id, room_id);

CREATE INDEX location_request_occurrences_location_request_id_idx ON location_request_occurrences (location_request_id);
CREATE INDEX location_request_occurrences_room_id_start_at_end_at_idx
    ON location_request_occurrences (room_id, start_at, end_at);

ALTER TABLE location_request_weekly_rules
    ADD COLUMN location_request_id uuid,
    ADD COLUMN room_id uuid;

UPDATE location_request_weekly_rules w
SET location_request_id = rr.location_request_id, room_id = rr.room_id
FROM location_request_rooms rr WHERE rr.id = w.location_request_room_id;

ALTER TABLE location_request_weekly_rules
    ALTER COLUMN location_request_id SET NOT NULL,
    ALTER COLUMN room_id SET NOT NULL,
    ADD FOREIGN KEY (location_request_id) REFERENCES location_requests (request_id),
    ADD FOREIGN KEY (room_id) REFERENCES rooms (id),
    DROP CONSTRAINT location_request_weekly_rules_room_fkey,
    ADD CONSTRAINT location_request_weekly_rules_room_fkey
        FOREIGN KEY (location_request_room_id, location_request_id, room_id)
        REFERENCES location_request_rooms (id, location_request_id, room_id);

CREATE INDEX location_request_weekly_rules_room_id_idx ON location_request_weekly_rules (room_id);

CREATE OR REPLACE VIEW location_request_room_conflicts AS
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
