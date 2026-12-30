# Database schema

The PostgreSQL schema is defined by the versioned Goose migrations in `db/migrations/`. Apply them with `make migrate-up`; roll back the latest migration with `make migrate-down` after inspecting its Down section.

The initial migration creates users, buildings, rooms, booking requests and occurrences, room rules, opening hours, date overrides, and audit logs. Migration `00002` adds temporary OAuth state storage. Migration `00003` adds the `equipment` text array to rooms. Existing rooms receive an empty array; the column is required and defaults to `{}` for new rooms.

Migration `00004` limits `booking_status` to `PENDING`, `APPROVED`, and `CANCELLED`, converting existing `REJECTED` booking requests to `PENDING`. Rolling it back restores the `REJECTED` enum label but cannot recover which rows previously had that status.

## Shared request schema (migration `00005`)

Migration `00005_expand_request_schema.sql` adopts the cleaned request schema. It leaves earlier migrations unchanged and runs in a single Goose transaction. The complete, copyable representation after all migrations is in [`schema.dbml`](schema.dbml).

SQL migrations remain authoritative: foreign keys use PostgreSQL's default `NOT DEFERRABLE` and `NO ACTION` behavior. DBML exporters may emit `DEFERRABLE INITIALLY IMMEDIATE`; use the migrations to create or upgrade the actual database.

Shared `requests` hold the requester, optional project reference and project snapshot fields, required contact information, timestamps, request type, and request-wide status. Each type has a one-to-one subtype: `location_requests`, `equipment_requests`, `parking_requests`, `route_change_requests`, or `other_requests`. Location requests contain multiple `location_request_occurrences`, each with its own room, times, attendee count, remark, and requested equipment. Equipment requests contain items keyed by request and equipment ID.

The migration adds `projects`, `borrowable_equipment`, `parking_areas`, and `external_identities`, simplifies `room_rules` to description and active state, and makes opening hours unique per room/day. It replaces `booking_status` with `request_status`, retaining only `PENDING`, `APPROVED`, and `CANCELLED`. A check constraint requires NULL status for `OTHER` and a non-NULL status for all other types. Status has no database default: future creation code must explicitly use `PENDING` for non-OTHER requests. Subtype matching and initial-status transitions are future application responsibilities; no triggers enforce them.

These are schema additions, not new request APIs. External-identity linking was never implemented, and migration `00011` removes the unused `external_identities` table. Authentication still resolves users by normalized email/student ID and does not store Google subjects. Nullable `users.title` is also schema-only; user responses and Google profile handling retain their existing split-name contract.

### Data and timestamp handling

Up locks and requires empty `booking_requests`, `booking_occurrences`, and `room_rules` before replacing or removing their structures. It aborts without partial changes if any contain rows; existing bookings require a separate, explicit data migration because the new contact fields cannot be inferred safely. Existing users, buildings, rooms, opening hours, date overrides, audit logs, and OAuth states are preserved. Duplicate opening hours for the same room/day cause the entire migration to roll back and must be resolved before retrying.

Existing timezone-free user, room, and audit timestamps are interpreted as UTC and converted to `timestamptz`. Nullable timestamps remain nullable. Projects, borrowable equipment, and location occurrences require `created_at` and `updated_at` with `now()` defaults; shared requests additionally require `submitted_at` with the same default. Defaults initialize values on insert only: callers must explicitly maintain `updated_at` on later updates. There are no timestamp-update triggers. User repository writes use `CURRENT_TIMESTAMP` so database session timezone settings do not shift stored instants.

The cleaned DBML is adjusted to preserve two existing authentication details: the unique `lower(btrim(email))` index, and OAuth `state_hash`, PKCE `verifier`, and the expiry index. OAuth states gain nullable `created_at` metadata instead of switching to raw state storage. Existing state rows and the current login flow remain compatible.

### Guarded rollback and deployment

Down locks the affected tables and refuses to proceed if any table introduced by `00005`, any room rule, or any non-NULL user title contains data. Preserve or migrate that data explicitly before retrying; rollback never silently discards it. When guards pass, Down restores the migration-`00004` structures and converts user, room, and audit timestamps back to timezone-free UTC values. Users and pending OAuth states/verifiers are retained. The added OAuth `created_at` metadata is removed, even when OAuth states exist.

Apply migrations separately from API startup through `make migrate-up` or the existing deployment workflow. Room search also reads the room catalog and booking tables, so apply the runtime grants in `infra/DATABASE.md` before releasing it. Deploy the timestamp-write change with migration `00005`; ensure older API revisions cannot write using their timezone-free expression under a non-UTC session. When rolling back, coordinate the older API code with restoration of the old timestamp types.

## Room catalog (migration `00006`)

Rooms have optional remarks and floors. `room_access` grants a room to `USER_A` or `USER_B` and can store a role-specific list of requestable equipment. OS and ADMIN keep their separate management roles.

