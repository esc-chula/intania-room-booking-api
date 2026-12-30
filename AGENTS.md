# Repository Guidelines

## Purpose & Current State

The Chula Room Booking API is a Go modular monolith. Keep it simple, maintainable, and easy to change. Use pragmatic Hexagonal Architecture / Ports & Adapters to separate responsibilities without unnecessary interfaces, duplicate models, mapping layers, or framework abstractions.

Currently implemented: environment configuration, structured logging, optional PostgreSQL connectivity, health/readiness endpoints, development Swagger, CI checks, the core schema, optional Google OAuth sign-in with PostgreSQL users, temporary OAuth state storage, and HttpOnly JWT auth cookies, explicit ADMIN and OS bootstrap commands, authenticated cached Google Sheets booking endpoints with per-user rate limiting, and authenticated room search. Auth/user, room, and sheet-booking domain packages, the PostgreSQL user and room repositories, and the Google Sheets reader with a 60-second cache are implemented; other domain packages remain placeholders. The schema includes shared requests and location, equipment, parking, route-change, and other subtypes, plus projects, borrowable equipment, and parking areas. Migration `00011` removes the unused external identities table. Native request APIs, sessions, and external-identity linking are not implemented. Treat the future rules below as design requirements, not existing functionality.

## Project Structure & Module Organization

```text
cmd/api/main.go                              # startup and dependency wiring
internal/config/                             # environment configuration
internal/core/domain/                        # business entities, services, ports
  auth/ user/ sheetbooking/ building/ room/ booking/ audit/ shared/
internal/adapter/primary/http/                # Chi router, handlers, HTTP DTOs
  health/ middleware/
internal/adapter/secondary/repository/postgres/ # direct pgx repositories
internal/adapter/secondary/infrastructure/database/ # pool initialization
internal/adapter/secondary/infrastructure/googlesheets/ # read-only Sheets client
db/migrations/                              # versioned Goose SQL migrations
docs/                                       # generated Swaggo Go/JSON/YAML
.github/workflows/ci.yml                      # automated checks
```

Tests live beside their source files as `*_test.go`. Implemented auth and sheet-booking domain packages use `entity.go` for data types, `port.go` for inbound service and outbound dependency interfaces, and `service.go` for use cases. The user package currently needs only `entity.go`; other domain folders remain placeholders. For new features, useful file names are `entity.go`, `port.go`, and `service.go` in the domain; `handler.go` and `dto.go` in an HTTP feature package; and `room.go` or `booking.go` in the PostgreSQL repository package. Create only files the feature actually needs.

## Architecture & Dependency Rules

```text
HTTP handler → Domain service port → Domain service → Repository/reader port
                                                             ↑
                                             PostgreSQL / Google Sheets adapter
```

- Core domain packages must not import `chi`, `net/http`, `pgx`, Swaggo, configuration/environment packages, or concrete repository implementations.
- `cmd/api/main.go` owns dependency injection and application wiring. Do not add a dependency injection framework.
- HTTP handlers depend on domain service interfaces, while concrete services implement those inbound ports. Keep outbound repository, token, and reader ports in the owning domain package. Bootstrap commands invoke auth domain use cases before repository writes.
- Domain services own business use cases: advance-booking rules, room permissions, opening hours, overrides, submission, cancellation, approval, and conflict checks.
- HTTP handlers decode and validate API input, invoke services, and translate results into HTTP responses. Keep business rules out of handlers and middleware.
- Operational health handlers may use an infrastructure dependency directly; they need no artificial domain service.
- Define ports only when a domain service needs an external dependency. Prefer explicit methods such as `FindApprovedOverlap`, `ListRoomAvailability`, and `ListPendingRequests`; avoid `Repository[T]`, generic CRUD repositories, and base repository frameworks.

A developer should understand a feature without navigating many abstraction layers. Add abstractions only when they solve a demonstrated problem.

## Technology & Representation Choices

