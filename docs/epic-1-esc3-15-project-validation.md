# Look up and validate projects

**Linear parent** ESC3-15 · US1-8 Project Code Validation

## Dependencies and starting point

Project lookup and reusable validation can start now using the existing catalog and authentication. Coordinate the shared rules with [location submission](epic-1-esc3-16-submit-requests.md) and [non-location submission](epic-1-esc3-9-non-location-forms.md). Verify the saved project snapshot when their POST integration is ready.

## Current behavior

The project importer loads code and name into PostgreSQL. The table has a unique code and an active flag. There is no project lookup API or native submit-time check. See the [project import](../README.md#import-the-project-catalog) and [request schema](schema.dbml).

## Scope

Add an authenticated code lookup so the User B form can fill the project name. A proposed route is `GET /api/v1/projects/{code}` with a small response containing the code and name. Reuse the same lookup rules during submission. For `PROJECT`, `ESC69`, and `CLUB`, check that the supplied code and name identify the same eligible catalog entry, then save its ID and the submitted code and name as a snapshot.

## Acceptance criteria

- Agree on code and name input normalization. Verify a valid code, an unknown code, an inactive entry, and a code and name mismatch.
- Authorize lookup for the intended requester flow and document the missing-code response. A stale or forged frontend lookup cannot bypass submission validation.
- Successful User B submissions save `project_id`, `project_code`, and `project_name`. Later catalog name changes leave existing request snapshots intact.

The Epic allows manual code and name entry when the catalog has no match. The repository requires a match. A fallback needs an explicit product decision before it changes this scope. Coordinate catalog reads and grants with the [submission owner](epic-1-esc3-16-submit-requests.md).
