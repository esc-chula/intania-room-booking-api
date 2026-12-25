package main

import (
	"os"
	"reflect"
	"slices"
	"testing"
)

// The API refuses to start when it cannot decode the checked-in catalog.
func TestRoomNamesReadsCheckedInCatalog(t *testing.T) {
	data, err := os.ReadFile("../../rooms.json")
	if err != nil {
		t.Fatal(err)
	}
	rooms, err := roomNames(data)
	if err != nil {
		t.Fatalf("decode rooms.json: %v", err)
	}
	if !slices.Contains(rooms["ENG 3"], "305") {
		t.Fatalf("ENG 3 rooms = %v, want 305 included", rooms["ENG 3"])
	}
	for building, names := range rooms {
		if len(names) == 0 || slices.Contains(names, "") {
			t.Errorf("building %q has missing room names: %q", building, names)
		}
	}
}

func TestRoomNames(t *testing.T) {
	rooms, err := roomNames([]byte(`{"ENG 3":[{"name":"305","floor":3,"access":{"USER_A":{}}},{"name":"306"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string][]string{"ENG 3": {"305", "306"}}; !reflect.DeepEqual(rooms, want) {
		t.Fatalf("rooms = %v, want %v", rooms, want)
	}
	if _, err := roomNames([]byte(`{"ENG 3":["305"]}`)); err == nil {
		t.Fatal("old catalog format accepted")
	}
}
