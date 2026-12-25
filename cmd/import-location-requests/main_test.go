package main

import (
	"slices"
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
		{Number: 1, EndDate: date(1)},
		{Number: 2, EndDate: date(2), Request: booking.LegacyLocation{Slots: []booking.LegacySlot{{Start: date(1)}}}},
		{Number: 3, EndDate: date(3)},
		{Number: 4, Problem: "invalid date"},
		{Number: 5, Request: booking.LegacyLocation{WeeklyRule: &booking.LegacyWeeklyRule{StartDate: date(1)}}},
	}}
	// This instant is already November 2 in Bangkok.
	now := time.Date(2026, 11, 1, 17, 0, 0, 0, time.UTC).In(zone)
	if skipped := filterFromToday(&tab, now); skipped != 1 {
		t.Fatalf("skipped %d rows, want 1", skipped)
	}
	var kept []int
	for _, row := range tab.Rows {
		kept = append(kept, row.Number)
	}
	if !slices.Equal(kept, []int{2, 3, 4, 5}) || !tab.Rows[0].Request.Slots[0].Start.Equal(date(1)) {
		t.Fatalf("unexpected remaining rows: %+v", tab.Rows)
	}
}
