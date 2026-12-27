# Make submitted requests available to OS

**Linear parent** ESC3-16 · US1-9 POST Form to OS

## Dependencies and starting point

Agree on intake ownership and the read contract now. Test the read with fixtures once the contract is settled. End-to-end verification depends on [location submission](epic-1-esc3-16-submit-requests.md) and [non-location submission](epic-1-esc3-9-non-location-forms.md). If Epic 3 owns the read, depend on its delivery for the handoff.

## Current behavior

OS can access the legacy Sheets endpoints. Those endpoints do not expose the native request tables and are available to all active authenticated roles. The auth adapter has explicit role middleware for a protected OS route, with ADMIN access. See the [router](../internal/adapter/primary/http/router.go) and [auth handler](../internal/adapter/primary/http/auth/handler.go).

## Scope

Confirm the interface OS will use to receive native requests. If Epic 3 provides the required native read in time, coordinate with its owner on the response and release order. Otherwise agree on a minimal OS-only read, such as a paginated `GET /api/v1/admin/requests` with request details available through the agreed contract. OS uses non-location requests for manual follow-up.

## Acceptance criteria

- With synthetic submissions, demonstrate that OS can retrieve a native location request and an example of each non-location form, including `OTHER` with NULL status.
- If an Epic 1 route is needed, enforce OS access via the shared middleware and verify ADMIN access, User A and User B rejection, and unauthorized and unavailable responses. The `/admin` URL prefix alone conveys no privileges.
- Return only the contact and booking fields OS needs for intake and keep them out of logs. Document necessary database read privileges and keep existing Sheets behavior compatible.
- Capture which epic delivers the read and how the frontend integrates it. Approval, rejection, decision notifications, and WeWork delivery are separate work.
