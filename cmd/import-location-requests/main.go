package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/googlesheets"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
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
	cfg, err := config.LoadLocationImport()
	if err != nil {
		return err
	}
	tab, err := googlesheets.ReadLocationTab(ctx, cfg.SpreadsheetID, cfg.SheetRange, cfg.GoogleAllowedSuffix)
	if err != nil {
		return err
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
	fmt.Printf("%s: %d requests, %d occurrences, %d new users, %d already imported, %d timeline rows ignored, %d rows skipped, %d approved overlaps\n",
		mode, result.RequestsAdded, result.OccurrencesAdded, result.UsersAdded, result.AlreadyImported, tab.Timeline, len(result.Skipped), len(result.Overlaps))
	return nil
}
