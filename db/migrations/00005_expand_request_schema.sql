-- +goose Up
-- Goose runs this migration in one transaction. Hold the locks through the
-- emptiness checks and DDL so concurrent writes cannot bypass the guards.
LOCK TABLE booking_requests, booking_occurrences, room_rules IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM booking_requests)
        OR EXISTS (SELECT 1 FROM booking_occurrences)
        OR EXISTS (SELECT 1 FROM room_rules) THEN
        RAISE EXCEPTION 'migration 00005 requires empty booking_requests, booking_occurrences, and room_rules; migrate their data explicitly before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TABLE booking_occurrences;
DROP TABLE booking_requests;
DROP TYPE booking_status;

CREATE TYPE request_type AS ENUM ('LOCATION', 'EQUIPMENT', 'PARKING', 'ROUTE_CHANGE', 'OTHER');
CREATE TYPE request_status AS ENUM ('PENDING', 'APPROVED', 'CANCELLED');

ALTER TABLE users
    ADD COLUMN title varchar,
    ALTER COLUMN created_at TYPE timestamptz USING created_at AT TIME ZONE 'UTC',
    ALTER COLUMN updated_at TYPE timestamptz USING updated_at AT TIME ZONE 'UTC';

ALTER TABLE rooms
    ALTER COLUMN created_at TYPE timestamptz USING created_at AT TIME ZONE 'UTC',
    ALTER COLUMN updated_at TYPE timestamptz USING updated_at AT TIME ZONE 'UTC';

ALTER TABLE audit_logs
    ALTER COLUMN created_at TYPE timestamptz USING created_at AT TIME ZONE 'UTC';

-- Keep hashed, single-use state and the PKCE verifier used by Google sign-in.
ALTER TABLE oauth_states ADD COLUMN created_at timestamptz;

CREATE TABLE external_identities (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id),
    provider varchar NOT NULL,
    provider_user_id varchar NOT NULL,
    UNIQUE (provider, provider_user_id)
);