Use Chi v5 with ordinary `net/http` handlers, PostgreSQL, direct `pgx/v5` and `pgxpool` access, Goose SQL migrations, Swaggo documentation, and standard `log/slog` logging.

Write explicit, parameterized SQL in PostgreSQL adapters. Do not introduce GORM, another ORM, or sqlc. When database rows match domain entities, scan directly into those entities. Create repository-local row structs only for genuinely different representations, such as joined aggregates or database-specific nullable values.

Keep request DTOs separate when they provide JSON naming, validation, optional inputs, or protection against client-controlled fields. Clients must not set protected fields such as `id`, `status`, `requester_id`, timestamps, or `role`. Response DTOs are useful for hiding fields, formatting, nesting, or API compatibility; they are not mandatory at every boundary. Reuse entities between repository, service, and handler when representations match. Add small conversions only when they differ.

Avoid speculative microservices, Kubernetes, Redis, Kafka, event buses, Huma, interfaces for every type, and factories/mappers for identical structures.

## Build, Test & Development Commands

Use the Go version declared in `go.mod` (currently 1.26.8), Make, a POSIX shell, and Docker Compose. The current module path, `github.com/MadManJJ/room-reservation-api`, is temporary; change it and imports only when the real path is established.

```sh
cp .env.example .env
make tools
make run
```

The process runs without PostgreSQL, but the Sheets endpoints return 503 because authentication is unavailable. Set `DATABASE_URL` and `JWT_SECRET` and run `make db-up` plus `make migrate-up` to enable authentication; add both Google OAuth credentials to enable Google sign-in.

| Command | Purpose |
| --- | --- |
| `make db-up` | Start PostgreSQL 18 and wait for readiness. |
| `make db-down` | Stop Compose while preserving its named data volume. |
| `make tools` | Install pinned Swaggo and Goose binaries into `.bin/`. |
| `make migrate-up` | Apply pending migrations using `DATABASE_URL`. |
| `make migrate-down` | Roll back the latest migration; inspect its impact first. |
| `make bootstrap-admin` | Insert or promote listed student IDs to ADMIN. |
| `make bootstrap-os` | Insert or promote listed student IDs to OS without demoting ADMIN. |
| `make import-rooms` | Load buildings, rooms, requester access, opening hours, and catalog details from `rooms.json`. |
| `make import-projects` | Insert projects or update their names by code from `projects.json`. |
| `make import-location-requests` | Import legacy location requests from the configured Google Sheets tab. |
| `make run` | Source and export `.env`, then run `go run ./cmd/api`. |
| `make fmt` / `make fmt-check` | Apply or check gofmt formatting. |
| `make vet` / `make test` | Run `go vet ./...` / `go test ./...`. |
| `make test-integration` | Run PostgreSQL repository/migration tests without cached results; requires `TEST_DATABASE_URL`. |
| `make smoke` | Build/run the API with disposable PostgreSQL, real migrations/catalog imports, HTTP checks, outage/recovery, and shutdown. |
| `make smoke-container` | Build/run the production image with the shared runtime checks; requires Docker. |
| `make build` | Build the API executable. |
| `go build ./...` | Build all packages, as CI also does. |
| `make swagger` / `make swagger-check` | Regenerate docs or check for generated-document drift. |
| `make check` | Run formatting, vet, tests, API build, and Swagger drift checks. |

Run `make tools` before Swagger or smoke checks. CI keeps a database-free quality job running `make check`, `go build ./...`, and Python workflow tests. Separate required jobs run PostgreSQL 18 integration tests and binary/container smoke checks on PRs and main pushes. Smoke checks own disposable Docker resources, use synthetic credentials without loading `.env`, and never use live Google services. Publish depends on all jobs and pushes the image that passed the container checks. See `README.md` for commands and the four required GitHub check names; branch protection must require them separately.

Run the room import before importing location requests. All import commands accept `DRY_RUN=1`. They use the current schema, and the request import uses a stable per-tab Sheet request number to skip previously imported rows. Legacy approvals keep their source status and any room/time overlaps are reported. See `README.md` for the command sequence and credentials.

