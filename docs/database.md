# Database schema

The PostgreSQL schema is defined by the versioned Goose migrations in `db/migrations/`. Apply them with `make migrate-up`; roll back the latest migration with `make migrate-down` after inspecting its Down section.

The initial migration creates users, buildings, rooms, booking requests and occurrences, room rules, opening hours, date overrides, and audit logs. Migration `00002` adds temporary OAuth state storage. Migration `00003` adds the `equipment` text array to rooms. Existing rooms receive an empty array; the column is required and defaults to `{}` for new rooms.

Migration `00004` limits `booking_status` to `PENDING`, `APPROVED`, and `CANCELLED`, converting existing `REJECTED` booking requests to `PENDING`. Rolling it back restores the `REJECTED` enum label but cannot recover which rows previously had that status.

The complete, copyable DBML representation is in [`schema.dbml`](schema.dbml). It describes the schema after all migrations in this repository, including `oauth_states` and excluding the proposed `external_identities` table, which is not implemented.
