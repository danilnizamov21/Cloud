package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// TrashFile сохраняет исходную метку удаления для повторной проверки под блокировкой.
type TrashFile struct {
	ID, OwnerID, StorageKey, DeletedAt string
	ThumbKey, FolderID                 *string
}

func ListTrashFiles(ctx context.Context, conn *sql.DB) ([]TrashFile, error) {
	rows, err := conn.QueryContext(ctx, `SELECT id, owner_id, storage_key, thumb_key, folder_id, deleted_at
		FROM media_items WHERE deleted_at IS NOT NULL ORDER BY deleted_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var files []TrashFile
	for rows.Next() {
		var f TrashFile
		if err := rows.Scan(&f.ID, &f.OwnerID, &f.StorageKey, &f.ThumbKey, &f.FolderID, &f.DeletedAt); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

// Сравниваем моменты времени с точностью до наносекунд, включая RFC3339 без дробной части.
func expired(value string, cutoff time.Time) (bool, error) {
	deleted, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return false, fmt.Errorf("invalid deleted_at: %w", err)
	}
	return !deleted.After(cutoff), nil
}

// PurgeTrashFile возвращает false, если срок не истёк или запись уже изменилась.
// db.Open использует BEGIN IMMEDIATE: восстановление и второй worker ждут конца операции.
func PurgeTrashFile(ctx context.Context, conn *sql.DB, f TrashFile, cutoff time.Time, dryRun bool, remove func() error) (bool, error) {
	due, err := expired(f.DeletedAt, cutoff)
	if err != nil || !due {
		return false, err
	}
	// После начала удаления бинарника завершаем транзакцию даже при SIGTERM.
	txCtx := context.WithoutCancel(ctx)
	var matched bool
	err = withTx(txCtx, conn, func(tx *sql.Tx) error {
		const match = `id=? AND owner_id=? AND storage_key=? AND thumb_key IS ? AND deleted_at=?`
		args := []any{f.ID, f.OwnerID, f.StorageKey, f.ThumbKey, f.DeletedAt}
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM media_items WHERE "+match+")", args...).Scan(&matched); err != nil || !matched {
			return err
		}
		// thumb_key не имеет ограничения UNIQUE. Не удаляем объект другой записи.
		var shared bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM media_items WHERE id<>?1 AND
			(storage_key IN (?2,?3) OR thumb_key IN (?2,?3)))`, f.ID, f.StorageKey, f.ThumbKey).Scan(&shared); err != nil {
			return err
		}
		if shared {
			return errors.New("storage key referenced by another media item")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if dryRun {
			return nil
		}
		if err := remove(); err != nil {
			return err
		}
		result, err := tx.ExecContext(txCtx, "DELETE FROM media_items WHERE "+match, args...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("media row was not deleted")
		}
		return nil
	})
	return matched && err == nil, err
}

// PruneTrashFolders удаляет только просроченные пустые папки, начиная с листьев.
// В режиме проверки projected содержит число файлов, которые исчезли бы из каждой папки.
func PruneTrashFolders(ctx context.Context, conn *sql.DB, cutoff time.Time, dryRun bool, projected map[string]int) (int, int, error) {
	var total, removed int
	err := withTx(ctx, conn, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT f.id, f.parent_id, f.deleted_at,
			(SELECT count(*) FROM folders WHERE parent_id=f.id) +
			(SELECT count(*) FROM media_items WHERE folder_id=f.id)
			FROM folders f WHERE f.deleted_at IS NOT NULL`)
		if err != nil {
			return err
		}
		defer rows.Close()
		type folder struct {
			id       string
			parent   *string
			contents int
		}
		pending := make(map[string]*folder)
		var empty []*folder
		for rows.Next() {
			var f folder
			var deleted string
			if err := rows.Scan(&f.id, &f.parent, &deleted, &f.contents); err != nil {
				return err
			}
			total++
			due, err := expired(deleted, cutoff)
			if err != nil {
				return fmt.Errorf("folder %s: %w", f.id, err)
			}
			if !due {
				continue
			}
			if dryRun {
				f.contents -= projected[f.id]
			}
			pending[f.id] = &f
			if f.contents == 0 {
				empty = append(empty, &f)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for len(empty) > 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			f := empty[0]
			empty = empty[1:]
			if !dryRun {
				// Даже при расхождении счётчиков не допускаем каскадного
				// удаления дочерних папок или сброса folder_id у медиа.
				var id string
				if err := tx.QueryRowContext(ctx, `DELETE FROM folders WHERE id=?1 AND deleted_at IS NOT NULL
					AND NOT EXISTS(SELECT 1 FROM folders WHERE parent_id=?1)
					AND NOT EXISTS(SELECT 1 FROM media_items WHERE folder_id=?1)
					RETURNING id`, f.id).Scan(&id); err != nil {
					return err
				}
			}
			removed++
			if f.parent != nil {
				if parent := pending[*f.parent]; parent != nil {
					parent.contents--
					if parent.contents == 0 {
						empty = append(empty, parent)
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return removed, total - removed, nil
}
