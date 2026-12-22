package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var ErrEmailTaken = errors.New("email already registered")

func (r *repository) CreateUser(ctx context.Context, u User) error {
	if u.Role == "" {
		u.Role = RoleUser
	}
	_, err := r.conn.ExecContext(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, u.ID, strings.ToLower(u.Email), u.PasswordHash, u.DisplayName, u.Role, timestamp(u.CreatedAt))
	return err
}

// RegisterUser назначает роль и проверяет email в одном атомарном INSERT.
func (r *repository) RegisterUser(ctx context.Context, u User) (User, error) {
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
	err := r.conn.QueryRowContext(ctx, `INSERT INTO users (id,email,password_hash,display_name,created_at,role)
		SELECT ?, ?, ?, ?, ?, CASE WHEN EXISTS (SELECT 1 FROM users) THEN 'user' ELSE 'admin' END
		WHERE NOT EXISTS (SELECT 1 FROM users WHERE email = ? COLLATE NOCASE)
		ON CONFLICT(email) DO NOTHING RETURNING role`,
		u.ID, u.Email, u.PasswordHash, u.DisplayName, timestamp(u.CreatedAt), u.Email).Scan(&u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrEmailTaken
	}
	u.PasswordHash = ""
	return u, err
}

func scanUser(row *sql.Row) (User, error) {
	var u User
	var created string
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.DisplayName, &u.Role, &created)
	if err != nil {
		return User{}, err
	}
	u.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return u, err
}

const selectUser = "SELECT id, email, password_hash, display_name, role, created_at FROM users"

func (r *repository) GetUser(ctx context.Context, id string) (User, error) {
	return scanUser(r.conn.QueryRowContext(ctx, selectUser+" WHERE id=?", id))
}

func (r *repository) GetUserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(r.conn.QueryRowContext(ctx, selectUser+" WHERE email=? COLLATE NOCASE", strings.ToLower(email)))
}

func (r *repository) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := r.conn.QueryContext(ctx, "SELECT id,email,display_name,role,created_at FROM users ORDER BY created_at,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []User{}
	for rows.Next() {
		var u User
		var created string
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &created); err != nil {
			return nil, err
		}
		u.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}
