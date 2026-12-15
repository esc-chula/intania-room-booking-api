package postgres

import (
	"context"
	"errors"
	"strings"

	"github.com/MadManJJ/room-reservation-api/internal/core/domain/auth"
	"github.com/MadManJJ/room-reservation-api/internal/core/domain/user"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Users struct{ pool *pgxpool.Pool }

var (
	_ auth.UserRepository      = (*Users)(nil)
	_ auth.BootstrapRepository = (*Users)(nil)
)

func NewUsers(pool *pgxpool.Pool) *Users { return &Users{pool: pool} }

const userColumns = `id::text, COALESCE(first_name, ''), COALESCE(last_name, ''), COALESCE(email, ''), COALESCE(student_id, ''), role::text, COALESCE(active, false)`

func scanUser(row pgx.Row) (user.User, error) {
	var u user.User
	err := row.Scan(&u.ID, &u.FirstName, &u.LastName, &u.Email, &u.StudentID, &u.Role, &u.Active)
	return u, err
}

func (r *Users) ResolveGoogleUser(ctx context.Context, email, studentID, firstName, lastName string) (user.User, error) {
	for attempt := 0; attempt < 3; attempt++ {
		u, err := r.resolveGoogleUser(ctx, email, studentID, firstName, lastName)
		if !uniqueViolation(err) {
			return u, err
		}
	}
	return user.User{}, auth.ErrIdentityConflict
}

func (r *Users) resolveGoogleUser(ctx context.Context, email, studentID, firstName, lastName string) (user.User, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return user.User{}, err
	}
	defer tx.Rollback(ctx)
	byEmail, emailErr := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE lower(btrim(email)) = $1`, email))
	if emailErr != nil && !errors.Is(emailErr, pgx.ErrNoRows) {
		return user.User{}, emailErr
	}
	if emailErr == nil && studentID != "" && byEmail.StudentID != "" && byEmail.StudentID != studentID {
		return user.User{}, auth.ErrIdentityConflict
	}
	var byStudent user.User
	studentErr := pgx.ErrNoRows
	if studentID != "" {
		byStudent, studentErr = scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE student_id = $1 FOR UPDATE`, studentID))
		if studentErr != nil && !errors.Is(studentErr, pgx.ErrNoRows) {
			return user.User{}, studentErr
		}
	}
	if emailErr == nil && studentErr == nil && byEmail.ID != byStudent.ID {
		return user.User{}, auth.ErrIdentityConflict
	}
	if studentErr == nil && byStudent.Email != "" && !strings.EqualFold(byStudent.Email, email) {
		return user.User{}, auth.ErrIdentityConflict
	}
	var u user.User
	switch {
	case emailErr == nil:
		u = byEmail
		if studentErr == nil {
			u = byStudent
		}
	case studentErr == nil:
		u = byStudent
	case studentID != "":
		u, err = scanUser(tx.QueryRow(ctx, `INSERT INTO users
			(id, student_id, first_name, last_name, email, role, active, created_at, updated_at)
			VALUES (gen_random_uuid(), $1, $2, $3, $4, 'USER_A', true, CURRENT_TIMESTAMP AT TIME ZONE 'UTC', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
			RETURNING `+userColumns, studentID, nullable(firstName), nullable(lastName), email))
	default:
		u, err = scanUser(tx.QueryRow(ctx, `INSERT INTO users
			(id, first_name, last_name, email, role, active, created_at, updated_at)
			VALUES (gen_random_uuid(), $1, $2, $3, 'USER_A', true, CURRENT_TIMESTAMP AT TIME ZONE 'UTC', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
			RETURNING `+userColumns, nullable(firstName), nullable(lastName), email))
	}
	privileged := byStudent.Role == user.RoleOS || byStudent.Role == user.RoleAdmin
	missingName := byStudent.FirstName == "" && firstName != "" || byStudent.LastName == "" && lastName != ""
	if studentErr == nil && (byStudent.Email == "" || privileged && missingName) {
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE users SET
			first_name = COALESCE(NULLIF(first_name, ''), NULLIF($2, ''), first_name),
			last_name = COALESCE(NULLIF(last_name, ''), NULLIF($3, ''), last_name),
			email = COALESCE(NULLIF(email, ''), $4),
			updated_at = CURRENT_TIMESTAMP AT TIME ZONE 'UTC'
			WHERE id = $1::uuid RETURNING `+userColumns, byStudent.ID, firstName, lastName, email))
	}
	if err != nil {
		return user.User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return user.User{}, err
	}
	return u, nil
}

func (r *Users) FindUserByID(ctx context.Context, id string) (user.User, error) {
	u, err := scanUser(r.pool.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return user.User{}, auth.ErrNotFound
	}
	return u, err
}

func (r *Users) SeedUsers(ctx context.Context, ids []string, role, domain string) (int, error) {
	if role != user.RoleAdmin && role != user.RoleOS {
		return 0, auth.ErrInvalidInput
	}
	if len(ids) == 0 {
		return 0, nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		changed, err := r.seedUsers(ctx, ids, role, domain)
		if !uniqueViolation(err) {
			return changed, err
		}
	}
	return 0, auth.ErrIdentityConflict
}

func (r *Users) seedUsers(ctx context.Context, ids []string, role, domain string) (int, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	changed := 0
	for _, id := range ids {
		email := id + "@" + domain
		byEmail, emailErr := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE lower(btrim(email)) = $1 FOR UPDATE`, email))
		if emailErr != nil && !errors.Is(emailErr, pgx.ErrNoRows) {
			return 0, emailErr
		}
		byStudent, studentErr := scanUser(tx.QueryRow(ctx, `SELECT `+userColumns+` FROM users WHERE student_id = $1 FOR UPDATE`, id))
		if studentErr != nil && !errors.Is(studentErr, pgx.ErrNoRows) {
			return 0, studentErr
		}
		if emailErr == nil && byEmail.StudentID != "" && byEmail.StudentID != id ||
			studentErr == nil && byStudent.Email != "" && !strings.EqualFold(strings.TrimSpace(byStudent.Email), email) ||
			emailErr == nil && studentErr == nil && byEmail.ID != byStudent.ID {
			return 0, auth.ErrIdentityConflict
		}
		if emailErr != nil && studentErr != nil {
			_, err = tx.Exec(ctx, `INSERT INTO users (id, student_id, email, role, active, created_at, updated_at)
				VALUES (gen_random_uuid(), $1, $2, $3::user_role, true, CURRENT_TIMESTAMP AT TIME ZONE 'UTC', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')`, id, email, role)
			if err != nil {
				return 0, err
			}
			changed++
			continue
		}
		u := byEmail
		if studentErr == nil {
			u = byStudent
		}
		nextRole := role
		if u.Role == user.RoleAdmin && role == user.RoleOS {
			nextRole = user.RoleAdmin
		}
		if u.Role == nextRole && u.StudentID != "" && u.Email != "" {
			continue
		}
		_, err = tx.Exec(ctx, `UPDATE users SET student_id = COALESCE(NULLIF(student_id, ''), $2),
			email = COALESCE(NULLIF(email, ''), $3), role = $4::user_role,
			updated_at = CURRENT_TIMESTAMP AT TIME ZONE 'UTC' WHERE id = $1::uuid`, u.ID, id, email, nextRole)
		if err != nil {
			return 0, err
		}
		changed++
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return changed, nil
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
