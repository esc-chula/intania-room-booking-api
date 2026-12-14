-- +goose Up
ALTER TABLE rooms
    ADD COLUMN equipment text[] NOT NULL DEFAULT '{}'::text[];

-- +goose Down
ALTER TABLE rooms
    DROP COLUMN equipment;
