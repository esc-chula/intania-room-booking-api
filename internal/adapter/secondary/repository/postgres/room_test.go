package postgres

import (
	"context"
	"fmt"
	"reflect"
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
		INSERT INTO rooms (id, building_id, name, capacity, description, active) VALUES
			('`+room305+`', '`+buildingThree+`', 'Room 305', 40, 'Classroom', true),
			('`+room306+`', '`+buildingThree+`', '306', NULL, NULL, true),
			('`+roomHall+`', '`+buildingHundred+`', 'Hall 100%', 30, NULL, true),
			('00000000-0000-0000-0000-000000000901', '`+buildingThree+`', 'Inactive', 40, NULL, false),
			('00000000-0000-0000-0000-000000000902', '`+buildingThree+`', 'No access', 40, NULL, true);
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
		{"search room number in name", user.RoleUserB, room.Filter{Search: "305"}, []string{room305}},
		{"search name ignoring case", user.RoleUserB, room.Filter{Search: "HALL"}, []string{roomHall}},
		{"search building ignoring case", user.RoleUserB, room.Filter{Search: "eng 3"}, []string{room306, room305}},
		{"building search respects role", user.RoleUserA, room.Filter{Search: "eng 100"}, nil},
		{"building search respects building filter", user.RoleUserB, room.Filter{Search: "eng 3", BuildingID: buildingHundred}, nil},
		{"building search respects capacity", user.RoleUserB, room.Filter{Search: "eng 3", MinCapacity: 30}, []string{room305}},
		{"building search respects equipment", user.RoleUserB, room.Filter{Search: "eng 3", Equipment: []string{"microphone"}}, []string{room305}},
		{"search full phrase within one name", user.RoleUserB, room.Filter{Search: "ENG 3 Room 305"}, nil},
		{"search treats wildcards as text", user.RoleUserB, room.Filter{Search: "%"}, []string{roomHall}},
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
	if sparse.Capacity != nil || sparse.Description != nil || sparse.Equipment == nil || len(sparse.Equipment) != 0 || sparse.Rules == nil || len(sparse.Rules) != 0 {
		t.Fatalf("sparse room: %+v", sparse)
	}
	if *full.Capacity != 40 || *full.Description != "Classroom" || full.Building != (room.Building{ID: buildingThree, Name: "ENG 3"}) ||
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
		execSQL(t, pool, `WITH reserved_room AS (
				INSERT INTO location_request_rooms (location_request_id, room_id)
				VALUES ($1, $2) RETURNING id, location_request_id, room_id
			)
			INSERT INTO location_request_occurrences (id, location_request_room_id, location_request_id, room_id, start_at, end_at)
			SELECT gen_random_uuid(), id, location_request_id, room_id, ($3::text)::timestamptz, ($4::text)::timestamptz
			FROM reserved_room`, id, booking.room, booking.start, booking.end)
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

func TestRoomSearchIncludesWeeklyRules(t *testing.T) {
	pool := testPool(t)
	seedRooms(t, pool)
	execSQL(t, pool, `INSERT INTO users (id, role) VALUES ($1, 'USER_A')`, migrationUserID)
	for i, status := range []string{"PENDING", "APPROVED", "CANCELLED"} {
		id := fmt.Sprintf("00000000-0000-0000-0000-%012d", i+1)
		execSQL(t, pool, insertRequestSQL, id, migrationUserID, "LOCATION", status)
		execSQL(t, pool, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'WEEKLY')`, id)
		execSQL(t, pool, `WITH reserved_room AS (
				INSERT INTO location_request_rooms (location_request_id, room_id)
				VALUES ($1, $2) RETURNING id, location_request_id, room_id
			)
			INSERT INTO location_request_weekly_rules
				(location_request_room_id, location_request_id, room_id, start_date, weekdays, start_time, end_time)
			SELECT id, location_request_id, room_id, '2099-01-07', ARRAY[3]::smallint[],
				time '10:00' + $3::int * interval '1 hour', time '11:00' + $3::int * interval '1 hour'
			FROM reserved_room`, id, room305, i)
	}
	search := room.New(NewRooms(pool))
	zone := time.FixedZone("ICT", 7*60*60)
	for _, tc := range []struct {
		name          string
		day, from, to int
		status        string
		wantIntervals int
	}{
		{"before effective date", 0, 11, 12, room.StatusAvailable, 0},
		{"wrong weekday", 8, 11, 12, room.StatusAvailable, 0},
		{"approved on effective date", 7, 11, 12, room.StatusBooked, 2},
		{"pending ends at the approved start", 14, 10, 11, room.StatusAvailable, 2},
		{"cancelled starts at the approved end", 14, 12, 13, room.StatusAvailable, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Date(2099, 1, tc.day, tc.from, 0, 0, 0, zone)
			end := time.Date(2099, 1, tc.day, tc.to, 0, 0, 0, zone)
			result, err := search.Search(context.Background(), user.RoleUserB, room.Query{
				Filter: room.Filter{Search: "305"},
				Range:  &room.TimeRange{Start: start.UTC(), End: end.UTC()},
			})
			if err != nil || len(result.Items) != 1 || result.Items[0].Availability == nil {
				t.Fatalf("search = %+v, %v", result, err)
			}
			availability := result.Items[0].Availability
			if availability.Status != tc.status || len(availability.Intervals) != tc.wantIntervals {
				t.Fatalf("availability = %+v, want %s with %d intervals", availability, tc.status, tc.wantIntervals)
			}
			if tc.wantIntervals != 0 {
				pending, approved := availability.Intervals[0], availability.Intervals[1]
				if pending.Status != "PENDING" || approved.Status != "APPROVED" ||
					!pending.StartAt.Equal(time.Date(2099, 1, tc.day, 10, 0, 0, 0, zone)) ||
					!approved.EndAt.Equal(time.Date(2099, 1, tc.day, 12, 0, 0, 0, zone)) {
					t.Fatalf("intervals = %+v", availability.Intervals)
				}
			}
		})
	}
}

func TestRoomSearchWithImportedCatalog(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	capacity := int32(40)
	catalog := map[string][]RoomSeed{"ENG 3": {{Name: "305", Capacity: &capacity, Access: map[string]RoomAccessSeed{"USER_A": {}}}}}
	if preview, err := ImportRooms(ctx, pool, catalog, true); err != nil || preview.RoomsWithMetadataChanges != 1 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	for _, changes := range []int{1, 0} {
		if result, err := ImportRooms(ctx, pool, catalog, false); err != nil || result.RoomsWithMetadataChanges != changes {
			t.Fatalf("import: %+v %v", result, err)
		}
	}
	result, err := room.New(NewRooms(pool)).Search(ctx, user.RoleUserA, room.Query{Filter: room.Filter{MinCapacity: 40}})
	if err != nil || len(result.Items) != 1 || result.Items[0].Name != "305" ||
		result.Items[0].Capacity == nil || *result.Items[0].Capacity != int(capacity) {
		t.Fatalf("search: %+v %v", result, err)
	}
	zero := int32(0)
	invalidCatalog := map[string][]RoomSeed{"ENG 3": {{Name: "305", Capacity: &zero}}}
	if _, err := ImportRooms(ctx, pool, invalidCatalog, false); err == nil {
		t.Fatal("zero capacity accepted")
	}
}
