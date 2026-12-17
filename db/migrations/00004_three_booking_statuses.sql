-- +goose Up
UPDATE booking_requests SET status = 'PENDING' WHERE status = 'REJECTED';

ALTER TABLE booking_requests ALTER COLUMN status DROP DEFAULT;
ALTER TABLE booking_requests ALTER COLUMN status TYPE text USING status::text;
DROP TYPE booking_status;
CREATE TYPE booking_status AS ENUM ('PENDING', 'APPROVED', 'CANCELLED');
ALTER TABLE booking_requests ALTER COLUMN status TYPE booking_status USING status::booking_status;
ALTER TABLE booking_requests ALTER COLUMN status SET DEFAULT 'PENDING';

-- +goose Down
ALTER TABLE booking_requests ALTER COLUMN status DROP DEFAULT;
ALTER TABLE booking_requests ALTER COLUMN status TYPE text USING status::text;
DROP TYPE booking_status;
CREATE TYPE booking_status AS ENUM ('PENDING', 'APPROVED', 'REJECTED', 'CANCELLED');
ALTER TABLE booking_requests ALTER COLUMN status TYPE booking_status USING status::booking_status;
ALTER TABLE booking_requests ALTER COLUMN status SET DEFAULT 'PENDING';
