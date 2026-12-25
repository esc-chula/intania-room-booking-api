-- +goose Up
LOCK TABLE rooms IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM rooms WHERE code IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00015 would discard room codes; preserve and clear them before retrying';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE rooms DROP COLUMN code;

-- +goose Down
ALTER TABLE rooms ADD COLUMN code varchar;
