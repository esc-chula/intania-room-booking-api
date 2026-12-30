package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/adapter/secondary/repository/postgres"
	"github.com/jackc/pgx/v5"
)

func (r *runner) database() error {
	fmt.Println("Starting isolated PostgreSQL 18")
	if _, err := r.command(r.root, nil, "docker", "network", "create", r.network); err != nil {
		return err
	}
	// Pin a free host port: Docker may allocate a different random port after
	// stop/start, but the running API must retain the same database address.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return err
	}
	if _, err := r.command(r.root, nil, "docker", "run", "-d", "--name", r.db,
		"--network", r.network, "--network-alias", "db", "-p", address+":5432",
		"-e", "POSTGRES_USER=smoke", "-e", "POSTGRES_PASSWORD=smoke", "-e", "POSTGRES_DB=smoke", "postgres:18"); err != nil {
		return err
	}
	port, err := r.command(r.root, nil, "docker", "port", r.db, "5432/tcp")
	if err != nil {
		return err
	}
	if _, _, err := net.SplitHostPort(port); err != nil {
		return fmt.Errorf("invalid database port mapping: %w", err)
	}
	r.dsn = "postgres://smoke:smoke@" + port + "/smoke?sslmode=disable&connect_timeout=2"
	r.containerDSN = "postgres://smoke:smoke@db:5432/smoke?sslmode=disable&connect_timeout=2"
	if err := r.waitDatabase(); err != nil {
		return err
	}
	fmt.Println("Applying Goose migrations (including repeat/no-op check)")
	goose := filepath.Join(r.root, ".bin", "goose")
	for range 2 {
		if _, err := r.command(r.root, nil, goose, "-dir", "db/migrations", "postgres", r.dsn, "up"); err != nil {
			return err
		}
	}
	return nil
}

func (r *runner) waitDatabase() error {
	return poll(r.ctx, 45*time.Second, func() error {
		ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
		defer cancel()
		conn, err := pgx.Connect(ctx, r.dsn)
		if err != nil {
			return errors.New("PostgreSQL not ready")
		}
		defer conn.Close(ctx)
		return conn.Ping(ctx)
	})
}

func (r *runner) importCatalog(data []byte) error {
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	before, err := catalogSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	fmt.Println("Checking real catalog import: dry run, import, repeat")
	if _, err := r.command(r.temp, append(r.environment(r.dsn), "DRY_RUN=1"), r.importer); err != nil {
		return err
	}
	after, err := catalogSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	if before != after {
		return errors.New("room import dry run modified catalog tables")
	}
	if _, err := r.command(r.temp, r.environment(r.dsn), r.importer); err != nil {
		return err
	}
	before, err = catalogSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	if _, err := r.command(r.temp, r.environment(r.dsn), r.importer); err != nil {
		return err
	}
	after, err = catalogSnapshot(ctx, conn)
	if err != nil {
		return err
	}
	if before != after {
		return errors.New("repeat room import modified catalog tables")
	}
	var catalog map[string][]postgres.RoomSeed
	if err := json.Unmarshal(data, &catalog); err != nil {
		return err
	}
	rooms, access := 0, 0
	for building, entries := range catalog {
		for _, entry := range entries {
			rooms++
			var id string
			if err := conn.QueryRow(ctx, `SELECT r.id::text FROM rooms r JOIN buildings b ON b.id = r.building_id
				WHERE b.name = $1 AND r.name = $2`, strings.TrimSpace(building), strings.TrimSpace(entry.Name)).Scan(&id); err != nil {
				return fmt.Errorf("imported catalog room missing: %w", err)
			}
			for role := range entry.Access {
				access++
				var exists bool
				if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM room_access WHERE room_id = $1 AND role = $2)`, id, role).Scan(&exists); err != nil || !exists {
					return fmt.Errorf("imported room access missing for %s: %v", role, err)
				}
			}
		}
	}
	for table, want := range map[string]int{"buildings": len(catalog), "rooms": rooms, "room_access": access} {
		var got int
		// Table names come only from this fixed map.
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&got); err != nil {
			return err
		}
		if got != want || got == 0 {
			return fmt.Errorf("imported %s count = %d, want %d (nonempty)", table, got, want)
		}
	}
	return nil
}

func catalogSnapshot(ctx context.Context, conn *pgx.Conn) (string, error) {
	var result strings.Builder
	for _, table := range []string{"buildings", "rooms", "room_access", "room_opening_hours", "room_rules"} {
		var snapshot string
		if err := conn.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text), '[]')::text FROM `+table+` t`).Scan(&snapshot); err != nil {
			return "", err
		}
		result.WriteString(table + ":" + snapshot + "\n")
	}
	return result.String(), nil
}

const smokeUserID = "00000000-0000-0000-0000-000000000021"

// Seed one approved booking to make the HTTP smoke exercise nonempty interval
// scans and a room-wide opening override, as well as the imported catalog.
func (r *runner) seedBooking(day time.Time) (string, error) {
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, r.dsn)
	if err != nil {
		return "", err
	}
	defer conn.Close(context.Background())
	tx, err := conn.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO users (id, first_name, email, student_id, role, active)
		VALUES ($1, 'Smoke', 'smoke@example.invalid', '6500000021', 'USER_B', true)`, smokeUserID)
	if err != nil {
		return "", err
	}
	var roomID string
	if err := tx.QueryRow(ctx, `SELECT r.id::text FROM rooms r JOIN room_access a ON a.room_id = r.id
		WHERE a.role = 'USER_B' ORDER BY r.id LIMIT 1`).Scan(&roomID); err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO room_hour_overrides (id, room_id, override_date, open_time, close_time, is_closed)
		VALUES (gen_random_uuid(), $1, $2, '09:00', '17:00', false)`, roomID, day.Format(time.DateOnly))
	if err != nil {
		return "", err
	}
	var requestID string
	err = tx.QueryRow(ctx, `INSERT INTO requests (id, requester_id, request_type, status,
		contact_title, contact_first_name, contact_last_name, contact_student_id, contact_year,
		contact_department, contact_group, contact_phone, contact_email)
		VALUES (gen_random_uuid(), $1, 'LOCATION', 'APPROVED', 'Test', 'Smoke', 'Test', '6500000021', 1,
		'Test', 'Test', '0000000000', 'smoke@example.invalid') RETURNING id::text`, smokeUserID).Scan(&requestID)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO location_requests (request_id, booking_type) VALUES ($1, 'ONE_DAY')`, requestID); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `WITH reserved_room AS (
			INSERT INTO location_request_rooms (location_request_id, room_id)
			VALUES ($1, $2) RETURNING id, location_request_id, room_id
		)
		INSERT INTO location_request_occurrences (id, location_request_room_id, location_request_id, room_id, start_at, end_at)
		SELECT gen_random_uuid(), id, location_request_id, room_id, $3, $4 FROM reserved_room`,
		requestID, roomID, day.Add(10*time.Hour), day.Add(11*time.Hour)); err != nil {
		return "", err
	}
	return roomID, tx.Commit(ctx)
}
