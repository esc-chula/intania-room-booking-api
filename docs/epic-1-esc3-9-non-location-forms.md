# Create non-location requests

**Linear parent** ESC3-9 · Request Booking Form Type

**Related story** ESC3-16 · POST Form to OS

## Dependencies and starting point

Confirm form fields and equipment and parking choices while the shared POST is being designed. Integrate through the shared endpoint and transaction from [Create location requests](epic-1-esc3-16-submit-requests.md). All four forms use the shared requester permissions, contact snapshot, and [User B project validation](epic-1-esc3-15-project-validation.md).

## Scope

User B can submit one of these forms for manual OS follow-up. The subtype and catalog tables already exist. See the [request schema](schema.dbml).

| Type | What the request stores |
| --- | --- |
| `EQUIPMENT` | Equipment IDs and quantities, pickup and return times, optional remark |
| `PARKING` | Parking area ID, plate, optional registration province, entry and exit times, purpose |
| `ROUTE_CHANGE` | Start and end times, route description |
| `OTHER` | Subject and description |

Confirm the equipment and parking inputs with the frontend and who supplies and maintains valid catalog entries. Include authenticated catalog reads if the forms need to load choices. Each choice should provide a stable ID and label, with the equipment unit where needed.

## Acceptance criteria

- Validate required fields, exactly one matching subtype, time order, equipment quantities, and duplicate item IDs. Verify referenced equipment and parking IDs are valid and active.
- Apply the shared User B organization, project, and headcount rules. Save the parent and complete subtype and any child items atomically. Verify that a failed write leaves no partial rows.
- Equipment, parking, and route change start `PENDING`. Other stores NULL status. These forms record a request for OS follow-up.
- If the forms load choices through the API, verify active entries and empty lists. Document the initial catalog load, how to retain stable IDs on updates, and any new Swagger and database grants. Verify that OS can retrieve submitted examples through the [OS intake path](epic-1-esc3-16-os-intake.md).
