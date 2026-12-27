# Let OS view submitted requests

**Linear parent** ESC3-16 · US1-9 POST Form to OS, if Epic 1 owns the read

When a student submits an equipment request for two microphones, the submission endpoint saves it. This task gives the OS screen a protected way to list that request and open its details, including the item, quantity, status, and contact information needed for follow-up.

## Dependencies and starting point

Agree on intake ownership and the read contract now. Test the read with fixtures once the contract is settled. End-to-end verification depends on [location submission](epic-1-esc3-16-submit-requests.md) and [non-location submission](epic-1-esc3-9-non-location-forms.md). If Epic 3 owns the read, depend on its delivery for the handoff.

## Current behavior

OS can access the legacy Sheets endpoints. Those endpoints do not expose the native request tables and are available to all active authenticated roles. The auth adapter has explicit role middleware for a protected OS route, with ADMIN access. See the [router](../internal/adapter/primary/http/router.go) and [auth handler](../internal/adapter/primary/http/auth/handler.go).

## Scope

If Epic 3 delivers the needed list and detail access in time for Epic 1, use that API and link its issue as a dependency. If Epic 1 owns the read, add the smallest OS-protected API the screen needs, such as a paginated `GET /api/v1/admin/requests` with request details available through the agreed contract.

## Acceptance criteria

- With synthetic submissions, demonstrate that OS can retrieve a native location request and an example of each non-location form, including `OTHER` with NULL status.
- If an Epic 1 route is needed, enforce OS access via the shared middleware and verify ADMIN access, User A and User B rejection, and unauthorized and unavailable responses. The `/admin` URL prefix alone conveys no privileges.
- Return only the contact and booking fields OS needs for intake and keep them out of logs. Document necessary database read privileges and keep existing Sheets behavior compatible.
- Capture which epic delivers the read and how the frontend integrates it. Approval, rejection, decision notifications, and WeWork delivery are separate work.
