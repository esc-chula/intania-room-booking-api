-- +goose Up
-- Remove the unused table and any stored identities. Unexpected dependencies
-- must be resolved explicitly rather than dropped with CASCADE.
DROP TABLE external_identities;

-- +goose Down
-- Restore only the original structure; deleted identities are not recovered.
CREATE TABLE external_identities (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users (id),
    provider varchar NOT NULL,
    provider_user_id varchar NOT NULL,
    UNIQUE (provider, provider_user_id)
);
