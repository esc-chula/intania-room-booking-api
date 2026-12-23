-- +goose Up
ALTER TABLE room_rules
    DROP CONSTRAINT room_rules_room_access_fkey,
    DROP COLUMN role;

-- +goose Down
-- Existing rules remain shared after rollback.
ALTER TABLE room_rules
    ADD COLUMN role user_role,
    ADD CONSTRAINT room_rules_room_access_fkey
        FOREIGN KEY (room_id, role) REFERENCES room_access (room_id, role);
