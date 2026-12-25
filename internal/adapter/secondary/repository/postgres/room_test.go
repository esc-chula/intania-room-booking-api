package postgres

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/room"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	buildingThree   = "00000000-0000-0000-0000-0000000000b3"
	buildingHundred = "00000000-0000-0000-0000-0000000000b1"
	room305         = "00000000-0000-0000-0000-000000000305"
	room306         = "00000000-0000-0000-0000-000000000306"
	roomHall        = "00000000-0000-0000-0000-000000000100"
)

func seedRooms(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	execSQL(t, pool, `
		INSERT INTO buildings (id, name) VALUES ('`+buildingThree+`', 'ENG 3'), ('`+buildingHundred+`', 'ENG 100');
		INSERT INTO rooms (id, building_id, code, name, capacity, description, location_type, active) VALUES
			('`+room305+`', '`+buildingThree+`', 'E3-305', 'Room 305', 40, 'Classroom', 'classroom', true),
			('`+room306+`', '`+buildingThree+`', NULL, '306', NULL, NULL, NULL, true),
			('`+roomHall+`', '`+buildingHundred+`', NULL, 'Hall 100%', 30, NULL, 'hall', true),
			('00000000-0000-0000-0000-000000000901', '`+buildingThree+`', NULL, 'Inactive', 40, NULL, NULL, false),
			('00000000-0000-0000-0000-000000000902', '`+buildingThree+`', NULL, 'No access', 40, NULL, NULL, true);
		INSERT INTO room_access (room_id, role, equipment) VALUES
			('`+room305+`', 'USER_A', ARRAY['Projector']),
			('`+room305+`', 'USER_B', ARRAY[' Projector ', 'Microphone', NULL]),
			('`+room306+`', 'USER_A', NULL), ('`+room306+`', 'USER_B', NULL),
			('`+roomHall+`', 'USER_B', ARRAY['projector']),
			('00000000-0000-0000-0000-000000000901', 'USER_B', NULL);
		INSERT INTO room_rules (id, room_id, description, active) VALUES
			(gen_random_uuid(), '`+room305+`', 'Return the key', true), (gen_random_uuid(), '`+room305+`', 'Return the key', true),
			(gen_random_uuid(), '`+room305+`', 'Ask staff', true), (gen_random_uuid(), '`+room305+`', 'Old rule', false)`)
}

