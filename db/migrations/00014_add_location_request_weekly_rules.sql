-- +goose Up
CREATE TABLE location_request_weekly_rules (
    location_request_id uuid PRIMARY KEY REFERENCES location_requests (request_id),
    room_id uuid NOT NULL REFERENCES rooms (id),
    start_date date NOT NULL,
    weekdays smallint[] NOT NULL,
    start_time time NOT NULL,
    end_time time NOT NULL,
    remark text,
    requested_equipment text[] NOT NULL DEFAULT '{}'::text[],
    CONSTRAINT location_request_weekly_rules_date_check CHECK (isfinite(start_date)),
    CONSTRAINT location_request_weekly_rules_weekdays_check CHECK (
        CASE WHEN array_ndims(weekdays) = 1 THEN
            cardinality(weekdays) BETWEEN 1 AND 7
            AND weekdays <@ ARRAY[0, 1, 2, 3, 4, 5, 6]::smallint[]
            AND array_position(weekdays, NULL::smallint) IS NULL
        ELSE false END
    ),
    CONSTRAINT location_request_weekly_rules_times_check CHECK (start_time < end_time)
);

CREATE INDEX location_request_weekly_rules_room_id_idx ON location_request_weekly_rules (room_id);

-- +goose Down
LOCK TABLE location_request_weekly_rules IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM location_request_weekly_rules) THEN
        RAISE EXCEPTION 'migration 00014 rollback would discard weekly location request schedules';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TABLE location_request_weekly_rules;
