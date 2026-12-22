package db

import (
	"context"
	"database/sql"
	"time"
)

func (s state) nextDeletion(ctx context.Context, tx *sql.Tx, actor string, restore bool) (*string, error) {
	if (s.deleted != nil) != restore {
		return nil, ErrTrashState
	}
	if restore {
		return nil, checkDestination(ctx, tx, s.parent, actor)
	}
	now := timestamp(time.Now())
	return &now, nil
}

func (r *repository) TrashMedia(ctx context.Context, id, actor string) error {
	return r.changeMediaTrash(ctx, id, actor, false)
}

func (r *repository) RestoreMedia(ctx context.Context, id, actor string) error {
	return r.changeMediaTrash(ctx, id, actor, true)
}

func (r *repository) changeMediaTrash(ctx context.Context, id, actor string, restore bool) error {
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		s, err := mediaPermissions.checkOwner(ctx, tx, id, actor)
		if err != nil {
			return err
		}
		deleted, err := s.nextDeletion(ctx, tx, actor, restore)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "UPDATE media_items SET deleted_at=? WHERE id=?", deleted, id)
		return err
	})
}

func (r *repository) TrashFolder(ctx context.Context, id, actor string) error {
	return r.changeFolderTrash(ctx, id, actor, false)
}

func (r *repository) RestoreFolder(ctx context.Context, id, actor string) error {
	return r.changeFolderTrash(ctx, id, actor, true)
}

// Вся ветка получает одну метку времени. Восстанавливаем только эту группу,
// не затрагивая файлы и папки, которые уже были в корзине.
const folderTree = `WITH RECURSIVE tree(id) AS (
	SELECT ?1 UNION SELECT f.id FROM folders f JOIN tree t ON f.parent_id=t.id
	WHERE f.deleted_at IS ?2
) `

func (r *repository) changeFolderTrash(ctx context.Context, id, actor string, restore bool) error {
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		s, err := folderPermissions.checkOwner(ctx, tx, id, actor)
		if err != nil {
			return err
		}
		deleted, err := s.nextDeletion(ctx, tx, actor, restore)
		if err != nil {
			return err
		}
		var foreign bool
		err = tx.QueryRowContext(ctx, folderTree+`SELECT EXISTS(
			SELECT 1 FROM folders WHERE id IN tree AND owner_id<>?3
			UNION ALL SELECT 1 FROM media_items WHERE folder_id IN tree AND deleted_at IS ?2 AND owner_id<>?3
		)`, id, s.deleted, actor).Scan(&foreign)
		if err != nil {
			return err
		}
		if foreign {
			return ErrNotOwner
		}
		if _, err := tx.ExecContext(ctx, folderTree+`UPDATE media_items SET deleted_at=?3
			WHERE folder_id IN tree AND deleted_at IS ?2 AND owner_id=?4`, id, s.deleted, deleted, actor); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, folderTree+`UPDATE folders SET deleted_at=?3 WHERE id IN tree AND owner_id=?4`, id, s.deleted, deleted, actor)
		return err
	})
}
