package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "room import failed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.LoadImportDatabase()
	if err != nil {
		return err
	}
	data, err := os.ReadFile("rooms.json")
	if err != nil {
		return fmt.Errorf("read room catalog: %w", err)
	}
	var catalog map[string][]string
	if err := json.Unmarshal(data, &catalog); err != nil {
		return errors.New("rooms.json must map building names to arrays of room names")
	}
	pool, err := database.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	result, err := postgres.ImportRooms(ctx, pool, catalog, cfg.ImportDryRun)
	if err != nil {
		return err
	}
	mode, added := "Room import complete", "added"
	if cfg.ImportDryRun {
		mode, added = "Room import preview", "to add"
	}
	fmt.Printf("%s: %d buildings %s, %d reused, %d rooms %s, %d reused\n",
		mode, result.BuildingsAdded, added, result.BuildingsReused, result.RoomsAdded, added, result.RoomsReused)
	return nil
}