## Coding Style & Naming Conventions

Use idiomatic Go and gofmt, including tabs for indentation. Keep package names lowercase, exported identifiers in `CamelCase`, and unexported identifiers in `camelCase`. Follow existing feature/file naming and use descriptive domain operations. Keep framework concerns in adapters and pass request contexts through service and repository calls. Use the standard library before adding dependencies.

## Testing Guidelines

Use standard `testing` and `net/http/httptest`; no heavy test framework is required. Name tests `Test...` in adjacent `*_test.go` files. Follow existing table-driven tests and subtests where useful.

- Domain services: unit tests for business rules, including pending overlaps, approval conflicts, permissions, and cancellation behavior as features arrive.
- HTTP handlers: `httptest` checks for status codes, response contracts, validation, and service error translation.
- Repositories: real PostgreSQL integration tests for handwritten SQL and constraints. User repository tests opt in with `TEST_DATABASE_URL` and use temporary schemas. Transactions and concurrent approvals need integration tests as those features arrive; preserve database-free unit checks.

No numeric coverage threshold is configured. Run relevant focused tests while developing and `make check` before review. For CI/runtime changes, also run `make test-integration` with a disposable database, `make smoke`, and `make smoke-container`. The smoke runner is in `cmd/smoke`; its commands and assertions must fail closed when prerequisites or expected responses are missing. Manual probes supplement automated tests:

```sh
curl -i http://localhost:8080/health
curl -i http://localhost:8080/ready
curl -i http://localhost:8080/swagger/doc.json
```

With the API running without `DATABASE_URL`, both `/health` and `/ready` return 200. When the API is running with a configured database, stopping PostgreSQL should leave `/health` at 200 and change `/ready` to 503. Restart it with `make db-up` afterward.

## Database & Migration Rules

Use explicit Goose migrations under `db/migrations/`, starting with `00001_init_core_schema.sql`, with `-- +goose Up` and `-- +goose Down` sections. Run migrations separately during development/deployment; never auto-run them at API startup. PostgreSQL enum-value additions are irreversible, so their Down section must be a documented no-op.

Migrations `00001`–`00004` establish the original booking schema, OAuth states, room equipment, and three booking statuses. Migration `00005` replaces empty legacy booking tables with shared `requests`, five request subtypes, and `location_request_occurrences`; adds projects, borrowable equipment, parking areas, and external identities; simplifies room rules; and makes opening hours unique per room/day. Up requires empty legacy booking and room-rule tables. Down requires empty new domain tables and room rules, and no non-NULL user titles. See `docs/database.md` for the guards and timestamp conversions. Users retain nullable first/last names, email, student ID, phone, and the normalized-email unique index, and gain nullable `title`. All timestamps are `timestamptz`; defaults exist only where documented in the DBML. OAuth states retain hashed state and the PKCE verifier, with nullable `created_at` metadata. External identities were schema-only and are removed by migration `00011`; Google subjects are not stored. Preserve existing relationships and constraints unless a requirement explicitly changes them.

Important multi-step writes must be atomic. Creating a request and its room reservations belongs in one transaction. Approval must safely coordinate conflict checking, status changes, and audit writes under concurrent requests; an unprotected check followed by an update is insufficient. Keep transaction handling inside repository/application operations, outside HTTP handlers.

Migration `00006` adds optional room remarks and floors, requester eligibility in `room_access`, and role-specific regular opening hours and rules. Migration `00007` makes `room_access` the only source of requestable room equipment. Migration `00008` consolidates catalog remarks in `rooms.remark`. Migration `00010` makes rules apply to the whole room. Only USER_A and USER_B receive requester access entries. OS and ADMIN manage bookings separately. Date overrides apply to the whole room.

The room import fills `rooms.capacity` when `rooms.json` provides a value.

Migration `00011` drops `external_identities` and any stored rows without `CASCADE`; unexpected dependencies cause migration failure. Down restores only the original empty table and constraints, not deleted rows. Users, OAuth states, and authentication behavior are unchanged.

