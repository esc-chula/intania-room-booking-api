# Finish room search and availability

**Linear stories** ESC3-12 · Room Filter and Search, ESC3-17 · Location Status

## Dependencies and starting point

Start with `GET /api/v1/rooms` and the existing catalog. For imported weekly rules, apply migration `00014` and verify the runtime read grant. Follow the current [overlap and cancellation policy](epic-1-backend-plan.md#overlap-and-cancellation-decision) while the team reviews it.

## Scope

Check the form against the existing building, capacity, equipment, name, and time filters. The frontend can use `availability.status = AVAILABLE` to show selectable options. Correct the earlier handoff to reflect the 14-day lead time for User A and Bangkok today for User B, OS, and ADMIN. Reintroducing room type or exposing disabled or inaccessible rooms requires an agreed catalog or visibility change. See the [room search handoff](epic-1-room-search-and-profile-api.md).

Room search reads dated occurrences today. Add imported weekly rules that apply to the selected Bangkok date and merge them into the existing interval response. Use each rule's start date, weekday, local times, and parent request status. Return only times and status for booked intervals. See the [room repository](../internal/adapter/secondary/repository/postgres/room.go) and [weekly rule notes](database.md#open-ended-weekly-location-requests-migration-00014).

## Acceptance criteria

- Confirm the supported frontend filters and document remaining product decisions. Check search by room or building name, repeatable equipment, unknown capacity, empty results, and catalog-only requests.
- Match imported rules on eligible dates in Bangkok and skip dates before the effective start or on other weekdays. An approved overlap marks an otherwise selectable range `BOOKED`. Pending intervals stay visible while the range remains selectable. Cancelled intervals are omitted. Adjacent intervals do not overlap.
- Verify dated and weekly intervals are merged and sorted. Test with PostgreSQL, including a timestamp that converts to a different calendar date in Bangkok. Update the API documentation and document the required database read grant.
