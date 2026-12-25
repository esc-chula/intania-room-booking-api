package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/googlesheets"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/booking"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "location request import failed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	now := time.Now()
	fromToday := false
	switch os.Getenv("FROM_TODAY") {
	case "1":
		fromToday = true
	case "", "0":
	default:
		return fmt.Errorf("FROM_TODAY must be 0 or 1")
	}
	cfg, err := config.LoadLocationImport()
	if err != nil {
		return err
	}
	tab, err := googlesheets.ReadLocationTab(ctx, cfg.SpreadsheetID, cfg.SheetRange, cfg.GoogleAllowedSuffix, now)
	if err != nil {
		return err
	}
	dateSkipped := 0
	if fromToday {
		zone, err := time.LoadLocation("Asia/Bangkok")
		if err != nil {
			return fmt.Errorf("Asia/Bangkok time zone data is unavailable")
		}
		dateSkipped = filterFromToday(&tab, now.In(zone))
	}
	pool, err := database.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	result, err := postgres.ImportLocations(ctx, pool, tab, cfg.GoogleAllowedDomain, cfg.ImportDryRun)
	if err != nil {
		return err
	}
	for _, issue := range result.Skipped {
		fmt.Printf("Skipped Sheet row %d: %s\n", issue.Row, issue.Reason)
	}
	for _, issue := range result.Overlaps {
		fmt.Printf("Sheet row %d: %s\n", issue.Row, issue.Reason)
	}
	mode := "Location request import complete"
	if cfg.ImportDryRun {
		mode = "Location request import preview"
	}
	fmt.Printf("%s: %d requests, %d occurrences, %d open-ended weekly rules, %d new users, %d already imported, %d timeline rows ignored, %d rows skipped, %d approved overlaps\n",
		mode, result.RequestsAdded, result.OccurrencesAdded, result.WeeklyRulesAdded, result.UsersAdded, result.AlreadyImported, tab.Timeline, len(result.Skipped), len(result.Overlaps))
	if fromToday {
		fmt.Printf("Rows skipped because they ended before today: %d\n", dateSkipped)
	}
	return nil
}

func filterFromToday(tab *booking.LegacyLocationTab, now time.Time) int {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	rows := tab.Rows[:0]
	skipped := 0
	for _, row := range tab.Rows {
		if !row.EndDate.IsZero() && row.EndDate.Before(today) {
			skipped++
			continue
		}
		rows = append(rows, row)
	}
	tab.Rows = rows
	return skipped
}
