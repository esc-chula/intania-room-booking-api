-- +goose Up
-- Values stay NULL until the approved room list is imported.
ALTER TABLE rooms ADD COLUMN location_type varchar;

-- +goose Down
LOCK TABLE rooms IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM rooms WHERE location_type IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00012 rollback requires empty room location types; preserve their data explicitly before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE rooms DROP COLUMN location_type;
