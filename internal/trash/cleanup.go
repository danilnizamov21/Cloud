package trash

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"time"
	"uuid"

	"cloud/internal/db"
	"cloud/internal/storage"
)

const DefaultRetentionDays = 30

type Cleaner struct {
	DB        *sql.DB
	Store     storage.Store
	Retention time.Duration
	DryRun    bool
	Log       *slog.Logger
}

type Stats struct {
	Deleted, FoldersDeleted         int
	WouldDelete, WouldDeleteFolders int
	Skipped, FoldersSkipped, Errors int
}

// Run фиксирует порог один раз на весь проход. Ошибка отдельного файла не мешает
// обработке остальных. Запись с ошибкой остаётся для следующего запуска.
func (c Cleaner) Run(ctx context.Context, now time.Time) (stats Stats, err error) {
	if c.Retention <= 0 {
		return stats, errors.New("retention must be positive")
	}
	cutoff := now.UTC().Add(-c.Retention)
	log := c.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("cutoff", cutoff, "dry_run", c.DryRun)
	defer func() {
		if err != nil && !errors.Is(err, context.Canceled) {
			stats.Errors++
			log.Error("trash cleanup failed", "error", err)
		}
		log.Info("trash cleanup finished", "deleted", stats.Deleted, "skipped", stats.Skipped,
			"folders_deleted", stats.FoldersDeleted, "folders_skipped", stats.FoldersSkipped,
			"would_delete", stats.WouldDelete, "folders_would_delete", stats.WouldDeleteFolders,
			"errors", stats.Errors, "canceled", ctx.Err() != nil)
	}()

	files, err := db.ListTrashFiles(ctx, c.DB)
	if err != nil {
		return stats, err
	}
	projected := make(map[string]int)
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return stats, err
		}
		matched, fileErr := db.PurgeTrashFile(ctx, c.DB, f, cutoff, c.DryRun, func() error {
			return c.removeObjects(f)
		})
		if matched && c.DryRun {
			_, fileErr = objectKeys(f)
		}
		switch {
		case errors.Is(fileErr, context.Canceled):
			return stats, fileErr
		case fileErr != nil:
			stats.Errors++
			log.Error("trash file cleanup failed", "media_id", f.ID, "owner_id", f.OwnerID, "error", fileErr)
		case !matched:
			stats.Skipped++
		case c.DryRun:
			stats.WouldDelete++
			if f.FolderID != nil {
				projected[*f.FolderID]++
			}
		default:
			stats.Deleted++
		}
	}
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	folders, skipped, err := db.PruneTrashFolders(ctx, c.DB, cutoff, c.DryRun, projected)
	if err != nil {
		return stats, err
	}
	stats.FoldersSkipped = skipped
	if c.DryRun {
		stats.WouldDeleteFolders = folders
	} else {
		stats.FoldersDeleted = folders
	}
	return stats, nil
}

// Не допускаем альтернативное написание UUID: SQL проверяет ссылки на ключ
// как на строку, а хранилище строит путь из канонического UUID.
func parseKey(key string) (uuid.UUID, error) {
	id, err := uuid.Parse(key)
	if err != nil {
		return uuid.Nil(), err
	}
	if id.String() != key {
		return uuid.Nil(), errors.New("non-canonical storage UUID")
	}
	return id, nil
}

// Проверяем оба ключа до первого удаления. Оригинал удаляется последним.
func objectKeys(f db.TrashFile) ([]uuid.UUID, error) {
	main, err := parseKey(f.StorageKey)
	if err != nil {
		return nil, fmt.Errorf("storage_key: %w", err)
	}
	if f.ThumbKey == nil {
		return []uuid.UUID{main}, nil
	}
	thumb, err := parseKey(*f.ThumbKey)
	if err != nil {
		return nil, fmt.Errorf("thumb_key: %w", err)
	}
	if thumb == main {
		return []uuid.UUID{main}, nil
	}
	return []uuid.UUID{thumb, main}, nil
}

func (c Cleaner) removeObjects(f db.TrashFile) error {
	keys, err := objectKeys(f)
	if err != nil {
		return err
	}
	for _, key := range keys {
		if err := c.Store.Remove(key); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", key, err)
		}
	}
	return nil
}
