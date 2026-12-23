package postgres

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

type ProjectSeed struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// ImportProjects returns the number of projects added or renamed.
func ImportProjects(ctx context.Context, pool *pgxpool.Pool, catalog []ProjectSeed, dryRun bool) (int, error) {
	codes := make([]string, 0, len(catalog))
	names := make([]string, 0, len(catalog))
	for _, project := range catalog {
		codes = append(codes, project.Code)
		names = append(names, project.Name)
	}
	if dryRun {
		var changed int
		err := pool.QueryRow(ctx, `
			SELECT count(*)
			FROM unnest($1::text[], $2::text[]) AS seed(code, name)
			LEFT JOIN projects ON projects.code = seed.code
			WHERE projects.name IS DISTINCT FROM seed.name`, codes, names).Scan(&changed)
		if err != nil {
			return 0, errors.New("cannot preview project import; check applied migrations")
		}
		return changed, nil
	}
	// A single statement makes the import atomic. Visit codes in the same order on concurrent runs.
	tag, err := pool.Exec(ctx, `
		INSERT INTO projects (id, code, name)
		SELECT gen_random_uuid(), seed.code, seed.name
		FROM unnest($1::text[], $2::text[]) AS seed(code, name)
		ORDER BY seed.code
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, updated_at = CURRENT_TIMESTAMP
		WHERE projects.name IS DISTINCT FROM EXCLUDED.name`, codes, names)
	if err != nil {
		return 0, errors.New("cannot import projects; check applied migrations and catalog values")
	}
	return int(tag.RowsAffected()), nil
}