Migration `00012` adds shared organization type, purpose, and request-wide headcount. Migration `00013` moves purpose to the location and parking subtypes and adds a general location remark and an extended-hours selection with a required remark when selected. Migration `00014` adds rules for open-ended weekly location requests. These migrations guard against rollback data loss.

Migration `00015` removes `rooms.code` after checking for stored values. Room search matches room or building names. Deploy that API change before applying the migration. Project codes remain the catalog key.

Migration `00016` adds one `location_request_rooms` row per request and room. It backfills dated and weekly schedules and reports ambiguous historical details through `location_request_room_conflicts`. Migration `00017` removes the duplicate request and room IDs from schedules. Apply `00017` before running the current importer, and deploy a room-search revision that reads through the room row before applying it. Migration `00018` removes the general room remark and request-wide extended-hours fields after verifying surviving copies. Use the updated importer before applying it and review any blockers with the preflight query in `docs/database.md`.

Migration `00019` adds nullable `equipment_requests.purpose` and `parking_requests.remark`. Rollback stops if either new column contains a saved value.

## Booking, Availability & Audit Requirements

A shared `request` has a `request_type` of `LOCATION`, `EQUIPMENT`, `PARKING`, `ROUTE_CHANGE`, or `OTHER`, with a corresponding one-to-one subtype. `requests.status` is the single status for the entire request: `PENDING`, `APPROVED`, or `CANCELLED`. `OTHER` must have NULL status; creation code must explicitly set `PENDING` for other types because status has no database default. A location request can reserve several rooms. Each reserved room shares its equipment, remarks, and extended-hours details across its dated occurrences or weekly rule. Dated occurrences retain individual start and end times and attendee counts. Weekly rules store schedules in Bangkok time. Both use the parent request status. Subtype selection and initial-status behavior belong in future domain use cases; the current schema adds no subtype-matching triggers.

Future submission use cases allow `USER_A` to submit location requests and `USER_B` to submit all five types. For `USER_B`, require an organization choice (`PROJECT`, `ESC69`, or `CLUB`), project name and code, and a request-wide attendee count. Require a nonblank subtype purpose for `USER_B` location, equipment, and parking submissions. Remarks on equipment and parking submissions are optional. The name and code must match the same catalog entry. Save its `project_id` and the submitted name and code on the request. OS and ADMIN retain their management roles.

Occurrences belonging to pending requests may overlap. Conflict becomes authoritative at approval: if an occurrence on another approved request overlaps the same room/time, return HTTP 409. OS must cancel the approved request before replacing it. Keep this policy in the booking service and repository so it can change without scattering rules across handlers.

Availability exposes dated and matching open-ended weekly bookings, pending intervals, opening hours, and special date overrides. It is informational: seeing an overlap does not itself prevent submission. Room search applies 14 days advance notice to USER_A only; USER_B, OS, and ADMIN have no advance notice requirement and their earliest_booking_date is today in Bangkok. Other detailed policies must follow the current specification; do not invent missing semantics.

Important OS actions should append audit history: approval, cancellation of approved requests, room modification/disabling, and rule/opening-hour changes. There is no `REJECTED` status; any future rejection workflow needs an explicit specification. Avoid casual update/delete CRUD for audit logs.

## HTTP, Swagger & Health Contracts

Business routes belong under `/api/v1`. Protected GET `/api/v1/auth/me` returns the current user's profile, omits blank optional fields including `title` and `phone`, and returns 503 when authentication is unavailable. When configured, authentication also provides POST `/api/v1/auth/logout`; Google OAuth uses `/auth/google/login` and `/auth/google/callback` in all environments, while `/auth/google/url` is development-only. Authenticated GET `/api/v1/admin/sheet-bookings` returns filtered, paginated legacy rows from Google Sheets, `/calendar` returns monthly daily counts, and `/weekly` returns room schedules. All active authenticated roles may access these three routes; they return 503 when authentication is unavailable and 401 for missing or invalid cookies. The routes share a per-authenticated-user, per-instance limit of 600 requests per minute with a burst of 600 and return HTTP 429 when exhausted. Authenticated GET `/api/v1/rooms` searches the PostgreSQL room catalog and reports availability for an optional one-day time range. USER_A and USER_B see their own `room_access` catalogs; OS and ADMIN preview the USER_B catalog. Native booking routes remain unimplemented. The `/api/v1/admin` prefix alone provides no authorization: future role-protected routes must explicitly verify the authenticated user's current OS role through the shared role middleware; that middleware always permits ADMIN as the super-role.

