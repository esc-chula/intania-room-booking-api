package main

import (
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
)

func TestFilterFromToday(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Bangkok")
	if err != nil {
		t.Fatal(err)
	}
	date := func(day int) time.Time { return time.Date(2026, 11, day, 0, 0, 0, 0, zone) }
	tab := booking.LegacyLocationTab{Rows: []booking.LegacyLocationRow{
		{Number: 1, StartDate: date(1), Request: booking.LegacyLocation{Slots: []booking.LegacySlot{{Start: date(3)}}}},
		{Number: 2, StartDate: date(2)},
		{Number: 3, StartDate: date(3)},
		{Number: 4, Problem: "invalid date"},
	}}
	// This instant is already November 2 in Bangkok.
	now := time.Date(2026, 11, 1, 17, 0, 0, 0, time.UTC).In(zone)
	if skipped := filterFromToday(&tab, now); skipped != 1 {
		t.Fatalf("skipped %d rows, want 1", skipped)
	}
	if len(tab.Rows) != 3 || tab.Rows[0].Number != 2 || tab.Rows[1].Number != 3 || tab.Rows[2].Number != 4 {
		t.Fatalf("unexpected remaining rows: %+v", tab.Rows)
	}
}
