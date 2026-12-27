# Epic 1 backend issue plan

Epic 1 (ESC3-1) covers the booking request page. The backend already provides cookie authentication, requester profiles, room search, and the request tables. The five assignments below cover the remaining work. See the [existing API handoff](epic-1-room-search-and-profile-api.md) and [database notes](database.md).

## Assignments and dependencies

Each linked document is one assignment. The Linear IDs show which existing stories it covers. For example, ESC3-8's remaining backend work is the [requester permission check in Create location requests](epic-1-esc3-16-submit-requests.md#requester-permissions).

| Assignment document | Existing Linear stories covered | Dependencies and starting point |
| --- | --- | --- |
| [Create location requests](epic-1-esc3-16-submit-requests.md) | ESC3-8, ESC3-10, ESC3-11, ESC3-13, ESC3-16 | Start the shared POST and transaction using existing auth and schema. Own permissions, contact snapshots, and location rules. User B submission requires project validation. |
| [Create non-location requests](epic-1-esc3-9-non-location-forms.md) | ESC3-9, ESC3-16 | Start confirming fields and catalog choices now. Depends on the shared POST and transaction for integration, and on User B project validation before release. |
| [Look up and validate projects](epic-1-esc3-15-project-validation.md) | ESC3-15 | Start lookup against the imported catalog. Both submission paths use the same User B project check. |
| [Finish room search and availability](epic-1-esc3-12-room-search.md) | ESC3-12, ESC3-17 | Start with the existing room endpoint and imported weekly rules. |
| [Make submitted requests available to OS](epic-1-esc3-16-os-intake.md) | ESC3-16 | Agree on the read contract early. Verify with records from both submission paths. If Epic 3 owns the read, depend on its delivery. |

Agree on the shared POST contract first so both submission owners can work in parallel. Project lookup and room availability can start independently. Verify the OS handoff after both submission paths can create records.

## Overlap and cancellation decision

ESC3-14 is a policy decision for the location submission and room availability owners to confirm with the Epic 3 and 4 owners. The current repository rule allows overlapping pending requests. Only approved overlaps mark a room as booked. Approval must check conflicts atomically and return `409` for an overlapping approved request. Adjacent intervals may coexist, and a cancelled request releases its intervals.

The Epic describes an exclusive hold as soon as a request is submitted. If that rule is adopted, agree on what wins under concurrency, who can cancel each status, how cancellation affects repeated bookings, and when public availability changes. Align the submission, status, import, and cancellation behavior before building the hold. Hand off approval conflicts against dated and imported weekly bookings, concurrent approval checks, and cancellation audit history to the Epic 3 and 4 owners. See the [repository booking rules](../AGENTS.md#booking-availability--audit-requirements).

## Verification

Update Swaggo annotations for API changes, run `make swagger` and `make check`, and use disposable PostgreSQL for integration tests of SQL and concurrent writes. Verify database grants for new reads and writes. See the [development commands](../README.md#tests-and-ci) and [database operations runbook](../infra/DATABASE.md).