Whenever endpoint behavior changes, update Swaggo comments, run `make swagger`, and commit `docs/docs.go`, `docs/swagger.json`, and `docs/swagger.yaml`. Comments document the contract; business logic stays in code. CI detects stale generation, while tests/review must verify annotations match actual behavior.

Swagger uses base path `/` for the root-level probes and OAuth paths. Future business route annotations must include `/api/v1`. Development UI: `http://localhost:8080/swagger/index.html`; Swagger routes return 404 in production.

| Endpoint | Meaning | Response |
| --- | --- | --- |
| `GET /health` | Process liveness; no database query. | 200, `{"status":"ok"}` |
| `GET /ready` | Ready when PostgreSQL is not configured; otherwise checks it with a two-second ping timeout. | 200, `{"status":"ready"}`; otherwise 503, `{"status":"unavailable"}` |

Both probes use `Cache-Control: no-store`. When `DATABASE_URL` is configured, startup requires a successful PostgreSQL ping. Without it, readiness does not query PostgreSQL and the Sheets endpoints fail closed with 503. Preserve graceful shutdown: drain HTTP requests within `SHUTDOWN_TIMEOUT`, then close the pool if configured.

## Authentication, Middleware & Logging

Google OAuth is the browser login flow in development and production, using a short-lived state cookie with a single-use state and PKCE verifier stored in PostgreSQL, PKCE S256, verified ID tokens, and a signed `hd` claim. Only verified `student.chula.ac.th` emails whose local part ends with `21` are eligible. Existing normalized email accounts are not updated, except that OS and ADMIN accounts matched by student ID fill still-blank names from later Google logins. Preloaded OS and ADMIN rows match by student ID and receive only missing profile fields; otherwise a new active USER_A is created. Numeric email local parts become student IDs. The Google subject is not stored. A successful login sets a one-hour HS256 JWT in a host-only, HttpOnly auth cookie and redirects to `FRONTEND_URL`; failures redirect to its `/login` page with a safe error code. Tokens contain no personal data or role. Validate the cookie JWT and load the current active user from PostgreSQL on each protected request; Authorization headers are not accepted and no session storage is used. Disabled/deleted users are rejected and role changes apply immediately. The explicit passwordless ADMIN bootstrap uses `ADMIN_STUDENT_IDS`; the optional OS bootstrap uses `OS_STUDENT_IDS`. Both derive email from the student ID and configured allowed domain, preserve existing profile fields, and reject identity conflicts. JWT_SECRET requires at least 32 non-padding bytes. Logout clears the cookie; password auth, refresh, and server-side revocation are not implemented.

Chi middleware handles infrastructure concerns: request IDs, recovery, structured request logs, cookie authentication, and future authorization. OAuth login and callback redirect; the development URL helper returns JSON. They use Cache-Control: no-store. Domain-specific booking decisions belong in services.

Cloud Run permits public invocation for browser OAuth. Its two default hostnames both reach the service, but the frontend must use the `GOOGLE_REDIRECT_URL` origin for login and authenticated API requests because OAuth state and auth cookies are host-only. The login handler redirects requests on an alternate host to that origin before creating state.

Use structured JSON `log/slog` logs with method, route/path, status, latency, and request ID. Never log OAuth state, authorization codes, tokens, cookies, Authorization headers, database URLs, or request bodies containing personal data. Preserve current query-string redaction, and avoid exposing driver errors containing credentials.

