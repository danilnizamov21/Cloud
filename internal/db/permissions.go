package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrNotOwner = errors.New("owner required")

type permissions struct {
	owner  string
	clear  string
	insert string
	trash  string
}

var folderPermissions = permissions{
	owner:  "SELECT owner_id FROM folders WHERE id=? AND deleted_at IS NULL",
	clear:  "DELETE FROM folder_permissions WHERE folder_id=?",
	insert: "INSERT INTO folder_permissions (folder_id,user_id,created_at) VALUES (?,?,?) ON CONFLICT DO NOTHING",
	trash:  "UPDATE folders SET deleted_at=? WHERE id=? AND owner_id=?",
}

var mediaPermissions = permissions{
	owner:  "SELECT owner_id FROM media_items WHERE id=? AND deleted_at IS NULL",
	clear:  "DELETE FROM media_permissions WHERE media_id=?",
	insert: "INSERT INTO media_permissions (media_id,user_id,created_at) VALUES (?,?,?) ON CONFLICT DO NOTHING",
	trash:  "UPDATE media_items SET deleted_at=? WHERE id=? AND owner_id=?",
}

func (p permissions) add(ctx context.Context, tx *sql.Tx, id string, userIDs []string) error {
	now := timestamp(time.Now())
	for _, userID := range userIDs {
		if _, err := tx.ExecContext(ctx, p.insert, id, userID, now); err != nil {
			return err
		}
	}
	return nil
}

// Проверка владельца и изменение выполняются в одной транзакции. Роль не даёт исключений.
func (p permissions) asOwner(ctx context.Context, conn *sql.DB, id, actor string, change func(*sql.Tx) error) error {
	return withTx(ctx, conn, func(tx *sql.Tx) error {
		var owner string
		if err := tx.QueryRowContext(ctx, p.owner, id).Scan(&owner); err != nil {
			return err
		}
		if actor == "" || actor != owner {
			return ErrNotOwner
		}
		return change(tx)
	})
}

func (p permissions) replace(ctx context.Context, conn *sql.DB, id, actor string, userIDs []string) error {
	return p.asOwner(ctx, conn, id, actor, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, p.clear, id); err != nil {
			return err
		}
		return p.add(ctx, tx, id, userIDs)
	})
}

func (p permissions) moveToTrash(ctx context.Context, conn *sql.DB, id, actor string) error {
	return p.asOwner(ctx, conn, id, actor, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, p.trash, timestamp(time.Now()), id, actor)
		return err
	})
}

func (r *repository) SetFolderPermissions(ctx context.Context, folderID, actor string, userIDs []string) error {
	return folderPermissions.replace(ctx, r.conn, folderID, actor, userIDs)
}

func (r *repository) SetMediaPermissions(ctx context.Context, mediaID, actor string, userIDs []string) error {
	return mediaPermissions.replace(ctx, r.conn, mediaID, actor, userIDs)
}

func (r *repository) TrashFolder(ctx context.Context, id, actor string) error {
	return folderPermissions.moveToTrash(ctx, r.conn, id, actor)
}

func (r *repository) TrashMedia(ctx context.Context, id, actor string) error {
	return mediaPermissions.moveToTrash(ctx, r.conn, id, actor)
}
