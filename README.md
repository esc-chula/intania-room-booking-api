# Intania Room Booking API

For the PostgreSQL schema and copyable DBML, see [docs/database.md](docs/database.md).

This API reads legacy room bookings from Google Sheets. The three endpoints below are read-only and require an active authenticated account of any role. Despite the `/admin` path segment, they do not require an OS or ADMIN role. Without PostgreSQL-backed authentication, they return `503 Service Unavailable`.

## Local development

You need Go 1.26.8, Make, Docker Compose, the Google Cloud CLI, a Google Cloud project with the Google Sheets API enabled, Google OAuth credentials, and a spreadsheet that the service account can view.

1. Sign in to `gcloud`, then create local Application Default Credentials (ADC) by impersonating the service account. Your Google account needs permission to impersonate it (for example, `roles/iam.serviceAccountTokenCreator`), and the spreadsheet must be shared with the service account as a Viewer.

   ```sh
   gcloud auth login
   gcloud auth application-default login --impersonate-service-account=YOUR_SERVICE_ACCOUNT@YOUR_PROJECT.iam.gserviceaccount.com
   ```

   `gcloud auth login` alone does not provide credentials to the Go API. It uses ADC to call Sheets with read-only access. See [Google's ADC documentation](https://docs.cloud.google.com/docs/authentication/application-default-credentials). If `GOOGLE_APPLICATION_CREDENTIALS` is set in your shell, ADC uses that file first; unset it to use the impersonated credentials above.

2. Copy the environment file and set the spreadsheet, database, JWT, and Google OAuth values in `.env`:

   ```sh
   cp .env.example .env
   ```

   ```sh
   GOOGLE_SPREADSHEET_ID=your-spreadsheet-id
   GOOGLE_SHEET_RANGE='จองห้อง!A9:AM'
   DATABASE_URL=postgres://chula:localdev@localhost:5432/chula_room_booking?sslmode=disable
   JWT_SECRET=replace-with-at-least-32-random-bytes
   GOOGLE_CLIENT_ID=your-google-client-id
   GOOGLE_CLIENT_SECRET=your-google-client-secret
   ```

   The spreadsheet ID is between `/d/` and `/edit` in its URL. Set the range to the correct tab and data rows; it must start at column A and include column AE. Keep quotes around a range containing spaces or shell-sensitive characters.

3. Start PostgreSQL, apply migrations, and start the API:

   ```sh
   make db-up
   make migrate-up
   make run
   ```

   `make run` loads `.env`. If you use `go run ./cmd/api` directly, export those variables yourself. The default address is `http://localhost:8080`.

## Tests and CI

Run the same checks as CI from the repository root:

```sh
make tools
make check
go build ./...
python3 -m unittest discover -s .github/scripts -p 'test_*.py'
make smoke
make smoke-container
```

`make check` stays database-free. To run the PostgreSQL repository and migration tests, set `TEST_DATABASE_URL` to a disposable PostgreSQL 18 database and run `make test-integration`. This target fails if the variable is missing or the database cannot be reached, and disables Go's test-result cache. The tests use temporary schemas and clean them up afterward. Ordinary `make test` skips those tests when `TEST_DATABASE_URL` is unset.

Both smoke targets need Docker and the pinned Goose binary installed by `make tools`. Each run creates its own PostgreSQL 18 container, network, temporary files, and synthetic credentials, and removes them afterward. They do not load `.env`, use the development database, or require Google/GCP credentials. `make smoke` builds and starts the executable; `make smoke-container` builds the production `linux/amd64` image and runs its normal entrypoint as its non-root user. Set `SMOKE_IMAGE` to change the local image tag (default `room-api:smoke`).

The smoke checks apply all migrations through Goose twice, preview/import/reimport the actual `rooms.json`, and verify catalog data and idempotence. They check probe status, JSON, and cache headers; authenticated profile and room responses; an approved room booking and opening override; database outage/recovery; production Swagger being unavailable; and graceful SIGTERM shutdown. The binary also runs without PostgreSQL to check the documented 503 behavior on protected routes. A malformed catalog must fail startup and the readiness check.

The API always constructs a Google Sheets client at startup. Smoke checks supply synthetic ADC and dummy Sheets settings and block accidental remote HTTP requests with a dead proxy. They do not exercise live Google OAuth or Sheets access. Process exits, failed assertions, startup deadlines, and forced shutdowns fail the target; failures include application and database logs without cookies or tokens.

GitHub Actions runs these jobs on pull requests to `main` and pushes to `main`:

| Required check | Coverage |
| --- | --- |
| `test` | Formatting, vet, unit tests, builds, Swagger drift, Python workflow checks. |
| `database` | Existing PostgreSQL 18 repository and migration tests with `TEST_DATABASE_URL` set. |
| `runtime (binary)` | Real executable, migrations, import, HTTP, outage/recovery, shutdown. |
| `runtime (container)` | Production Docker image with the same runtime checks. |

Configure the repository's branch protection or ruleset to require all four checks on `main`. These settings live in GitHub and are not configured by the workflow file. The main-only `publish` job depends on all checks and downloads the image that passed the container job, then tags and pushes that same image without rebuilding it. Failed runtime logs are retained as artifacts for seven days; the tested image artifact is retained for one day. The existing release workflow continues to require a successful main CI run for the selected commit.

Manual production imports are also available as three separate GitHub Actions. Each defaults to a read-only preview. See the [database operations runbook](infra/DATABASE.md#run-catalog-and-legacy-request-imports) for setup, inputs, and write mode.

## Import the project catalog

After `make migrate-up`, preview and import the catalog in `projects.json` using the exported `DATABASE_URL` or the value in `.env`.

```sh
make import-projects DRY_RUN=1
make import-projects
```

The importer matches projects by code. A name change preserves the project's ID and active status. Both commands report changed and unchanged counts. Projects absent from the catalog are kept.

## Import legacy rooms and location requests

Apply the schema with `make migrate-up`. Preview the room catalog, then load it before previewing requests. These commands use the exported `DATABASE_URL` or fall back to `.env` when it is unset.

```sh
make import-rooms DRY_RUN=1
make import-rooms
make import-location-requests DRY_RUN=1
make import-location-requests
```

Run `make import-location-requests FROM_TODAY=1` to import requests whose Sheet end date in Q is today or later in Bangkok, plus valid open-ended weekly requests. The cutoff selects whole requests, including all occurrences on a selected row. Add `DRY_RUN=1` to preview either mode.

The room import matches by building and room name, preserving IDs used by existing requests. Put `capacity`, `remark`, and `rules` on the room in `rooms.json`. Use the `access` entry for each eligible requester role to specify equipment and regular hours in Bangkok time. Use an `[open, close]` pair in `HH:MM` for `weekdays`, `weekends`, `saturday`, or `sunday`. Omitted fields preserve existing values. The import reuses existing rules with the same text in the same room, including inactive rules. It adds missing access and rules, updates supplied fields and hours, and reports how many rooms have changes. Removing an entry from the file does not remove it from the database.

The request import uses `GOOGLE_SPREADSHEET_ID`, `GOOGLE_SHEET_RANGE`, and the same read-only ADC setup as the API. For example, `GOOGLE_SHEET_RANGE='จองห้อง!A9:AM'` selects the `จองห้อง` tab. The importer scans columns A through AJ from the top of that tab to find the header and import all eligible rows. Keep column A request numbers stable and unique within the tab.

Apply at least migration `00017` before using the location request importer. Column T supplies the request purpose and AC the general request remark. Column U supplies requested equipment, and AD supplies the room-use note on the dated or weekly schedule. Imported rooms start with extended hours unselected.

A weekly row can omit its end date. The importer stores one weekly rule for that row and reports it in the preview and import totals. For a weekly row with no start date in P, the importer uses the Bangkok date of the submission timestamp in AI. If AI is also blank, it uses the Bangkok date of the import. The first reservation falls on the first selected weekday on or after that date. Approved weekly rules are included in overlap reports until the request is cancelled.

Review the preview output for skipped Sheet rows and approved room/time overlaps. Correct skipped rows in the Sheet and rerun the command. Approved overlaps retain their source status. Times are interpreted in Bangkok time. New users receive their configured Chula email and `USER_A` role. The request contact email comes from AJ and can be blank. Existing rooms, users, and imported requests are reused on reruns. Edits to previously imported requests require a separate data correction. Use `DRY_RUN=1` for a read-only preview of either command.

## Google Sheets booking endpoints

View the interactive API docs at [http://localhost:8080/swagger/index.html](http://localhost:8080/swagger/index.html) while the API is running locally.

All three endpoints require the `room_auth` cookie set by Google sign-in and return JSON from a shared 60-second Sheet cache. Missing or invalid authentication returns `401`; unavailable authentication returns `503`; invalid queries return `400`; Sheet fetch failures return `502`. For a `502`, check Sheet access, the enabled Sheets API, and the ID and range in `.env`.

### List bookings

`GET /api/v1/admin/sheet-bookings` returns `{ "items": [], "page": 1, "page_size": 20, "total": 0 }`. Filter by `year` and `month` together, `building`, or `status`. Pagination defaults to page 1 with 20 items; `page_size` can be at most 100.

```sh
curl --cookie 'room_auth=YOUR_AUTH_COOKIE' 'http://localhost:8080/api/v1/admin/sheet-bookings?year=2026&month=11&page=1&page_size=20'
```

### Monthly calendar

`GET /api/v1/admin/sheet-bookings/calendar` requires `year` and `month` and accepts optional `building`. It returns daily booking status and conflict counts in `{ "year": 2026, "month": 11, "days": [...] }`.

```sh
curl --cookie 'room_auth=YOUR_AUTH_COOKIE' 'http://localhost:8080/api/v1/admin/sheet-bookings/calendar?year=2026&month=11&building=ENG%203'
```

### Weekly room schedule

`GET /api/v1/admin/sheet-bookings/weekly` returns `{ "start_date": "...", "end_date": "...", "rooms": [...] }`, including rooms without bookings. Optional `start_date` and `end_date` use `YYYY-MM-DD` and cover at most seven days; the default is today through six days later in Bangkok. `end_date` requires `start_date`. Optional `building` filters the rooms.

The three Sheet endpoints share a per-authenticated-user limit of 600 requests per minute with a burst of 600 on each API instance. Users on the same Wi-Fi network have separate quotas. Excess requests return HTTP 429 with `Retry-After: 1`. The in-memory limit resets when an instance restarts.

```sh
curl --cookie 'room_auth=YOUR_AUTH_COOKIE' 'http://localhost:8080/api/v1/admin/sheet-bookings/weekly?start_date=2026-11-02&end_date=2026-11-08&building=ENG%20100'
```