## Configuration & Security

Configuration comes from environment variables. `.env.example` documents local values; the application itself does not load `.env`. `make run` sources it, so use valid shell assignments. Direct `go run` requires exported variables. Migration targets use an exported `DATABASE_URL`, falling back to `.env` when unset.

| Variable | Requirement / default |
| --- | --- |
| `APP_ENV` | `development` or `production`; default `development`. |
| `HTTP_ADDR` | Host:port; default `:8080`. |
| `LOG_LEVEL` | `debug`, `info`, `warn`, or `error`; default `info`. |
| `DATABASE_URL` | Required to authenticate Sheets API requests; when configured, PostgreSQL must be reachable at startup. Required by bootstrap and migration commands. |
| `JWT_SECRET` | Required to authenticate Sheets API requests; at least 32 bytes excluding surrounding whitespace. |
| `ADMIN_STUDENT_IDS` | Required comma-separated numeric IDs ending in `21` for `make bootstrap-admin`. |
| `OS_STUDENT_IDS` | Optional comma-separated numeric IDs ending in `21` for `make bootstrap-os`; empty means no OS rows. |
| `GOOGLE_CLIENT_ID` / `GOOGLE_CLIENT_SECRET` | Optional; set both with PostgreSQL and `JWT_SECRET` to enable Google OAuth. |
| `GOOGLE_REDIRECT_URL` | Google web-client callback URI; defaults to `http://localhost:8080/auth/google/callback`. |
| `FRONTEND_URL` | Frontend origin for login redirects and credentialed CORS; defaults to `http://localhost:3000` locally and must be HTTPS in production. |
| `AUTH_COOKIE_SAME_SITE` | `none` for cross-site HTTPS (production default) or `lax` for same-site deployment (development default). |
| `GOOGLE_ALLOWED_DOMAIN` / `GOOGLE_ALLOWED_SUFFIX` | Eligibility policy; defaults to `student.chula.ac.th` / `21`. |
| `GOOGLE_SPREADSHEET_ID` / `GOOGLE_SHEET_RANGE` | Required for Sheets bookings and the legacy request import. The import uses the tab name and scans from the top of the tab. |
| `GOOGLE_APPLICATION_CREDENTIALS` | Optional standard ADC path for local credentials; deployed workloads may use an attached identity. |
| `DB_MAX_CONNS` / `DB_MIN_CONNS` | Defaults 10 / 0; maximum positive, minimum between zero and maximum. |
| `DB_CONNECT_TIMEOUT` / `SHUTDOWN_TIMEOUT` | Positive durations; defaults `5s` / `10s`. |

Keep production credentials out of code and commits. Compose credentials and `sslmode=disable` are local-only; provide suitable PostgreSQL TLS settings in production. The container defaults to production, runs as non-root, and includes no environment files or credentials.

## Commit & Pull Request Guidelines

Recent history uses concise imperative subjects with `feat:`, `docs:`, and `chore:` prefixes, for example `feat: add swagger docs for check health and readiness`. Follow this convention and keep changes focused.

PR descriptions should state the problem and resulting behavior, link relevant issues/specifications when available, and report validation commands/results. Explain schema changes, migration effects, concurrency choices, and API-contract changes when relevant. Include regenerated Swagger artifacts with endpoint changes. No PR template or screenshot requirement currently exists.

## Source Priority & Instructions for Future Agents

Use sources in this order:

1. Current repository code.
2. This `AGENTS.md` architecture and contributor guide.
3. Current API specification.
4. Current DBML/database design.
5. EPIC/business requirements.
6. Older architecture documents.

The API specification and EPIC referenced by the team are not currently checked into the repository. The implemented database schema is documented in `docs/database.md` and `docs/schema.dbml`. When documents disagree with a newer explicit team decision, follow the latest decision and document the deviation. Do not silently redesign API behavior or database relationships. Keep this guide accurate as future features become implemented, and prefer straightforward Go over speculative abstraction.
