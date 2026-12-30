# Cloud SQL deployment and database operations

This procedure targets the university production project and its existing Terraform state. Cloud SQL is billable as soon as it is created. The instance has a public IP for the IAM-authorized Cloud SQL Auth Proxy; no authorized networks are configured. Confirm your organization permits public IPs. The initial instance is single-zone; a zonal outage requires manual recovery.

## 1. Configure GitHub and identities

Merge the changes to `main` so the workflows are available. Protect `main` and create GitHub environments `infra-apply`, `release`, and `database-production`; restrict all three to `main` and set required reviewers, especially for `database-production`. Confirm your GitHub plan supports required reviewers. Anyone who can edit protected workflow files or environment settings can affect production.

Keep the existing repository variables `GCP_PROJECT_ID`, `GCP_REGION`, `GCP_REGISTRY`, `TF_STATE_BUCKET`, `TF_STATE_PREFIX`, `GOOGLE_SPREADSHEET_ID`, `GOOGLE_SHEET_RANGE`, `GCP_WIF_PROVIDER`, `GCP_PUBLISH_SA`, `GCP_TERRAFORM_PLAN_SA`, and `GCP_TERRAFORM_SA`. Add these repository variables:

| Variable | Value |
| --- | --- |
| `GCP_DATABASE_SA` | `github-database@PROJECT_ID.iam.gserviceaccount.com` |
| `GCP_SECRETS_SA` | `github-secrets@PROJECT_ID.iam.gserviceaccount.com` |
| `CLOUD_SQL_CONNECTION_NAME` | `PROJECT_ID:asia-southeast1:room-booking-postgres` |
| `DB_RUNTIME_ENABLED` | `false` for the first infrastructure apply; later `true` |
| `GOOGLE_CLIENT_ID` | Production Google OAuth web client ID |
| `GOOGLE_REDIRECT_URL` | HTTPS API origin plus `/auth/google/callback`, registered with Google OAuth |
| `FRONTEND_URL` | HTTPS frontend origin |
| `RUNTIME_SECRET_VERSIONS` | After syncing, JSON with the three version numbers, for example `{"database-url":"1","jwt-secret":"1","google-client-secret":"1"}` |

Optional repository variables control Cloud Run runtime settings. If unset, Terraform and both deployment workflows use the same defaults as the Go application:

| Variable | Default |
| --- | --- |
| `LOG_LEVEL` | `info` |
| `SHUTDOWN_TIMEOUT` | `10s` |
| `DB_CONNECT_TIMEOUT` | `5s` |
| `GOOGLE_ALLOWED_DOMAIN` | `student.chula.ac.th` |
| `GOOGLE_ALLOWED_SUFFIX` | `21` |

Terraform sets `HTTP_ADDR=:8080` to match the Cloud Run container port. Runtime secrets (`DATABASE_URL`, `JWT_SECRET`, and `GOOGLE_CLIENT_SECRET`) remain in Secret Manager. `ADMIN_STUDENT_IDS` and `OS_STUDENT_IDS` are only used by the bootstrap jobs; Cloud Run uses its attached identity instead of `GOOGLE_APPLICATION_CREDENTIALS`.

In GitHub environment **infra-apply**, add these environment secrets:

- `RUNTIME_DATABASE_URL`: a pgx PostgreSQL connection string for user `room_app`, database `room_booking`, with host `/cloudsql/PROJECT_ID:asia-southeast1:room-booking-postgres`. For a URL, percent-encode special characters in the password and socket host. Example structure: `postgresql://room_app:PASSWORD@/room_booking?host=%2Fcloudsql%2FPROJECT_ID%3Aasia-southeast1%3Aroom-booking-postgres&sslmode=disable`. The Cloud Run proxy encrypts the network connection.
- `JWT_SECRET`: random secret of at least 32 non-padding bytes.
- `GOOGLE_CLIENT_SECRET`: OAuth web client secret corresponding to the client ID.

In GitHub environment **database-production**, add:

