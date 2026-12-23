-- +goose Up
LOCK TABLE rooms, room_access IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
DECLARE
    conflicting_room uuid;
BEGIN
    SELECT room_id INTO conflicting_room
    FROM room_access
    WHERE btrim(remark, E' \t\r\n') <> ''
    GROUP BY room_id
    HAVING count(DISTINCT btrim(remark, E' \t\r\n')) > 1
    ORDER BY room_id
    LIMIT 1;

    IF FOUND THEN
        RAISE EXCEPTION 'migration 00008 found conflicting access remarks for room %; reconcile them before retrying', conflicting_room;
    END IF;
END;
$$;
-- +goose StatementEnd

WITH access_remarks AS (
    SELECT room_id, min(btrim(remark, E' \t\r\n')) AS remark
    FROM room_access
    WHERE btrim(remark, E' \t\r\n') <> ''
    GROUP BY room_id
)
UPDATE rooms r
SET remark = concat_ws(E'\n\n', CASE WHEN btrim(r.remark, E' \t\r\n') <> '' THEN r.remark END, a.remark)
FROM access_remarks a
WHERE r.id = a.room_id AND btrim(r.remark, E' \t\r\n') IS DISTINCT FROM a.remark;

ALTER TABLE room_access DROP COLUMN remark;

-- +goose Down
-- The consolidated notes stay on rooms.
ALTER TABLE room_access ADD COLUMN remark text;
