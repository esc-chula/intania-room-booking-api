package postgres

import (
	"testing"
	"time"
)

func TestProjectImportIntegration(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	execSQL(t, pool, `
		INSERT INTO projects (id, code, name, active, created_at, updated_at) VALUES
		('`+migrationProjectID+`', '1002', 'Old name', false, '2000-01-01T00:00:00Z', '2000-01-01T00:00:00Z'),
		(gen_random_uuid(), '1003', 'Same name', true, '2000-01-01T00:00:00Z', '2000-01-01T00:00:00Z'),
		(gen_random_uuid(), '8001', 'Unlisted project', true, '2000-01-01T00:00:00Z', '2000-01-01T00:00:00Z')`)
	catalog := []ProjectSeed{
		{Code: "0042", Name: "โครงการใหม่"},
		{Code: "1002", Name: "New name"},
		{Code: "1003", Name: "Same name"},
	}
	if changed, err := ImportProjects(ctx, pool, catalog, true); err != nil || changed != 2 {
		t.Fatalf("preview changed = %d, %v; want 2", changed, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '0042'`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '1002' AND name = 'Old name'`, 1)
	if changed, err := ImportProjects(ctx, pool, catalog, false); err != nil || changed != 2 {
		t.Fatalf("import changed = %d, %v; want 2", changed, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '0042' AND name = 'โครงการใหม่'
		AND active AND created_at = updated_at`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '1002' AND name = 'New name'
		AND id = '`+migrationProjectID+`' AND NOT active AND created_at = '2000-01-01T00:00:00Z'
		AND updated_at > created_at`, 1)
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code IN ('1003', '8001') AND updated_at = '2000-01-01T00:00:00Z'`, 2)

	var renamedAt time.Time
	if err := pool.QueryRow(ctx, `SELECT updated_at FROM projects WHERE code = '1002'`).Scan(&renamedAt); err != nil {
		t.Fatal(err)
	}
	if changed, err := ImportProjects(ctx, pool, catalog, false); err != nil || changed != 0 {
		t.Fatalf("rerun changed = %d, %v; want 0", changed, err)
	}
	var sameTimestamp bool
	if err := pool.QueryRow(ctx, `SELECT updated_at = $1 FROM projects WHERE code = '1002'`, renamedAt).Scan(&sameTimestamp); err != nil || !sameTimestamp {
		t.Fatalf("rerun changed the timestamp: %v, %v", sameTimestamp, err)
	}

	execSQL(t, pool, `ALTER TABLE projects ADD CHECK (code <> '9002')`)
	invalidBatch := []ProjectSeed{
		{Code: "1002", Name: "Rolled back name"},
		{Code: "9001", Name: "Rolled back insert"},
		{Code: "9002", Name: "Rejected insert"},
	}
	if changed, err := ImportProjects(ctx, pool, invalidBatch, false); err == nil || changed != 0 {
		t.Fatalf("failed import changed = %d, %v; want an error and zero changes", changed, err)
	}
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code IN ('9001', '9002')`, 0)
	assertImportCount(t, pool, `SELECT count(*) FROM projects WHERE code = '1002' AND name = 'New name'`, 1)
}
