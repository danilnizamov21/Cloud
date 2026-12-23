package db

import (
	"context"
	"database/sql"
	"time"
)

func (s state) nextDeletion(ctx context.Context, tx *sql.Tx, restore bool) (*string, error) {
	if (s.deleted != nil) != restore {
		return nil, ErrTrashState
	}
	if restore {
		// Восстановление своего файла не является новой загрузкой.
		// Вся ветка должна быть активна, даже если доступ к ней уже отозван.
		if s.parent == nil {
			return nil, nil
		}
		f, err := getFolder(ctx, tx, *s.parent)
		if err != nil {
			return nil, err
		}
		return nil, walkFolderPath(ctx, f, folderLoader(tx), func(parent Folder) error {
			if parent.DeletedAt != nil {
				return ErrTrashState
			}
			return nil
		})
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
		deleted, err := s.nextDeletion(ctx, tx, restore)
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
		deleted, err := s.nextDeletion(ctx, tx, restore)
		if err != nil {
			return err
		}
		if !restore {
			var foreignContent bool
			err = tx.QueryRowContext(ctx, `WITH RECURSIVE subtree(id) AS (
				SELECT ?1 UNION SELECT f.id FROM folders f JOIN subtree t ON f.parent_id=t.id
			) SELECT EXISTS(SELECT 1 FROM folders
				WHERE id IN subtree AND deleted_at IS NULL AND owner_id<>?2)
				OR EXISTS(SELECT 1 FROM media_items
				WHERE folder_id IN subtree AND deleted_at IS NULL AND owner_id<>?2)`, id, actor).Scan(&foreignContent)
			if err != nil {
				return err
			}
			if foreignContent {
				return ErrForeignContent
			}
		}
		if _, err := tx.ExecContext(ctx, folderTree+`UPDATE media_items SET deleted_at=?3
			WHERE folder_id IN tree AND deleted_at IS ?2 AND owner_id=?4`, id, s.deleted, deleted, actor); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, folderTree+`UPDATE folders SET deleted_at=?3 WHERE id IN tree AND owner_id=?4`, id, s.deleted, deleted, actor)
		return err
	})
}
