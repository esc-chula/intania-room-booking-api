-- +goose Up
LOCK TABLE rooms, room_access IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM rooms r
        WHERE cardinality(r.equipment) > 0
            AND NOT EXISTS (SELECT 1 FROM room_access a WHERE a.room_id = r.id)
    ) THEN
        RAISE EXCEPTION 'migration 00007 requires reviewed room access for rooms with shared equipment before dropping rooms.equipment';
    END IF;
END;
$$;
-- +goose StatementEnd

-- Keep the equipment each eligible role could request, including explicit empty lists.
UPDATE room_access a
SET equipment = r.equipment
FROM rooms r
WHERE a.room_id = r.id AND a.equipment IS NULL AND cardinality(r.equipment) > 0;

ALTER TABLE rooms DROP COLUMN equipment;

-- +goose Down
-- Restore the old column for compatibility. The migrated lists stay per role.
ALTER TABLE rooms ADD COLUMN equipment text[] NOT NULL DEFAULT '{}'::text[];
