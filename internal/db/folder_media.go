package db

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Author struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type FolderMedia struct {
	MediaMetadata
	Type    string    `json:"type"`
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	Author  Author    `json:"author"`
}

// ListFolderMedia считает offset и limit только среди доступных файлов.
// Читаем строки по порядку индекса, останавливаясь после заполнения страницы.
func (r *repository) ListFolderMedia(ctx context.Context, folderID, actor string, limit, offset int) ([]FolderMedia, error) {
	f, err := visibleFolder(ctx, r.conn, folderID, actor)
	if errors.Is(err, ErrTrashState) {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, err
	}
	rows, err := r.conn.QueryContext(ctx, selectMedia+`
		WHERE m.folder_id=? AND m.deleted_at IS NULL
		ORDER BY m.created_at DESC,m.id`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []FolderMedia{}
	for len(files) < limit && rows.Next() {
		item, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		if !item.AllowsViewer(actor, &f) {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		files = append(files, FolderMedia{
			MediaMetadata: item.Metadata(actor), ID: item.ID, Name: item.OriginalName, Type: item.MediaType,
			Size: item.SizeBytes, Created: item.CreatedAt, Author: Author{ID: item.OwnerID, DisplayName: item.OwnerDisplayName},
		})
	}
	return files, rows.Err()
}
