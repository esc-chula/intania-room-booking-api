package postgres

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type RoomImportResult struct {
	BuildingsAdded, BuildingsReused int
	RoomsAdded, RoomsReused         int
}

type roomSeed struct {
	name  string
	rooms []string
}

func ImportRooms(ctx context.Context, pool *pgxpool.Pool, catalog map[string][]string, dryRun bool) (RoomImportResult, error) {
	var seeds []roomSeed
	buildingNames := make(map[string]bool)
	for _, building := range slices.Sorted(maps.Keys(catalog)) {
		key := catalogKey(building)
		if key == "" || buildingNames[key] || len(catalog[building]) == 0 {
			return RoomImportResult{}, fmt.Errorf("empty or duplicate building, or building without rooms: %q", building)
		}
		buildingNames[key] = true
		seed := roomSeed{name: strings.TrimSpace(building)}
		roomNames := make(map[string]bool)
		for _, room := range catalog[building] {
			key := catalogKey(room)
			if key == "" || roomNames[key] {
				return RoomImportResult{}, fmt.Errorf("empty or duplicate room name %q in building %q", room, building)
			}
			roomNames[key] = true
			seed.rooms = append(seed.rooms, strings.TrimSpace(room))
		}
		seeds = append(seeds, seed)
	}
	if len(seeds) == 0 {
		return RoomImportResult{}, errors.New("room catalog is empty")
	}
	tx, err := beginImport(ctx, pool, dryRun)
	if err != nil {
		return RoomImportResult{}, errors.New("cannot start room import transaction")
	}
	defer tx.Rollback(ctx)
	if !dryRun {
		// The catalog has no unique name constraints. Serialize lookup-and-insert with catalog writes.
		if _, err := tx.Exec(ctx, `LOCK TABLE buildings, rooms IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return RoomImportResult{}, errors.New("cannot lock the room catalog")
		}
	}
	buildings, err := readCatalogIndex(ctx, tx, `SELECT name, id::text FROM buildings`)
	if err != nil {
		return RoomImportResult{}, errors.New("cannot read existing buildings; check applied migrations")
	}
	result := RoomImportResult{}
	for _, seed := range seeds {
		var buildingID string
		rooms := map[string][]string{}
		switch ids := buildings[catalogKey(seed.name)]; len(ids) {
		case 0:
			if !dryRun {
				err := tx.QueryRow(ctx, `INSERT INTO buildings (id, name) VALUES (gen_random_uuid(), $1) RETURNING id::text`, seed.name).Scan(&buildingID)
				if err != nil {
					return RoomImportResult{}, fmt.Errorf("cannot insert building %q", seed.name)
				}
			}
			result.BuildingsAdded++
		case 1:
			buildingID = ids[0]
			rooms, err = readCatalogIndex(ctx, tx, `SELECT name, id::text FROM rooms WHERE building_id = $1::uuid`, buildingID)
			if err != nil {
				return RoomImportResult{}, fmt.Errorf("cannot read rooms in building %q", seed.name)
			}
			result.BuildingsReused++
		default:
			return RoomImportResult{}, fmt.Errorf("ambiguous database building name %q", seed.name)
		}
		for _, name := range seed.rooms {
			switch len(rooms[catalogKey(name)]) {
			case 0:
				if !dryRun {
					_, err := tx.Exec(ctx, `INSERT INTO rooms (id, building_id, name) VALUES (gen_random_uuid(), $1::uuid, $2)`, buildingID, name)
					if err != nil {
						return RoomImportResult{}, fmt.Errorf("cannot insert room %q in building %q", name, seed.name)
					}
				}
				result.RoomsAdded++
			case 1:
				result.RoomsReused++
			default:
				return RoomImportResult{}, fmt.Errorf("ambiguous database room name %q in building %q", name, seed.name)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return RoomImportResult{}, errors.New("cannot commit room import transaction")
	}
	return result, nil
}

func beginImport(ctx context.Context, pool *pgxpool.Pool, dryRun bool) (pgx.Tx, error) {
	if dryRun {
		return pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	}
	return pool.Begin(ctx)
}

func catalogKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func readCatalogIndex(ctx context.Context, tx pgx.Tx, query string, args ...any) (map[string][]string, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	index := make(map[string][]string)
	for rows.Next() {
		var name, id string
		if err := rows.Scan(&name, &id); err != nil {
			return nil, err
		}
		key := catalogKey(name)
		index[key] = append(index[key], id)
	}
	return index, rows.Err()
}