Role-specific weekly hours reference a room access entry. Weekly hours are unique for each room, role, and day, with Monday as 1 and Sunday as 7. A NULL role on an existing hours row leaves that row unassigned. Rules and date overrides apply to the whole room. The importer omits uncertain hours and keeps fees and temporary restrictions as text for review.

Migration `00006` refuses to roll back if room access, remarks, or floors contain data. Preserve the data explicitly before rolling back.

Migration `00007` copies any nonempty shared equipment list into existing room access entries whose lists are NULL, then drops `rooms.equipment`. Explicit role lists, including empty lists, take precedence. If a room still has shared equipment but no access entries, the migration stops without changes. At version `00006`, seed or add reviewed requester access for those rooms before retrying. After migration, a NULL or empty role list provides no requestable equipment. Down restores the empty shared column for compatibility and keeps the equipment lists on the role entries.

Migration `00008` moves access remarks into `rooms.remark`, keeping any existing room note first. It skips blank and duplicate notes. If two roles have different remarks for a room, it reports the room ID and stops without changes. Reconcile those remarks before retrying. Down restores the empty access remark column and leaves consolidated notes on rooms. Apply the migration before importing the updated catalog.

Migration `00009` drops `buildings.code`. Buildings use their UUID for relationships and their name for catalog labels such as `ENG 3`. Any stored codes are removed. Down restores a nullable `varchar` column with NULL values.

Migration `00010` removes role assignments from room rules. It preserves every rule row, including duplicates and inactive rules. Down restores the nullable role and its foreign key with NULL values. Apply the migration before importing the updated catalog.

## External identities removal (migration `00011`)

Migration `00011` drops the unused `external_identities` table and any rows it contains. It does not use `CASCADE`: unexpected dependent objects cause the migration to fail without changes. Down recreates the original empty table, including its UUID primary key, required user foreign key, required provider fields, and unique `(provider, provider_user_id)` constraint; deleted rows are not recovered. Users, OAuth states, and authentication behavior are unchanged. Apply through `make migrate-up`, separately from API startup.

## Shared request details (migration `00012`)

Migration `00012` adds nullable `organization_type`, `purpose`, and request-wide `attendee_count` to `requests`. The organization choices are `PROJECT` (โครงการ), `ESC69`, and `CLUB` (ชมรม). A supplied headcount must be nonnegative. Location occurrences retain their own attendee counts.

Up copies existing location and parking purposes into `requests.purpose` and removes both subtype purpose columns. It stops if a stored purpose belongs to a subtype that disagrees with the parent request type. Down restores location and parking purposes and stops if any organization, request-wide headcount, or purpose without a matching location or parking subtype would be lost.

## Subtype purposes and location remarks (migration `00013`)

Migration `00013` moves `requests.purpose` to `location_requests.purpose` and `parking_requests.purpose` and drops the shared column. Up stops if a stored purpose lacks a matching subtype. Each location request has an optional general `remark`. Selecting `requests_extended_hours` requires `extended_hours_remark` to contain at least one non-whitespace character. The selection defaults to false.

Down restores `requests.purpose` and copies values back from the two subtypes. It stops if a rollback would discard a location remark, extended-hours selection, or purpose on a mismatched subtype.

New imports store column T as location purpose, AC as the general location remark, and AD as the occurrence remark. Previously imported rows keep their combined notes on the occurrences. The importer leaves organization, request-wide headcount, and the extended-hours remark NULL and uses the default extended-hours selection.

## Open-ended weekly location requests (migration `00014`)

Apply `00014` before running the location importer. An open-ended weekly request stores one row in `location_request_weekly_rules` with the room, effective Bangkok start date, weekdays from Sunday (0) to Saturday (6), local start and end times, remark from column AD, and requested equipment. The request carries the status. Approved rules take part in import overlap reporting, and cancelled rules release their future reservations. Dated requests continue to store concrete occurrences.

The migration creates the rule table without rewriting existing requests. Down requires an empty rule table to avoid discarding schedules.

Future submission must allow `USER_A` to create location requests and `USER_B` to create all five request types. `OS` and `ADMIN` have separate management roles. User B submission requires organization, project name and code, and headcount. User B location, equipment, and parking submissions also require their subtype purpose. The submission service must verify that the supplied name and code match the same catalog entry, then store its `project_id` and the submitted name and code as snapshots.

## Room code removal (migration `00015`)

Room relationships use `rooms.id`. Room search and imports use room names. Up drops `rooms.code` and stops if any room has a non-NULL code. Preserve those values and clear the column before retrying. Down restores a nullable `varchar` column with NULL values. Projects retain their unique `code` field.

Deploy the API version that searches by room name before applying `00015`. If rolling back to an API version that queries `rooms.code`, restore the column first.

## Location request rooms (migration `00016`)

A location request can reserve several rooms under one status, purpose, booking pattern, and optional general remark. `location_request_rooms` has one row per request and room. It stores the English room-entry name, equipment list and note, and the extended-hours selection and reason. Selecting extended hours requires a nonblank reason. Dated occurrences carry their own times and headcount. An open-ended rule is unique per reserved room and stores its schedule in Bangkok time.

