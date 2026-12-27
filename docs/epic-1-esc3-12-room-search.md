# Include imported weekly bookings in room availability

**Linear parent** ESC3-17 · Location Status

`GET /api/v1/rooms` already supports the backend search and filters for ESC3-12, including availability for dated bookings. See the [room search handoff](epic-1-room-search-and-profile-api.md).

## Dependencies and starting point

Start with `GET /api/v1/rooms` and the existing catalog. For imported weekly rules, apply migration `00014` and verify the runtime read grant. Follow the current [overlap and cancellation policy](epic-1-backend-plan.md#overlap-and-cancellation-decision) while the team reviews it.

## Scope

Add imported open-ended weekly rules to room availability. For example, an approved weekly Monday booking from 10:00 to 12:00 should mark an otherwise selectable Monday slot at 11:00 as `BOOKED`. The current query reads only dated occurrences and can show that slot as `AVAILABLE`. Merge applicable weekly rules into the existing response using their start date, weekday, Bangkok times, and parent request status. Return only times and status for booked intervals. See the [room repository](../internal/adapter/secondary/repository/postgres/room.go) and [weekly rule notes](database.md#open-ended-weekly-location-requests-migration-00014).

## Acceptance criteria

- Match imported rules on eligible dates in Bangkok and skip dates before the effective start or on other weekdays. An approved overlap marks an otherwise selectable range `BOOKED`. Pending intervals stay visible while the range remains selectable. Cancelled intervals are omitted. Adjacent intervals do not overlap.
- Verify dated and weekly intervals are merged and sorted. Test with PostgreSQL, including a timestamp that converts to a different calendar date in Bangkok. Update the API documentation and document the required database read grant.
