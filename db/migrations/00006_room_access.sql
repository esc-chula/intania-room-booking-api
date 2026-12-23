-- +goose Up
ALTER TABLE rooms ADD COLUMN remark text, ADD COLUMN floor int;

CREATE TABLE room_access (
    room_id uuid NOT NULL REFERENCES rooms (id),
    role user_role NOT NULL CHECK (role IN ('USER_A', 'USER_B')),
    remark text,
    equipment text[],
    PRIMARY KEY (room_id, role)
);

ALTER TABLE room_opening_hours
    DROP CONSTRAINT room_opening_hours_room_id_day_of_week_key,
    ADD COLUMN role user_role,
    ADD CONSTRAINT room_opening_hours_room_role_day_key
        UNIQUE NULLS NOT DISTINCT (room_id, role, day_of_week),
    ADD CONSTRAINT room_opening_hours_room_access_fkey
        FOREIGN KEY (room_id, role) REFERENCES room_access (room_id, role),
    ADD CONSTRAINT room_opening_hours_role_window_check CHECK (
        role IS NULL OR (
            day_of_week BETWEEN 1 AND 7 AND open_time IS NOT NULL
            AND close_time IS NOT NULL AND open_time < close_time
        )
    );

ALTER TABLE room_rules
    ADD COLUMN role user_role,
    ADD CONSTRAINT room_rules_room_access_fkey
        FOREIGN KEY (room_id, role) REFERENCES room_access (room_id, role);

-- +goose Down
LOCK TABLE rooms, room_access, room_opening_hours, room_rules IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM room_access)
        OR EXISTS (SELECT 1 FROM rooms WHERE remark IS NOT NULL OR floor IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00006 rollback requires empty room_access and no room remarks or floors; preserve their data explicitly before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE room_rules DROP COLUMN role;
ALTER TABLE room_opening_hours
    DROP COLUMN role,
    ADD CONSTRAINT room_opening_hours_room_id_day_of_week_key UNIQUE (room_id, day_of_week);
DROP TABLE room_access;
ALTER TABLE rooms DROP COLUMN remark, DROP COLUMN floor;
