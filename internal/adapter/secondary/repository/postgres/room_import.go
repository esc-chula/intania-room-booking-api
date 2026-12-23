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
	RoomsWithMetadataChanges        int
}

type RoomSeed struct {
	Name      string                    `json:"name"`
	Floor     *int32                    `json:"floor"`
	Remark    *string                   `json:"remark"`
	Equipment []string                  `json:"equipment"`
	Rules     []string                  `json:"rules"`
	Access    map[string]RoomAccessSeed `json:"access"`
}

type RoomAccessSeed struct {
	Remark    *string             `json:"remark"`
	Equipment []string            `json:"equipment"`
	Rules     []string            `json:"rules"`
	Hours     map[string][]string `json:"hours"`
}

func ImportRooms(ctx context.Context, pool *pgxpool.Pool, catalog map[string][]RoomSeed, dryRun bool) (RoomImportResult, error) {
	buildingsInOrder := slices.Sorted(maps.Keys(catalog))
	buildingNames := make(map[string]bool)
	for _, building := range buildingsInOrder {
		key := catalogKey(building)
		if key == "" || buildingNames[key] || len(catalog[building]) == 0 {
			return RoomImportResult{}, fmt.Errorf("empty or duplicate building, or building without rooms: %q", building)
		}
		buildingNames[key] = true
		roomNames := make(map[string]bool)
		for _, room := range catalog[building] {
			key := catalogKey(room.Name)
			if key == "" || roomNames[key] {
				return RoomImportResult{}, fmt.Errorf("empty or duplicate room name %q in building %q", room.Name, building)
			}
			roomNames[key] = true
		}
	}
	if len(catalog) == 0 {
		return RoomImportResult{}, errors.New("room catalog is empty")
	}
	tx, err := beginImport(ctx, pool, dryRun)
	if err != nil {
		return RoomImportResult{}, errors.New("cannot start room import transaction")
	}
	defer tx.Rollback(ctx)
	if !dryRun {
		// The catalog has no unique name constraints. Serialize lookup-and-insert with catalog writes.
		if _, err := tx.Exec(ctx, `LOCK TABLE buildings, rooms, room_access, room_opening_hours, room_rules IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return RoomImportResult{}, errors.New("cannot lock the room catalog")
		}
	}
	buildings, err := readCatalogIndex(ctx, tx, `SELECT name, id::text FROM buildings`)
	if err != nil {
		return RoomImportResult{}, errors.New("cannot read existing buildings; check applied migrations")
	}
	result := RoomImportResult{}
	for _, building := range buildingsInOrder {
		buildingName := strings.TrimSpace(building)
		var buildingID string
		rooms := map[string][]string{}
		switch ids := buildings[catalogKey(buildingName)]; len(ids) {
		case 0:
			if !dryRun {
				err := tx.QueryRow(ctx, `INSERT INTO buildings (id, name) VALUES (gen_random_uuid(), $1) RETURNING id::text`, buildingName).Scan(&buildingID)
				if err != nil {
					return RoomImportResult{}, fmt.Errorf("cannot insert building %q", buildingName)
				}
			}
			result.BuildingsAdded++
		case 1:
			buildingID = ids[0]
			rooms, err = readCatalogIndex(ctx, tx, `SELECT name, id::text FROM rooms WHERE building_id = $1::uuid`, buildingID)
			if err != nil {
				return RoomImportResult{}, fmt.Errorf("cannot read rooms in building %q", buildingName)
			}
			result.BuildingsReused++
		default:
			return RoomImportResult{}, fmt.Errorf("ambiguous database building name %q", buildingName)
		}
		for _, room := range catalog[building] {
			name := strings.TrimSpace(room.Name)
			var roomID *string // nil during a preview when the room does not exist yet
			switch ids := rooms[catalogKey(name)]; len(ids) {
			case 0:
				if !dryRun {
					var id string
					err := tx.QueryRow(ctx, `INSERT INTO rooms (id, building_id, name) VALUES (gen_random_uuid(), $1::uuid, $2) RETURNING id::text`, buildingID, name).Scan(&id)
					if err != nil {
						return RoomImportResult{}, fmt.Errorf("cannot insert room %q in building %q", name, buildingName)
					}
					roomID = &id
				}
				result.RoomsAdded++
			case 1:
				roomID = &ids[0]
				result.RoomsReused++
			default:
				return RoomImportResult{}, fmt.Errorf("ambiguous database room name %q in building %q", name, buildingName)
			}
			changed, err := importRoomMetadata(ctx, tx, roomID, room, dryRun)
			if err != nil {
				return RoomImportResult{}, fmt.Errorf("room %q in building %q: %w", name, buildingName, err)
			}
			if changed {
				result.RoomsWithMetadataChanges++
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
