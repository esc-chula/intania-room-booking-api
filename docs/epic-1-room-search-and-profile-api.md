# Epic 1 API handoff for room search and requester profile

Implement `GET /api/v1/rooms` and extend the existing `GET /api/v1/auth/me`. Both use the current `room_auth` cookie and load the active user and role from PostgreSQL. Return JSON with `Cache-Control: no-store`.

## `GET /api/v1/rooms`

Find rooms that match the booking form filters, show whether each room can be selected for the requested time, and supply the metadata for the selected-room panel. The frontend can open that panel from the selected result. The search response includes the room schedule in the same call.

### Query parameters

| Parameter | Behavior |
|---|---|
| `start_at`, `end_at` | Optional pair of RFC 3339 timestamps. The frontend combines the form date and times using `+07:00`. Compare in `Asia/Bangkok`. For this screen, the interval must fit within one Bangkok calendar day and the end must be after the start. Omit both to load the catalog and filter choices. |
| `building_id` | Optional building UUID. Omit for all buildings. |
| `min_capacity` | Optional positive integer. Match rooms with at least this capacity. Rooms without a known capacity are excluded when this filter is applied. |
| `equipment` | Optional repeatable filter, such as `equipment=Projector&equipment=Microphone`. A room must have every requested item. Match whole labels after trimming whitespace and ignoring case. |
| `q`, `location_type` | Optional case-insensitive name or code search, and optional exact location type from the catalog. |

This example searches for a room for 30 people with a projector.

```http
GET /api/v1/rooms?start_at=2027-01-15T18:00:00%2B07:00&end_at=2027-01-15T20:00:00%2B07:00&min_capacity=30&equipment=Projector
```

### `200 OK`

Return the matching visible rooms in building and room order. Include booked and unavailable matches so the UI can explain why they are disabled. The UI can count selectable rooms using `availability.status`. An empty match returns `items: []`. With the time pair omitted, each item's `availability` is `null`, and the frontend can derive filter choices from the returned catalog.

```json
{
  "earliest_booking_date": "2027-01-15",
  "items": [
    {
      "id": "e54e24ab-9402-4e6e-8ab0-751ab0295c06",
      "code": "305",
      "name": "Room 305",
      "building": {
        "id": "94f29018-28d8-48a3-96d7-b2a4961cfcec",
        "name": "ENG 3"
      },
      "location_type": "classroom",
      "capacity": 40,
      "equipment": ["Projector", "Microphone"],
      "description": "Air-conditioned classroom",
      "rules": ["Return the room key after use."],
      "availability": {
        "date": "2027-01-15",
        "opens_at": "2027-01-15T08:00:00+07:00",
        "closes_at": "2027-01-15T20:00:00+07:00",
        "status": "AVAILABLE",
        "reason": null,
        "intervals": [
          {
            "start_at": "2027-01-15T13:00:00+07:00",
            "end_at": "2027-01-15T15:00:00+07:00",
            "status": "APPROVED"
          },
          {
            "start_at": "2027-01-15T18:00:00+07:00",
            "end_at": "2027-01-15T19:00:00+07:00",
            "status": "PENDING"
          }
        ]
      }
    }
  ]
}
```

`code`, `location_type`, `capacity`, and `description` may be `null`. `building` contains its UUID and name. `equipment`, `rules`, and `intervals` are arrays, including when empty. Read requestable equipment from the catalog role's `room_access` entry. A NULL list becomes an empty array. Include each distinct active rule description for the room. The catalog stores optional floor and remark metadata. Room photos are still outside this handoff.

### Availability and room visibility

1. Start with active rooms with a `room_access` entry for the catalog role. User A sees the approved Building 3 set. User B sees the broader approved set. OS and ADMIN may preview the User B catalog using that role's data. Building 100 Floor 3 and the User A evening Gear Yard exception are outside this handoff.
2. Return `earliest_booking_date` as today's Bangkok calendar date plus 14 days. Resolve hours from the room-wide date override, then that weekday's hours for the catalog role, then the defaults of 08:00–20:00 Monday–Friday and 08:00–16:00 Saturday–Sunday. Return `null` for both hour fields on a closed date. For User A, cap the displayed closing time at 20:00. This search covers regular hours. User B overtime with a remark belongs to request submission.
3. Return all pending and approved room intervals that intersect the Bangkok date, sorted by start time and clipped to the date boundaries. Each interval contains only its times and status. An overlap is `booking.start_at < search.end_at` and `booking.end_at > search.start_at`, so adjacent intervals are allowed.

| `availability.status` | When to return it | `reason` |
|---|---|---|
| `UNAVAILABLE` | The date is too soon, the room is closed, or the requested range is outside regular hours. Evaluate these checks in that order. | `ADVANCE_NOTICE_REQUIRED`, `ROOM_CLOSED`, or `OUTSIDE_OPENING_HOURS` |
| `BOOKED` | The range passes the hours and lead-time checks and overlaps an approved occurrence. | `APPROVED_OVERLAP` |
| `AVAILABLE` | The range passes the checks and has no approved overlap. Pending requests remain visible in `intervals` and the room remains selectable. | `null` |

Display room-rule text as advisory notes. A `RESTRICTED` badge would require an explicit booking restriction policy and data. Free-text notes alone are insufficient to derive that status.

### Errors

| Status | When to return it |
|---|---|
| `400 Bad Request` | Malformed filter, missing member of the time pair, or invalid time range. |
| `401 Unauthorized` | Missing or invalid auth cookie, or a disabled or deleted user. |
| `503 Service Unavailable` | Authentication or the room data store is unavailable. |

## `GET /api/v1/auth/me`

Return the signed-in user's current role and profile fields so the booking form can prefill the requester name, title, phone, and email. Reuse the existing route and authentication middleware. Load `title` and `phone` from the current user row. Both columns already exist.

### `200 OK`

```json
{
  "id": "cfebc331-88c5-44b1-a320-a521f90a5817",
  "role": "USER_B",
  "first_name": "Narin",
  "last_name": "Sukjai",
  "email": "narin@example.com",
  "title": "นาย",
  "phone": "0812345678"
}
```

- Preserve the existing `id`, `role`, `email`, `first_name`, and `last_name` contract. `role` is `USER_A`, `USER_B`, `OS`, or `ADMIN`. Preserve omission of blank first and last names.
- Add `title` and `phone` as optional strings. Omit either field when its database value is `NULL` or blank. The UI leaves missing inputs empty. Edits in the booking form become contact details for that request when submitted.
- Keep the response limited to these profile fields. Return `401` for a missing or invalid cookie or an inactive account, and `503` when authentication storage is unavailable or authentication is disabled.

## Implementation and acceptance

- Use the existing Chi router and auth middleware. Mount both read paths with the existing unavailable-auth fallback when auth is disabled. Read search data from PostgreSQL with parameterized queries and put availability rules in the room domain service. Catalog eligibility is seeded by the room import. Migration `00012` adds the location type column. Its values still need approval and can be imported through `rooms.json`. Update the runtime grants for the catalog and booking reads before rollout. See the [router](../internal/adapter/primary/http/router.go) and [database notes](database.md).
- Verify filters, role visibility, one-day time parsing, the 14-day boundary, date overrides and closures, approved and pending overlaps, and adjacent intervals. Verify sparse profiles preserve the existing JSON shape and that both endpoints reject unauthenticated requests.
- Update Swaggo for both endpoints, regenerate the checked-in docs with `make swagger`, and run `make check` before review.
