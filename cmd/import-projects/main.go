package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err := run(ctx, "projects.json")
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "project import failed:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, path string) error {
	catalog, err := readCatalog(path)
	if err != nil {
		return err
	}
	cfg, err := config.LoadImportDatabase()
	if err != nil {
		return err
	}
	pool, err := database.Open(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	changed, err := postgres.ImportProjects(ctx, pool, catalog, cfg.ImportDryRun)
	if err != nil {
		return err
	}
	unchanged := len(catalog) - changed
	if cfg.ImportDryRun {
		fmt.Printf("Project import preview: %d would change, %d unchanged\n", changed, unchanged)
	} else {
		fmt.Printf("Project import complete: %d changed, %d unchanged\n", changed, unchanged)
	}
	return nil
}

func readCatalog(path string) ([]postgres.ProjectSeed, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read project catalog: %w", err)
	}
	if !utf8.Valid(data) {
		return nil, errors.New("project catalog must be UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var catalog []postgres.ProjectSeed
	if err := decoder.Decode(&catalog); err != nil {
		return nil, fmt.Errorf("decode project catalog: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("project catalog must contain one JSON array")
	}
	if len(catalog) == 0 {
		return nil, errors.New("project catalog is empty")
	}
	seen := make(map[string]bool, len(catalog))
	for i, project := range catalog {
		if strings.TrimSpace(project.Code) == "" || strings.TrimSpace(project.Name) == "" {
			return nil, fmt.Errorf("project %d must have a nonblank code and name", i+1)
		}
		if seen[project.Code] {
			return nil, fmt.Errorf("duplicate project code %q", project.Code)
		}
		seen[project.Code] = true
	}
	return catalog, nil
}
