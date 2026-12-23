package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	file, err := os.Open("rooms.json")
	if err != nil {
		return fmt.Errorf("read room catalog: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var catalog map[string][]postgres.RoomSeed
	if err := decoder.Decode(&catalog); err != nil {
		return fmt.Errorf("decode rooms.json: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("rooms.json must contain one catalog object")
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
	fmt.Printf("%s: %d buildings %s, %d reused, %d rooms %s, %d reused, %d rooms with metadata changes\n",
		mode, result.BuildingsAdded, added, result.BuildingsReused, result.RoomsAdded, added, result.RoomsReused, result.RoomsWithMetadataChanges)
	return nil
}
