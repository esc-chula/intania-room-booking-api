-- +goose Up
LOCK TABLE requests, location_requests, parking_requests IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM requests r
        LEFT JOIN location_requests l ON l.request_id = r.id
        LEFT JOIN parking_requests p ON p.request_id = r.id
        WHERE r.purpose IS NOT NULL AND NOT (
            (r.request_type = 'LOCATION' AND l.request_id IS NOT NULL)
            OR (r.request_type = 'PARKING' AND p.request_id IS NOT NULL)
        )
    ) THEN
        RAISE EXCEPTION 'migration 00013 requires a matching location or parking subtype for each stored purpose';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE location_requests
    ADD COLUMN purpose text,
    ADD COLUMN requests_extended_hours boolean NOT NULL DEFAULT false,
    ADD COLUMN extended_hours_remark text,
    ADD COLUMN remark text,
    ADD CONSTRAINT location_requests_extended_hours_remark_check CHECK (
        NOT requests_extended_hours OR (extended_hours_remark IS NOT NULL AND extended_hours_remark ~ '[^[:space:]]')
    );

ALTER TABLE parking_requests ADD COLUMN purpose text;

UPDATE location_requests l SET purpose = r.purpose
FROM requests r WHERE l.request_id = r.id AND r.request_type = 'LOCATION' AND r.purpose IS NOT NULL;

UPDATE parking_requests p SET purpose = r.purpose
FROM requests r WHERE p.request_id = r.id AND r.request_type = 'PARKING' AND r.purpose IS NOT NULL;

ALTER TABLE requests DROP COLUMN purpose;

-- +goose Down
LOCK TABLE requests, location_requests, parking_requests IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM location_requests
        WHERE requests_extended_hours OR extended_hours_remark IS NOT NULL OR remark IS NOT NULL
    ) THEN
        RAISE EXCEPTION 'migration 00013 rollback would discard extended-hours selections or location remarks';
    END IF;

    IF EXISTS (
        SELECT 1 FROM location_requests l JOIN requests r ON r.id = l.request_id
        WHERE l.purpose IS NOT NULL AND r.request_type <> 'LOCATION'
    ) OR EXISTS (
        SELECT 1 FROM parking_requests p JOIN requests r ON r.id = p.request_id
        WHERE p.purpose IS NOT NULL AND r.request_type <> 'PARKING'
    ) THEN
        RAISE EXCEPTION 'migration 00013 rollback would discard purpose data on a mismatched subtype';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE requests ADD COLUMN purpose text;

UPDATE requests r SET purpose = l.purpose
FROM location_requests l WHERE r.id = l.request_id AND r.request_type = 'LOCATION' AND l.purpose IS NOT NULL;

UPDATE requests r SET purpose = p.purpose
FROM parking_requests p WHERE r.id = p.request_id AND r.request_type = 'PARKING' AND p.purpose IS NOT NULL;

ALTER TABLE parking_requests DROP COLUMN purpose;

ALTER TABLE location_requests
    DROP CONSTRAINT location_requests_extended_hours_remark_check,
    DROP COLUMN purpose,
    DROP COLUMN requests_extended_hours,
    DROP COLUMN extended_hours_remark,
    DROP COLUMN remark;