func TestListCatalog(t *testing.T) {
	pool := testPool(t)
	seedRooms(t, pool)
	repo := NewRooms(pool)
	for _, tc := range []struct {
		name   string
		role   string
		filter room.Filter
		want   []string
	}{
		{"USER_A catalog", user.RoleUserA, room.Filter{}, []string{room306, room305}},
		{"USER_B catalog in building and room order", user.RoleUserB, room.Filter{}, []string{roomHall, room306, room305}},
		{"building", user.RoleUserB, room.Filter{BuildingID: buildingHundred}, []string{roomHall}},
		{"capacity includes equal and excludes unknown", user.RoleUserB, room.Filter{MinCapacity: 30}, []string{roomHall, room305}},
		{"capacity", user.RoleUserB, room.Filter{MinCapacity: 31}, []string{room305}},
		{"equipment ignores case and spaces", user.RoleUserB, room.Filter{Equipment: []string{"PROJECTOR"}}, []string{roomHall, room305}},
		{"every equipment item is required", user.RoleUserB, room.Filter{Equipment: []string{"projector", "microphone"}}, []string{room305}},
		{"equipment belongs to the role", user.RoleUserA, room.Filter{Equipment: []string{"Microphone"}}, nil},
		{"equipment matches whole labels", user.RoleUserB, room.Filter{Equipment: []string{"Project"}}, nil},
		{"search code", user.RoleUserB, room.Filter{Search: "e3-3"}, []string{room305}},
		{"search name", user.RoleUserB, room.Filter{Search: "HALL"}, []string{roomHall}},
		{"search treats wildcards as text", user.RoleUserB, room.Filter{Search: "%"}, []string{roomHall}},
		{"location type", user.RoleUserB, room.Filter{LocationType: "hall"}, []string{roomHall}},
		{"location type is exact", user.RoleUserB, room.Filter{LocationType: "Hall"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, err := repo.ListCatalog(context.Background(), tc.role, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, item := range items {
				got = append(got, item.ID)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("rooms = %v, want %v", got, tc.want)
			}
		})
	}
	items, err := repo.ListCatalog(context.Background(), user.RoleUserB, room.Filter{BuildingID: buildingThree})
	if err != nil || len(items) != 2 {
		t.Fatalf("rooms: %+v %v", items, err)
	}
	sparse, full := items[0], items[1]
	if sparse.Code != nil || sparse.Capacity != nil || sparse.Description != nil || sparse.LocationType != nil || sparse.Equipment == nil || len(sparse.Equipment) != 0 || sparse.Rules == nil || len(sparse.Rules) != 0 {
		t.Fatalf("sparse room: %+v", sparse)
	}
	if *full.Code != "E3-305" || *full.Capacity != 40 || *full.Description != "Classroom" || *full.LocationType != "classroom" || full.Building != (room.Building{ID: buildingThree, Name: "ENG 3"}) ||
		!reflect.DeepEqual(full.Equipment, []string{" Projector ", "Microphone"}) || !reflect.DeepEqual(full.Rules, []string{"Ask staff", "Return the key"}) {
		t.Fatalf("full room: %+v", full)
	}
}

func TestListHours(t *testing.T) {
	pool := testPool(t)
	seedRooms(t, pool)
	execSQL(t, pool, `
		INSERT INTO room_opening_hours (id, room_id, role, day_of_week, open_time, close_time) VALUES
			(gen_random_uuid(), '`+room305+`', 'USER_A', 7, '08:00', '16:00'),
			(gen_random_uuid(), '`+room305+`', 'USER_B', 7, '09:30', '24:00'),
			(gen_random_uuid(), '`+room305+`', 'USER_B', 1, '10:00', '11:00'),
			(gen_random_uuid(), '`+room306+`', NULL, 7, '01:00', '02:00');
		INSERT INTO room_hour_overrides (id, room_id, override_date, open_time, close_time, is_closed) VALUES
			(gen_random_uuid(), '`+room306+`', '2027-01-17', '12:00', '13:00', false),
			(gen_random_uuid(), '`+room305+`', '2027-01-18', '12:00', '13:00', false),
			(gen_random_uuid(), '`+roomHall+`', '2027-01-17', NULL, NULL, true)`)
	sunday := time.Date(2027, 1, 17, 0, 0, 0, 0, time.FixedZone("ICT", 7*60*60))
	got, err := NewRooms(pool).ListHours(context.Background(), user.RoleUserB, []string{room305, room306, roomHall}, sunday)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]room.Hours{
		room305:  {Regular: &room.Window{Open: 9*time.Hour + 30*time.Minute, Close: 24 * time.Hour}},
		room306:  {Override: &room.Window{Open: 12 * time.Hour, Close: 13 * time.Hour}},
		roomHall: {Closed: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("hours = %+v, want %+v", got, want)
	}
}

func TestListIntervals(t *testing.T) {
	pool := testPool(t)
	seedRooms(t, pool)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_A')`, migrationUserID)
	for i, booking := range []struct{ room, status, start, end string }{
		{room305, "PENDING", "2027-01-15T18:00:00+07:00", "2027-01-15T19:00:00+07:00"},
		{room305, "APPROVED", "2027-01-14T22:00:00+07:00", "2027-01-15T01:00:00+07:00"},
		{room305, "CANCELLED", "2027-01-15T10:00:00+07:00", "2027-01-15T11:00:00+07:00"},
		{room305, "APPROVED", "2027-01-14T22:00:00+07:00", "2027-01-15T00:00:00+07:00"},
		{room305, "APPROVED", "2027-01-16T00:00:00+07:00", "2027-01-16T01:00:00+07:00"},
		{roomHall, "APPROVED", "2027-01-15T10:00:00+07:00", "2027-01-15T11:00:00+07:00"},
	} {
		id := fmt.Sprintf("00000000-0000-0000-0000-%012d", i+1)
		execSQL(t, pool, insertRequestSQL, id, migrationUserID, "LOCATION", booking.status)
		execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, id)
		execSQL(t, pool, `INSERT INTO location_request_occurrences (id, location_request_id, room_id, start_at, end_at)
			VALUES (gen_random_uuid(), $1, $2, ($3::text)::timestamptz, ($4::text)::timestamptz)`, id, booking.room, booking.start, booking.end)
	}
	day := time.Date(2027, 1, 15, 0, 0, 0, 0, time.FixedZone("ICT", 7*60*60))
	got, err := NewRooms(pool).ListIntervals(context.Background(), []string{room305, room306}, day, day.AddDate(0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	intervals := got[room305]
	if len(got) != 1 || len(intervals) != 2 || intervals[0].Status != "APPROVED" || !intervals[0].EndAt.Equal(day.Add(time.Hour)) || intervals[1].Status != "PENDING" || !intervals[1].StartAt.Equal(day.Add(18*time.Hour)) {
		t.Fatalf("intervals = %+v", got)
	}
}

func TestRoomSearchWithImportedCatalog(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	capacity, locationType := int32(40), "classroom"
	catalog := map[string][]RoomSeed{"ENG 3": {{Name: "305", Capacity: &capacity, LocationType: &locationType, Access: map[string]RoomAccessSeed{"USER_A": {}}}}}
	if preview, err := ImportRooms(ctx, pool, catalog, true); err != nil || preview.RoomsWithMetadataChanges != 1 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	for _, changes := range []int{1, 0} {
		if result, err := ImportRooms(ctx, pool, catalog, false); err != nil || result.RoomsWithMetadataChanges != changes {
			t.Fatalf("import: %+v %v", result, err)
		}
	}
	result, err := room.New(NewRooms(pool)).Search(ctx, user.RoleUserA, room.Query{Filter: room.Filter{MinCapacity: 40, LocationType: "classroom"}})
	if err != nil || len(result.Items) != 1 || result.Items[0].Name != "305" {
		t.Fatalf("search: %+v %v", result, err)
	}
	if err := applyMigration(t, pool, "00012_add_room_location_type.sql", "Down"); err == nil || !strings.Contains(err.Error(), "requires empty room location types") {
		t.Fatalf("wanted rollback guard, got %v", err)
	}
	execSQL(t, pool, `UPDATE rooms SET location_type = NULL`)
	for _, direction := range []string{"Down", "Up"} {
		if err := applyMigration(t, pool, "00012_add_room_location_type.sql", direction); err != nil {
			t.Fatalf("%s: %v", direction, err)
		}
	}
	zero, blank := int32(0), " "
	for _, seed := range []RoomSeed{{Name: "305", Capacity: &zero}, {Name: "305", LocationType: &blank}} {
		if _, err := ImportRooms(ctx, pool, map[string][]RoomSeed{"ENG 3": {seed}}, false); err == nil {
			t.Fatalf("invalid seed accepted: %+v", seed)
		}
	}
}