CREATE TABLE projects (
    id uuid PRIMARY KEY,
    code varchar NOT NULL UNIQUE,
    name varchar NOT NULL,
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE borrowable_equipment (
    id uuid PRIMARY KEY,
    name varchar NOT NULL UNIQUE,
    name_en varchar,
    unit varchar NOT NULL,
    active boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE parking_areas (
    id uuid PRIMARY KEY,
    name varchar NOT NULL UNIQUE,
    active boolean NOT NULL DEFAULT true
);

CREATE TABLE requests (
    id uuid PRIMARY KEY,
    requester_id uuid NOT NULL REFERENCES users (id),
    request_type request_type NOT NULL,
    status request_status,
    project_id uuid REFERENCES projects (id),
    project_code varchar,
    project_name varchar,
    contact_title varchar NOT NULL,
    contact_first_name varchar NOT NULL,
    contact_last_name varchar NOT NULL,
    contact_name_en varchar,
    contact_student_id varchar NOT NULL,
    contact_year int NOT NULL,
    contact_department varchar NOT NULL,
    contact_group varchar NOT NULL,
    contact_phone varchar NOT NULL,
    contact_email varchar NOT NULL,
    contact_line_id varchar,
    submitted_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT requests_status_by_type_check CHECK (
        (request_type = 'OTHER' AND status IS NULL)
        OR (request_type <> 'OTHER' AND status IS NOT NULL)
    )
);

CREATE INDEX requests_requester_id_submitted_at_idx ON requests (requester_id, submitted_at);
CREATE INDEX requests_request_type_status_idx ON requests (request_type, status);

CREATE TABLE location_requests (
    request_id uuid PRIMARY KEY REFERENCES requests (id),
    booking_type booking_type NOT NULL,
    purpose text
);

CREATE TABLE location_request_occurrences (
    id uuid PRIMARY KEY,
    location_request_id uuid NOT NULL REFERENCES location_requests (request_id),
    room_id uuid NOT NULL REFERENCES rooms (id),
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    attendee_count int,
    remark text,
    requested_equipment text[] NOT NULL DEFAULT '{}'::text[],
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX location_request_occurrences_location_request_id_idx ON location_request_occurrences (location_request_id);
CREATE INDEX location_request_occurrences_room_id_start_at_end_at_idx ON location_request_occurrences (room_id, start_at, end_at);

CREATE TABLE equipment_requests (
    request_id uuid PRIMARY KEY REFERENCES requests (id),
    pickup_at timestamptz NOT NULL,
    return_at timestamptz NOT NULL,
    remark text
);

CREATE TABLE equipment_request_items (
    request_id uuid NOT NULL REFERENCES equipment_requests (request_id),
    equipment_id uuid NOT NULL REFERENCES borrowable_equipment (id),
    quantity int NOT NULL,
    PRIMARY KEY (request_id, equipment_id)
);

CREATE TABLE parking_requests (
    request_id uuid PRIMARY KEY REFERENCES requests (id),
    parking_area_id uuid NOT NULL REFERENCES parking_areas (id),
    license_plate varchar NOT NULL,
    registration_province varchar,
    entry_at timestamptz NOT NULL,
    exit_at timestamptz NOT NULL,
    purpose text
);

CREATE TABLE route_change_requests (
    request_id uuid PRIMARY KEY REFERENCES requests (id),
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    route_description text NOT NULL
);

CREATE TABLE other_requests (
    request_id uuid PRIMARY KEY REFERENCES requests (id),
    subject varchar NOT NULL,
    description text NOT NULL
);

ALTER TABLE room_rules
    DROP COLUMN rule_type,
    DROP COLUMN value,
    ALTER COLUMN description SET NOT NULL,
    ALTER COLUMN active SET NOT NULL;

ALTER TABLE room_opening_hours
    ADD CONSTRAINT room_opening_hours_room_id_day_of_week_key UNIQUE (room_id, day_of_week);

-- +goose Down
-- Include users to prevent a title being written after the rollback guard.
LOCK TABLE users, external_identities, projects, borrowable_equipment, parking_areas,
    requests, location_requests, location_request_occurrences, equipment_requests,
    equipment_request_items, parking_requests, route_change_requests, other_requests,
    room_rules IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM external_identities)
        OR EXISTS (SELECT 1 FROM projects)
        OR EXISTS (SELECT 1 FROM borrowable_equipment)
        OR EXISTS (SELECT 1 FROM parking_areas)
        OR EXISTS (SELECT 1 FROM requests)
        OR EXISTS (SELECT 1 FROM location_requests)
        OR EXISTS (SELECT 1 FROM location_request_occurrences)
        OR EXISTS (SELECT 1 FROM equipment_requests)
        OR EXISTS (SELECT 1 FROM equipment_request_items)
        OR EXISTS (SELECT 1 FROM parking_requests)
        OR EXISTS (SELECT 1 FROM route_change_requests)
        OR EXISTS (SELECT 1 FROM other_requests)
        OR EXISTS (SELECT 1 FROM room_rules)
        OR EXISTS (SELECT 1 FROM users WHERE title IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00005 rollback requires empty new domain tables and room_rules, and no user titles; preserve their data explicitly before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

DROP TABLE other_requests;
DROP TABLE route_change_requests;
DROP TABLE parking_requests;
DROP TABLE equipment_request_items;
DROP TABLE equipment_requests;
DROP TABLE location_request_occurrences;
DROP TABLE location_requests;
DROP TABLE requests;
DROP TABLE parking_areas;
DROP TABLE borrowable_equipment;
DROP TABLE projects;
DROP TABLE external_identities;
DROP TYPE request_status;
DROP TYPE request_type;

CREATE TYPE booking_status AS ENUM ('PENDING', 'APPROVED', 'CANCELLED');

CREATE TABLE booking_requests (
    id uuid PRIMARY KEY,
    requester_id uuid NOT NULL REFERENCES users (id),
    booking_type booking_type NOT NULL,
    purpose text,
    project_code varchar,
    contact_phone varchar,
    status booking_status NOT NULL DEFAULT 'PENDING',
    submitted_at timestamptz,
    created_at timestamptz,
    updated_at timestamptz
);

CREATE TABLE booking_occurrences (
    id uuid PRIMARY KEY,
    booking_request_id uuid NOT NULL REFERENCES booking_requests (id),
    room_id uuid NOT NULL REFERENCES rooms (id),
    start_at timestamptz NOT NULL,
    end_at timestamptz NOT NULL,
    attendee_count int,
    remark text
);

CREATE INDEX booking_occurrences_booking_request_id_idx ON booking_occurrences (booking_request_id);
CREATE INDEX booking_occurrences_room_id_start_at_end_at_idx ON booking_occurrences (room_id, start_at, end_at);

ALTER TABLE room_rules
    ADD COLUMN rule_type varchar NOT NULL,
    ADD COLUMN value varchar,
    ALTER COLUMN description DROP NOT NULL,
    ALTER COLUMN active DROP NOT NULL;

ALTER TABLE room_opening_hours DROP CONSTRAINT room_opening_hours_room_id_day_of_week_key;

ALTER TABLE users
    DROP COLUMN title,
    ALTER COLUMN created_at TYPE timestamp USING created_at AT TIME ZONE 'UTC',
    ALTER COLUMN updated_at TYPE timestamp USING updated_at AT TIME ZONE 'UTC';

ALTER TABLE rooms
    ALTER COLUMN created_at TYPE timestamp USING created_at AT TIME ZONE 'UTC',
    ALTER COLUMN updated_at TYPE timestamp USING updated_at AT TIME ZONE 'UTC';

ALTER TABLE audit_logs
    ALTER COLUMN created_at TYPE timestamp USING created_at AT TIME ZONE 'UTC';

-- Operational metadata only; keep pending states and PKCE verifiers intact.
ALTER TABLE oauth_states DROP COLUMN created_at;
