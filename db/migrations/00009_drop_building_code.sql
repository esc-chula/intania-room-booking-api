-- +goose Up
ALTER TABLE buildings DROP COLUMN code;

-- +goose Down
-- Restore the column structure. Previously stored codes are not recovered.
ALTER TABLE buildings ADD COLUMN code varchar;