- `DATABASE_ADMIN_URL`: `postgresql://postgres:ENCODED_POSTGRES_PASSWORD@127.0.0.1:5433/room_booking?sslmode=disable`. The workflow opens an authenticated encrypted Cloud SQL Auth Proxy on the GitHub runner's localhost port 5433. Percent-encode special characters in the password. This URL is different from `RUNTIME_DATABASE_URL`, which uses the Cloud Run socket.
- `ADMIN_STUDENT_IDS`: comma-separated numeric student IDs ending in `21` to create or promote administrators.
- `OS_STUDENT_IDS`: comma-separated student IDs ending in `21`; update it before running bootstrap OS when membership changes.

Never put these values into Terraform variables, manually typed commands, logs, or repository variables. Goose receives the database URL as an argument on the isolated GitHub runner. Set the `postgres` password in the Cloud SQL console. To create a restricted `room_app` entirely in the browser, open Cloud SQL Studio as `postgres` and run this in the `room_booking` database:

```sql
CREATE ROLE room_app_runtime NOLOGIN;
```

Then, on the instance's Users page, add a built-in user named `room_app` with a separate password. In the Database roles picker, remove `cloudsqlsuperuser` and select `room_app_runtime`. Cloud SQL grants `cloudsqlsuperuser` automatically if a built-in user is created with no custom role. If the custom role is not available in the picker, stop before adding the user. Store both passwords in the organization's approved password manager. If `room_app` already exists, inspect its memberships and privileges before changing it.

Apply the **bootstrap** Terraform stack using its existing local state and correct university project and bucket values. Review its plan: it adds the `github-database` and `github-secrets` service accounts, federation mappings, Cloud SQL Client for the database and API identities, and Cloud SQL/Secret Manager administration for the existing apply identity. The account applying bootstrap must have the necessary IAM permissions. The API's Cloud SQL Client grant lives in bootstrap because the infrastructure workflow cannot edit project IAM. If an earlier infrastructure apply failed at `google_project_iam_member.api_cloudsql`, apply bootstrap again after updating the code, then rerun the infrastructure workflow; keep the existing Terraform state and Cloud SQL instance. Do not create service-account keys. Preserve the existing university state; do not use the personal test example state.

From the repository root, with `TF_VAR_github_repository_id` and `TF_VAR_github_owner_id` set to the existing numeric IDs, review and apply with the university project's actual values:

```sh
terraform -chdir=infra/bootstrap plan -var="project_id=PROJECT_ID" -var="state_bucket_name=STATE_BUCKET" -var="region=asia-southeast1" -out=/tmp/room-booking-bootstrap.tfplan
terraform -chdir=infra/bootstrap apply /tmp/room-booking-bootstrap.tfplan
```

## Run catalog and legacy request imports

The separate **import-rooms**, **import-projects**, and **import-location-requests** Actions run their matching Make targets from `main` through the protected `database-production` environment. They use the same database credentials, target verification, Cloud SQL Auth Proxy, and concurrency group as the bootstrap workflows.

Before the first run, review and apply the updated `infra/bootstrap` stack using the existing state and project values described above. Its federation allowlist must include all three import workflow paths. Apply required migrations before importing. The current location importer requires migration `00017` or later. Load rooms before importing location requests. Projects can be imported independently after migrations.

All three workflows default to a read-only preview (`DRY_RUN=1`). Run the workflow with **apply_changes** unchecked and review the job output. Select **apply_changes** to write (`DRY_RUN=0`). Rooms and projects use the committed `rooms.json` and `projects.json` from the selected `main` commit. Review catalog changes before merging them.

For **import-location-requests**, set repository variables `GOOGLE_SPREADSHEET_ID` and `GOOGLE_SHEET_RANGE`, enable the Google Sheets API in the project, and share the source spreadsheet as Viewer with the service account in `GCP_DATABASE_SA`. The workflow uses federated Application Default Credentials from the authentication step. Verify Sheet access with a preview before applying changes. It needs no service account key file.

