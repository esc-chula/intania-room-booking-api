-- +goose Up
LOCK TABLE requests, location_requests, parking_requests IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM location_requests l JOIN requests r ON r.id = l.request_id
        WHERE l.purpose IS NOT NULL AND r.request_type <> 'LOCATION'
    ) OR EXISTS (
        SELECT 1
        FROM parking_requests p JOIN requests r ON r.id = p.request_id
        WHERE p.purpose IS NOT NULL AND r.request_type <> 'PARKING'
    ) THEN
        RAISE EXCEPTION 'migration 00012 requires purpose data to match its request type; resolve mismatched subtypes before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE requests
    ADD COLUMN organization_type varchar,
    ADD COLUMN purpose text,
    ADD COLUMN attendee_count int,
    ADD CONSTRAINT requests_organization_type_check CHECK (organization_type IN ('PROJECT', 'ESC69', 'CLUB')),
    ADD CONSTRAINT requests_attendee_count_check CHECK (attendee_count >= 0);

UPDATE requests r SET purpose = l.purpose
FROM location_requests l WHERE r.id = l.request_id AND l.purpose IS NOT NULL;

UPDATE requests r SET purpose = p.purpose
FROM parking_requests p WHERE r.id = p.request_id AND p.purpose IS NOT NULL;

ALTER TABLE location_requests DROP COLUMN purpose;
ALTER TABLE parking_requests DROP COLUMN purpose;

-- +goose Down
LOCK TABLE requests, location_requests, parking_requests IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM requests r
        WHERE r.organization_type IS NOT NULL OR r.attendee_count IS NOT NULL
            OR (r.purpose IS NOT NULL AND NOT (
                (r.request_type = 'LOCATION' AND EXISTS (SELECT 1 FROM location_requests l WHERE l.request_id = r.id))
                OR (r.request_type = 'PARKING' AND EXISTS (SELECT 1 FROM parking_requests p WHERE p.request_id = r.id))
            ))
    ) THEN
        RAISE EXCEPTION 'migration 00012 rollback would discard shared request details; preserve or migrate that data before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE location_requests ADD COLUMN purpose text;
ALTER TABLE parking_requests ADD COLUMN purpose text;

UPDATE location_requests l SET purpose = r.purpose
FROM requests r WHERE l.request_id = r.id AND r.request_type = 'LOCATION' AND r.purpose IS NOT NULL;

UPDATE parking_requests p SET purpose = r.purpose
FROM requests r WHERE p.request_id = r.id AND r.request_type = 'PARKING' AND r.purpose IS NOT NULL;

ALTER TABLE requests
    DROP COLUMN organization_type,
    DROP COLUMN purpose,
    DROP COLUMN attendee_count;
