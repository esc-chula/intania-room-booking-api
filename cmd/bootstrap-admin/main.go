package main

import (
	"context"
	"fmt"
	"os"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/infrastructure/database"
	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/MadManJJ/room-reservation-api/internal/config"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap admin failed:", err)
		os.Exit(1)
	}
}

func run() error {
	c, err := config.LoadBootstrapAdmin()
	if err != nil {
		return err
	}
	ids, err := auth.ParseStudentIDs(c.AdminStudentIDs, c.GoogleAllowedSuffix)
	if err != nil || len(ids) == 0 {
		return fmt.Errorf("ADMIN_STUDENT_IDS must be a nonempty comma-separated list of numeric student IDs ending in %s", c.GoogleAllowedSuffix)
	}
	pool, err := database.Open(context.Background(), c)
	if err != nil {
		return err
	}
	defer pool.Close()
	changed, err := auth.BootstrapUsers(context.Background(), postgres.NewUsers(pool), ids, "ADMIN", c.GoogleAllowedDomain)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "ADMIN bootstrap complete: %d rows inserted or updated\n", changed)
	return nil
}
