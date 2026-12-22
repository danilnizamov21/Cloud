package db

import (
	"context"
	"database/sql"
	"time"
)

const DefaultDevUserID = "u-1"

func SeedDevUsers(ctx context.Context, conn *sql.DB) error {
	_, err := conn.ExecContext(ctx, `INSERT INTO users (id, email, password_hash, display_name, role, created_at)
		VALUES (?, 'u-1@example.test', '!', 'Dev 1', 'admin', ?2),
		       ('u-2', 'u-2@example.test', '!', 'Dev 2', 'user', ?2),
		       ('u-3', 'u-3@example.test', '!', 'Dev 3', 'user', ?2)
		ON CONFLICT(id) DO UPDATE SET role=excluded.role
		WHERE users.email=excluded.email AND users.password_hash='!'`, DefaultDevUserID, timestamp(time.Now()))
	return err
}

// InitDevAdminPassword разрешает только первичную установку пароля seed-профиля.
func InitDevAdminPassword(ctx context.Context, conn *sql.DB, hash string) error {
	_, err := conn.ExecContext(ctx, `UPDATE users SET password_hash=?
		WHERE id=? AND email='u-1@example.test' AND role='admin' AND password_hash='!'`, hash, DefaultDevUserID)
	return err
}
