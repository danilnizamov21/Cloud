package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

var (
	ErrNotOwner      = errors.New("owner required")
	ErrInvalidAccess = errors.New("invalid visibility or user id")
	ErrTrashState    = errors.New("invalid trash state")
)

type permissions struct {
	owner, clear, insert, visibility string
}

var folderPermissions = permissions{
	owner:      "SELECT owner_id,deleted_at,parent_id FROM folders WHERE id=?",
	clear:      "DELETE FROM folder_permissions WHERE folder_id=?",
	insert:     "INSERT INTO folder_permissions (folder_id,user_id,created_at) VALUES (?,?,?)",
	visibility: "UPDATE folders SET visibility=? WHERE id=?",
}

var mediaPermissions = permissions{
	owner:      "SELECT owner_id,deleted_at,folder_id FROM media_items WHERE id=?",
	clear:      "DELETE FROM media_permissions WHERE media_id=?",
	insert:     "INSERT INTO media_permissions (media_id,user_id,created_at) VALUES (?,?,?)",
	visibility: "UPDATE media_items SET visibility=? WHERE id=?",
}

func NormalizeAccess(visibility string, ids []string) ([]string, error) {
	if visibility == VisibilityAll {
		return []string{}, nil
	}
	if visibility != VisibilityRestricted {
		return nil, ErrInvalidAccess
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

func (p permissions) add(ctx context.Context, tx *sql.Tx, id string, userIDs []string) error {
	now := timestamp(time.Now())
	for _, uid := range userIDs {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", uid).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrInvalidAccess
		}
		if _, err := tx.ExecContext(ctx, p.insert, id, uid, now); err != nil {
			return err
		}
	}
	return nil
}

type state struct {
	deleted, parent *string
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (p permissions) checkOwner(ctx context.Context, tx rowQuerier, id, actor string) (state, error) {
	var owner string
	var s state
	if err := tx.QueryRowContext(ctx, p.owner, id).Scan(&owner, &s.deleted, &s.parent); err != nil {
		return state{}, err
	}
	if actor == "" || owner != actor {
		return state{}, ErrNotOwner
	}
	return s, nil
}

// Список разрешений даёт только чтение. Проверяем до записи файла и повторно
// в транзакции вставки на случай удаления папки во время загрузки.
func (r *repository) CheckDestination(ctx context.Context, folderID, actor string) error {
	return checkDestination(ctx, r.conn, &folderID, actor)
}

func checkDestination(ctx context.Context, tx rowQuerier, parent *string, actor string) error {
	if parent == nil {
		return nil
	}
	s, err := folderPermissions.checkOwner(ctx, tx, *parent, actor)
	if err != nil {
		return err
	}
	if s.deleted != nil {
		return ErrTrashState
	}
	return nil
}

func (p permissions) replace(ctx context.Context, conn *sql.DB, id, actor, visibility string, ids []string) error {
	return withTx(ctx, conn, func(tx *sql.Tx) error {
		s, err := p.checkOwner(ctx, tx, id, actor)
		if err != nil {
			return err
		}
		if s.deleted != nil {
			return ErrTrashState
		}
		users, err := NormalizeAccess(visibility, ids)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, p.visibility, visibility, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, p.clear, id); err != nil {
			return err
		}
		return p.add(ctx, tx, id, users)
	})
}

func (r *repository) SetFolderVisibility(ctx context.Context, id, actor, visibility string, ids []string) error {
	return folderPermissions.replace(ctx, r.conn, id, actor, visibility, ids)
}

func (r *repository) SetMediaVisibility(ctx context.Context, id, actor, visibility string, ids []string) error {
	return mediaPermissions.replace(ctx, r.conn, id, actor, visibility, ids)
}

func (r *repository) SetFolderPermissions(ctx context.Context, id, actor string, ids []string) error {
	return r.SetFolderVisibility(ctx, id, actor, VisibilityRestricted, ids)
}

func (r *repository) SetMediaPermissions(ctx context.Context, id, actor string, ids []string) error {
	return r.SetMediaVisibility(ctx, id, actor, VisibilityRestricted, ids)
}

func (r *repository) RenameFolder(ctx context.Context, id, actor, name string) error {
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		s, err := folderPermissions.checkOwner(ctx, tx, id, actor)
		if err != nil {
			return err
		}
		if s.deleted != nil {
			return ErrTrashState
		}
		_, err = tx.ExecContext(ctx, "UPDATE folders SET name=? WHERE id=?", name, id)
		return err
	})
}
