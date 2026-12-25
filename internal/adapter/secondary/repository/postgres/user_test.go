package postgres

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Integration tests use a temporary schema and never the application's tables.
func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return testPoolAtVersion(t, 0)
}

// A zero version applies every migration; older versions exercise upgrade paths.
func testPoolAtVersion(t *testing.T, version int) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL integration tests")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("auth_test_%d", time.Now().UnixNano())
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		_ = admin.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+quoted+" CASCADE"); err != nil {
			t.Error(err)
		}
		_ = admin.Close(ctx)
	})
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	// Exercise timezone-independent migration conversions and repository writes.
	config.ConnConfig.RuntimeParams["timezone"] = "Asia/Bangkok"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	files, err := filepath.Glob("../../../../../db/migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for i, file := range files {
		if version != 0 && i >= version {
			break
		}
		if err := applyMigration(t, pool, filepath.Base(file), "Up"); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	return pool
}

func migration(t *testing.T, name, direction string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../../../../db/migrations", name))
	if err != nil {
		t.Fatal(err)
	}
	up, down, found := strings.Cut(string(data), "-- +goose Down")
	if !found {
		t.Fatal("missing Down migration")
	}
	if direction == "Down" {
		return down
	}
	return strings.TrimPrefix(up, "-- +goose Up")
}

