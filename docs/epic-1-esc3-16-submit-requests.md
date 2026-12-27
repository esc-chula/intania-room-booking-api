# Create location requests

**Linear parent** ESC3-16 · POST Form to OS

**Related stories** ESC3-8 · Form Permissions, ESC3-10 · Requester Information, ESC3-11 · Booking Rules, ESC3-13 · Extended Hours

## Dependencies and starting point

Start with the existing cookie authentication, profile endpoint, room catalog, and request tables. Agree on the shared POST contract early so the [non-location forms owner](epic-1-esc3-9-non-location-forms.md) can integrate against it. User B submission needs [project validation](epic-1-esc3-15-project-validation.md).

## Shared submission contract

Use the proposed `POST /api/v1/requests` with one matching subtype per request. Set the requester ID, status, IDs, and timestamps on the server. Write the parent, subtype, and children in one PostgreSQL transaction.

Agree with the frontend on the JSON fields, validation errors, and how to handle a lost response after a commit. The proposed success response is `201 Created` with the ID, type, and status. Requests start `PENDING`, with a NULL status for `OTHER`. Use `400` for malformed input, `401` for invalid authentication, `403` for a disallowed type, and `503` when required dependencies are unavailable.

Use the existing profile response for available prefill fields. Agree with the frontend on where to source required contact title, names, student ID, year, department, group, phone, and email. Save allowed edits as a contact snapshot on the request. See the [request schema](schema.dbml) and [profile handoff](epic-1-room-search-and-profile-api.md#get-apiv1authme).

## Requester permissions

This is the remaining backend work for ESC3-8. Check the authenticated user's role against the submitted request type in the shared POST. User A may submit `LOCATION`. User B may submit all five request types. OS and ADMIN have management roles.

## Location rules

- Validate each occurrence's active room, requester access, requestable equipment, attendee counts, and times. Keep the room, times, count, equipment, and remark on each occurrence. Agree on allowed repeat patterns and limits before accepting repeats. Treat room rule descriptions as advisory.
- Evaluate dates in Bangkok. User A needs 14 days' notice. User B can request from today. Resolve hours from date overrides, then role-specific hours, then weekday and weekend defaults. Confirm how public holidays are maintained and what trusted data could support a department Gear Yard exception. Building 100 Floor 3 belongs to Epic 5.
- Confirm how the User A limit of two requests per week counts submission or use dates, cancellations, and imports. Enforce the agreed Bangkok week rule in the create transaction. User B has no weekly cap.
- Validate User B extended-hours selection and require a nonblank remark when selected. Confirm when the checkbox is required, including requests past 20:00, early closes, and room overrides. Agree with the frontend and OS on how overnight times are stored and displayed.
- Require User B organization type, project code and name, request-wide headcount, and location purpose. Use the [shared project validation](epic-1-esc3-15-project-validation.md). Follow the [overlap and cancellation decision](epic-1-backend-plan.md#overlap-and-cancellation-decision) for overlapping requests.

## Acceptance criteria

- A valid one-day request is created through the authenticated POST. Check caller ownership, missing profile fields, editable contact details, and how role changes take effect. A User A POST for any non-location type returns `403` without writing rows.
- Verify that each dated repeat retains its own fields. An invalid occurrence or a child write failure rolls back the whole request.
- Cover the User A day-13/day-14 boundary, User B same-day and past dates, role access, disabled rooms, date overrides, weekday and weekend defaults, and agreed extended-hours boundaries.
- Verify the agreed quota at the Bangkok week boundary. With one place left, only one of two concurrent qualifying posts succeeds. Under the current overlap rule, otherwise valid overlapping requests can both be pending.
- Verify API responses and database permissions, and document the contract in Swagger. The [OS intake assignment](epic-1-esc3-16-os-intake.md) checks retrieval of the created records.
