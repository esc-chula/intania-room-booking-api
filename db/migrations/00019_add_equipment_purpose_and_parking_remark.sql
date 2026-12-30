-- +goose Up
ALTER TABLE equipment_requests ADD COLUMN purpose text;
ALTER TABLE parking_requests ADD COLUMN remark text;

-- +goose Down
LOCK TABLE equipment_requests, parking_requests IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM equipment_requests WHERE purpose IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00019 rollback would discard equipment request purposes';
    END IF;

    IF EXISTS (SELECT 1 FROM parking_requests WHERE remark IS NOT NULL) THEN
        RAISE EXCEPTION 'migration 00019 rollback would discard parking request remarks';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE equipment_requests DROP COLUMN purpose;
ALTER TABLE parking_requests DROP COLUMN remark;