The optional **from_today** input defaults to false, importing the full eligible history. Selecting it passes `FROM_TODAY=1`, including requests ending today or later in Bangkok and valid open-ended weekly requests. Review skipped rows and approved overlaps in the output. Reruns reuse imported requests by their stable per-tab Sheet request number. See the README import sections for existing update and rerun behavior.

## 2. Create database and secrets

With `DB_RUNTIME_ENABLED=false`, run **Terraform infrastructure**, review the plan, and approve its `infra-apply` job. This creates the database, empty Secret Manager secrets and IAM bindings while preserving the existing Cloud Run image. Do not omit the existing image or state variables. If the project is new, first follow the registry and state bootstrap in `infra/README.md`, then complete the bootstrap identities before this apply.

In Cloud SQL, set the `postgres` user's password, then create `room_app` with a separate password using Cloud SQL Studio and the Users page as described above. Add the GitHub secrets described above, then run **Sync runtime secrets** and approve it. Record the three numeric version IDs from its job summary and set `RUNTIME_SECRET_VERSIONS` to those values. This workflow adds new versions every time it runs; existing Cloud Run revisions remain pinned to their old versions until the infrastructure is applied again.

## 3. Migrate, bootstrap, and grant runtime access

Migration `00005` requires empty `booking_requests`, `booking_occurrences`, and `room_rules`; it aborts rather than discarding existing rows or inventing required contact fields. It preserves users, resources, audit logs, and OAuth states, treating existing timezone-free timestamps as UTC. Duplicate opening hours for the same room/day must be resolved before applying the new unique constraint. See [the database migration notes](../docs/database.md) before running it. Room search reads some of the new domain tables, so apply the runtime grants below.

Run **migrate-up**, then **bootstrap-admin** and **bootstrap-os**, approving each `database-production` job. They connect as the postgres administrator using a temporary proxy. Admin bootstrap creates or promotes every listed administrator; an empty OS list adds nobody. The workflows use the current `main` commit and are serialized with releases and infrastructure changes. Run **migrate-up** again before releasing API code that uses a newer migration, including the temporary OAuth state table.

In Cloud SQL Studio, connect as `postgres` to `room_booking` and grant the API's login role access through its `room_app_runtime` membership. Run this after all pending migrations and before enabling Cloud Run. The API uses `users`, `oauth_states`, the room catalog, and booking times and statuses. It cannot read the contact details in `requests`; the bootstrap workflows use the separate `postgres` administrator connection:

```sql
GRANT CONNECT ON DATABASE room_booking TO room_app_runtime;
GRANT USAGE ON SCHEMA public TO room_app_runtime;
GRANT SELECT, INSERT, UPDATE ON TABLE public.users TO room_app_runtime;
GRANT SELECT, INSERT, DELETE ON TABLE public.oauth_states TO room_app_runtime;
GRANT SELECT ON TABLE public.buildings, public.rooms, public.room_access, public.room_rules,
    public.room_opening_hours, public.room_hour_overrides TO room_app_runtime;
GRANT SELECT (id, status) ON TABLE public.requests TO room_app_runtime;
GRANT SELECT (id, location_request_room_id, start_at, end_at)
    ON TABLE public.location_request_occurrences TO room_app_runtime;
GRANT SELECT (id, location_request_id, room_id) ON TABLE public.location_request_rooms TO room_app_runtime;
GRANT SELECT (location_request_room_id, start_date, weekdays, start_time, end_time)
    ON TABLE public.location_request_weekly_rules TO room_app_runtime;
```

Check that `pg_has_role('room_app', 'room_app_runtime', 'USAGE')` is true. Verify effective privileges with `has_table_privilege` for table grants and `has_column_privilege` for individual columns. If a future API feature uses another table, grant only the operations it needs as part of that migration. These grants deliberately include no default access to future tables or sequences. Cloud SQL Auth Proxy connection instructions, if using `psql` instead of Studio: https://docs.cloud.google.com/sql/docs/postgres/connect-auth-proxy