// Each SQL file runs atomically, as it does under Goose. StatementBegin/End
// annotations are SQL comments, so pgx can execute the whole section directly.
func applyMigration(t *testing.T, pool *pgxpool.Pool, name, direction string) error {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, migration(t, name, direction)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func TestUsersIntegration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	u, err := repo.ResolveGoogleUser(ctx, "6500000021@student.chula.ac.th", "6500000021", "First", "Last")
	if err != nil || u.Role != user.RoleUserA || u.FirstName != "First" || u.LastName != "Last" || !u.Active {
		t.Fatalf("create Google user: %+v %v", u, err)
	}
	again, err := repo.ResolveGoogleUser(ctx, u.Email, "6500000021", "Changed", "Changed")
	if err != nil || again != u {
		t.Fatalf("repeat login changed user: %+v %v", again, err)
	}
	if _, err := repo.ResolveGoogleUser(ctx, u.Email, "9999999921", "", ""); !errors.Is(err, auth.ErrIdentityConflict) {
		t.Fatalf("mismatched existing student ID accepted: %v", err)
	}
	if found, err := repo.FindUserByID(ctx, u.ID); err != nil || found != u {
		t.Fatalf("find user: %+v %v", found, err)
	}
	if _, err := repo.ResolveGoogleUser(ctx, "john21@student.chula.ac.th", "", "John", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, role) VALUES (gen_random_uuid(), 'DUPLICATE@STUDENT.CHULA.AC.TH', 'USER_A')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, role) VALUES (gen_random_uuid(), 'duplicate@student.chula.ac.th', 'USER_A')`); err == nil {
		t.Fatal("normalized-email duplicate accepted")
	}
	if _, err := repo.FindUserByID(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("missing user: %v", err)
	}
}

func TestFindUserProfileFields(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	for _, tc := range []struct {
		name                 string
		title, phone         any
		wantTitle, wantPhone string
	}{
		{name: "values", title: "นาย", phone: "0812345678", wantTitle: "นาย", wantPhone: "0812345678"},
		{name: "null"},
		{name: "blank", title: "", phone: "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var id string
			if err := pool.QueryRow(ctx, `INSERT INTO users (id, title, phone, role, active) VALUES (gen_random_uuid(), $1, $2, 'USER_B', true) RETURNING id::text`, tc.title, tc.phone).Scan(&id); err != nil {
				t.Fatal(err)
			}
			u, err := repo.FindUserByID(ctx, id)
			if err != nil || u.Title != tc.wantTitle || u.Phone != tc.wantPhone {
				t.Fatalf("profile: %+v %v", u, err)
			}
		})
	}
}

func TestBootstrapUsersIntegration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	domain := "student.chula.ac.th"
	changed, err := repo.SeedUsers(ctx, []string{"6730000021", "6740000021"}, user.RoleOS, domain)
	if err != nil || changed != 2 {
		t.Fatalf("seed OS: %d %v", changed, err)
	}
	changed, err = repo.SeedUsers(ctx, []string{"6780000021"}, user.RoleAdmin, domain)
	if err != nil || changed != 1 {
		t.Fatalf("seed new ADMIN: %d %v", changed, err)
	}
	var first, last *string
	if err := pool.QueryRow(ctx, `SELECT first_name, last_name FROM users WHERE student_id = '6730000021'`).Scan(&first, &last); err != nil || first != nil || last != nil {
		t.Fatalf("new names: %v %v %v", first, last, err)
	}
	if err := pool.QueryRow(ctx, `SELECT first_name, last_name FROM users WHERE student_id = '6780000021'`).Scan(&first, &last); err != nil || first != nil || last != nil {
		t.Fatalf("new ADMIN names: %v %v %v", first, last, err)
	}
	osUser, err := repo.ResolveGoogleUser(ctx, "6730000021@student.chula.ac.th", "6730000021", "OS", "")
	if err != nil || osUser.Role != user.RoleOS || osUser.FirstName != "OS" || osUser.Email != "6730000021@student.chula.ac.th" {
		t.Fatalf("OS login: %+v %v", osUser, err)
	}
	osUser, err = repo.ResolveGoogleUser(ctx, osUser.Email, osUser.StudentID, "Changed", "Student")
	if err != nil || osUser.FirstName != "OS" || osUser.LastName != "Student" {
		t.Fatalf("OS name fill: %+v %v", osUser, err)
	}
	changed, err = repo.SeedUsers(ctx, []string{"6730000021", "6740000021"}, user.RoleAdmin, domain)
	if err != nil || changed != 2 {
		t.Fatalf("promote ADMIN: %d %v", changed, err)
	}
	changed, err = repo.SeedUsers(ctx, []string{"6730000021", "6740000021"}, user.RoleOS, domain)
	if err != nil || changed != 0 {
		t.Fatalf("ADMIN demoted: %d %v", changed, err)
	}
	admin, err := repo.ResolveGoogleUser(ctx, "6740000021@student.chula.ac.th", "6740000021", "Admin", "Surname")
	if err != nil || admin.Role != user.RoleAdmin || admin.FirstName != "Admin" || admin.LastName != "Surname" {
		t.Fatalf("ADMIN login: %+v %v", admin, err)
	}
	admin, err = repo.ResolveGoogleUser(ctx, admin.Email, admin.StudentID, "Changed", "Changed")
	if err != nil || admin.FirstName != "Admin" || admin.LastName != "Surname" {
		t.Fatalf("ADMIN names overwritten: %+v %v", admin, err)
	}
	changed, err = repo.SeedUsers(ctx, []string{"6730000021", "6740000021"}, user.RoleAdmin, domain)
	if err != nil || changed != 0 {
		t.Fatalf("repeat ADMIN: %d %v", changed, err)
	}
}

func TestBootstrapExistingUsersAndConflicts(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	domain := "student.chula.ac.th"
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, student_id, first_name, role) VALUES (gen_random_uuid(), '6790000021', 'Preserved', 'USER_B')`); err != nil {
		t.Fatal(err)
	}
	changed, err := repo.SeedUsers(ctx, []string{"6790000021"}, user.RoleOS, domain)
	if err != nil || changed != 1 {
		t.Fatalf("student-only match: %d %v", changed, err)
	}
	matched, err := repo.ResolveGoogleUser(ctx, "6790000021@student.chula.ac.th", "6790000021", "Changed", "Last")
	if err != nil || matched.Role != user.RoleOS || matched.Email != "6790000021@student.chula.ac.th" || matched.FirstName != "Preserved" || matched.LastName != "Last" {
		t.Fatalf("student-only login: %+v %v", matched, err)
	}
	var existingID string
	if err := pool.QueryRow(ctx, `INSERT INTO users (id, email, first_name, phone, role, active) VALUES (gen_random_uuid(), '6720000021@STUDENT.CHULA.AC.TH', 'Existing', '123', 'USER_A', false) RETURNING id::text`).Scan(&existingID); err != nil {
		t.Fatal(err)
	}
	changed, err = repo.SeedUsers(ctx, []string{"6720000021"}, user.RoleAdmin, domain)
	if err != nil || changed != 1 {
		t.Fatalf("email-only match: %d %v", changed, err)
	}
	var id, student, email, name, phone, role string
	var active bool
	if err := pool.QueryRow(ctx, `SELECT id::text, student_id, email, first_name, phone, role::text, active FROM users WHERE id = $1::uuid`, existingID).Scan(&id, &student, &email, &name, &phone, &role, &active); err != nil || id != existingID || student != "6720000021" || email != "6720000021@STUDENT.CHULA.AC.TH" || name != "Existing" || phone != "123" || role != user.RoleAdmin || active {
		t.Fatalf("existing row changed incorrectly: %s %s %s %s %s %s %v %v", id, student, email, name, phone, role, active, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, student_id, email, role) VALUES (gen_random_uuid(), '6750000021', 'other21@student.chula.ac.th', 'USER_A')`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SeedUsers(ctx, []string{"6760000021", "6750000021"}, user.RoleOS, domain); !errors.Is(err, auth.ErrIdentityConflict) {
		t.Fatalf("mismatched email accepted: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE student_id = '6760000021'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial batch committed: %d %v", count, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, email, role) VALUES (gen_random_uuid(), '6770000021@student.chula.ac.th', 'USER_A')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, student_id, role) VALUES (gen_random_uuid(), '6770000021', 'USER_A')`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.SeedUsers(ctx, []string{"6770000021"}, user.RoleAdmin, domain); !errors.Is(err, auth.ErrIdentityConflict) {
		t.Fatalf("split identity accepted: %v", err)
	}
}

func TestConcurrentFirstSignIn(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	repo := NewUsers(pool)
	start := make(chan struct{})
	results := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Go(func() {
			<-start
			_, err := repo.ResolveGoogleUser(ctx, "6500000021@student.chula.ac.th", "6500000021", "First", "Last")
			results <- err
		})
	}
	close(start)
	group.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("concurrent sign-in: %v", err)
		}
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("user count: %d %v", count, err)
	}
}

func TestInitialMigrationDown(t *testing.T) {
	pool := testPoolAtVersion(t, 1)
	if err := applyMigration(t, pool, "00001_init_core_schema.sql", "Down"); err != nil {
		t.Fatalf("migration down: %v", err)
	}
}