Up backfills rooms from dated occurrences and weekly rules. It copies a room's note and equipment when all its existing schedules agree. It copies existing request-wide extended-hours values when the request has exactly one room. Conflicting room fields take their defaults until reviewed. The legacy schedule and request fields preserve the original values. Inspect the report as a migration operator:

```sql
SELECT location_request_id, room_id, field
FROM location_request_room_conflicts
ORDER BY location_request_id, room_id, field;
```

Through `00017`, the report also includes request-wide extended-hours values with zero or multiple possible rooms, identified by a NULL room ID. The report can still list a reviewed case while the legacy fields retain differing values. Migration `00016` Down refuses to discard room details the old schema cannot represent or multiple weekly rules for the same request.

The current importer writes one room row for each imported Sheet row. Columns T and AC go to the request's purpose and general remark. Column U supplies the room and schedule equipment lists, and column AD supplies the dated or weekly schedule note. English entry name and equipment-specific notes are blank, and extended hours are unselected.

Room search reads dated and matching open-ended weekly intervals through the room row. A weekly rule contributes an interval on or after its Bangkok start date and on a configured weekday. Approved overlaps can mark a room booked. Pending intervals are informational, and cancelled rules are excluded.

## Schedule room links (migration `00017`)

Dated occurrences and weekly rules reference `location_request_rooms.id` through `location_request_room_id`. Migration `00017` removes their duplicate request and catalog room IDs and the associated constraints and indexes. The room row supplies both IDs, including for the conflict report.

Deploy an API revision that reads through `location_request_rooms` before applying `00017`. Stop any older importer jobs and resume with the updated importer after applying the migration. Down reconstructs the two IDs from each schedule's room row and restores the version `00016` constraints, indexes, and conflict report.

## Unused location booking fields (migration `00018`)

Migration `00018` removes the room's general remark and the old request-wide extended-hours selection and reason. It keeps the general request remark, historical dated and weekly schedule notes, and the room's equipment note and extended-hours fields. The conflict view continues to report schedule remark and equipment differences.

Up stops before any column is dropped if a stored room remark has no exact copy on a schedule for that room, or if a stored request-wide extended-hours pair does not match the values on the request's only room. Retained copies may be identical across several schedules. Requests with zero or several rooms need review when they have request-wide extended-hours values. The migration error reports the total and up to 20 affected request, room, and field entries.

To list every blocker on migration `00017`, run this read-only preflight:

```sql
WITH request_extensions AS (
    SELECT l.request_id, rr.room_id,
        count(rr.id) OVER (PARTITION BY l.request_id) AS room_count,
        rr.requests_extended_hours IS NOT DISTINCT FROM l.requests_extended_hours
            AND rr.extended_hours_remark IS NOT DISTINCT FROM l.extended_hours_remark AS matches_room
    FROM location_requests l
    LEFT JOIN location_request_rooms rr ON rr.location_request_id = l.request_id
    WHERE l.requests_extended_hours OR l.extended_hours_remark IS NOT NULL
), blockers AS (
    SELECT rr.location_request_id, rr.room_id, 'location_request_rooms.remark' AS field
    FROM location_request_rooms rr
    WHERE rr.remark IS NOT NULL
      AND NOT EXISTS (
          SELECT 1 FROM location_request_occurrences o
          WHERE o.location_request_room_id = rr.id AND o.remark = rr.remark
          UNION ALL
          SELECT 1 FROM location_request_weekly_rules w
          WHERE w.location_request_room_id = rr.id AND w.remark = rr.remark
      )
    UNION ALL
    SELECT request_id, room_id, 'location_requests.requests_extended_hours / extended_hours_remark'
    FROM request_extensions WHERE room_count <> 1 OR NOT matches_room
)
SELECT location_request_id, room_id, field
FROM blockers
ORDER BY location_request_id, room_id, field;
```

Review and preserve any flagged values before retrying. Finish older importer runs and switch to the version that omits the room remark before applying `00018`. That importer works on both versions. Down restores the columns, constraint, and conflict view with the old column defaults. The retained schedule and room values remain available, but Down cannot tell which removed columns originally held copies.

## Equipment purpose and parking remark (migration `00019`)

Migration `00019` adds nullable `equipment_requests.purpose` and `parking_requests.remark` text columns. Existing rows receive NULL in the new columns. Equipment and parking remarks are optional. The future submission service must require a nonblank purpose for new equipment and parking requests. Down stops if either new column contains a saved value.

## PostgreSQL integration tests

PostgreSQL integration tests use temporary schemas and opt in with `TEST_DATABASE_URL`:

```sh
TEST_DATABASE_URL='postgres://USER:PASSWORD@localhost:5432/TEST_DB?sslmode=disable' go test ./internal/adapter/secondary/repository/postgres -count=1
```

Use a disposable PostgreSQL database for this command. Tests cover the complete migration chain, upgrades, rollback guards, timestamp conversion/defaults, and existing authentication/bootstrap behavior.