Before applying migration `00017`, confirm that all serving API revisions use the room-row joins introduced with `00016` and have the grants above. Finish older location import jobs before migration. Resume imports with the updated workflow after `00017` is applied. If rolling back to an API revision that predates `00016`, roll back `00017` first and restore its earlier column grants on `location_request_occurrences`. The [conflict report](../docs/database.md#location-request-rooms-migration-00016) remains available for reviewing historical details before those fields are retired.

Before applying migration `00018`, finish older location import jobs and use the updated importer that omits the room remark. It works on both `00017` and `00018`. Run the [read-only preflight](../docs/database.md#unused-location-booking-fields-migration-00018) to find historical values that need review. The migration repeats the check before dropping columns.

**migrate-down** rolls back the latest migration. Migration `00005` refuses rollback while any new domain table, room rule, or non-NULL user title contains data; it removes only the added OAuth timestamp metadata while preserving pending states and PKCE verifiers. The initial migration's down section drops all application tables and data. Inspect the migration and backup first. Its protected workflow additionally requires the exact production project ID as its confirmation input; a GitHub environment reviewer must approve it.

## 4. Enable Cloud Run and release

Set repository variable `DB_RUNTIME_ENABLED=true` and verify all OAuth variables and numeric secret versions. For the first public rollout, stage the change across two commits: keep Cloud Run private in the first commit, run **migrate-up**, apply **Terraform infrastructure** to supply the database and OAuth settings, then run **Release** with that commit's successful main CI SHA. In the second commit, enable public invocation and apply **Terraform infrastructure** again. Review and approve each plan. Release rejects pending infrastructure changes, and Terraform preserves the deployed image. If public invocation has already been applied to an older image whose Sheet routes are unprotected, release the authenticated image immediately or restore private invocation until it is deployed.

Cloud Run permits public invocation so the browser can reach `/auth/google/login` and `/auth/google/callback`. The API still requires its own auth cookie on the three Sheet routes. The named tester and frontend service-account invoker grants remain for a possible private rollback; they do not restrict public requests while the Invoker IAM check is disabled. Verify `GOOGLE_REDIRECT_URL` exactly matches the HTTPS API callback URI registered with Google. The frontend must use that callback's API origin for login, `/api/v1/auth/me`, and the Sheet routes so the host-only auth cookie is sent. The handler redirects login requests from Cloud Run's alternate hostname to the callback host before setting the temporary cookie. When making an existing service public, first migrate and release the authenticated API image while Cloud Run is private, then merge and apply the public Terraform change separately. The Terraform workflow preserves the deployed image, and the Release workflow rejects pending infrastructure changes; applying public access before releasing the authenticated image can expose Sheet data.

## 5. Verify and operate

- Check the Cloud Run revision and call `/health` and `/ready` anonymously. The Terraform workflow checks these public probes, the OAuth login redirect, and the three Sheet routes without cookies after apply; it expects 401 when database runtime is enabled. A failed post-apply check does not roll back the apply. After Release, verify each Sheet route returns 401 without a cookie, then check OAuth login, `/api/v1/auth/me`, and logout through the intended frontend. A successful `/ready` verifies the configured database ping, not OAuth.
- In Cloud SQL, confirm successful automated backups and point-in-time recovery. Restore a backup to a **new temporary instance**, validate the schema and users, then delete only that temporary instance. See https://docs.cloud.google.com/sql/docs/postgres/backup-recovery/restore
- Set billing and database resource alerts, and assign two university operators access to the project and recovery documentation. Budget alerts do not stop charges.
- For secret rotation, update the `infra-apply` GitHub secrets, run **Sync runtime secrets**, update all three version IDs in `RUNTIME_SECRET_VERSIONS`, and apply infrastructure to create a new Cloud Run revision. Coordinate database password changes with the deployment; changing a user's password before the new revision is live can interrupt connections. JWT rotation invalidates existing cookies.
