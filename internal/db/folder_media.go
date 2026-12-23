package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

type Author struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type FolderMedia struct {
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
	rows, err := r.conn.QueryContext(ctx, `SELECT m.id,m.media_type,m.original_name,m.size_bytes,m.created_at,
		m.owner_id,u.display_name,m.visibility,
		(SELECT json_group_array(user_id) FROM media_permissions WHERE media_id=m.id)
		FROM media_items m JOIN users u ON u.id=m.owner_id
		WHERE m.folder_id=? AND m.deleted_at IS NULL
		ORDER BY m.created_at DESC,m.id`, folderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []FolderMedia{}
	for len(files) < limit && rows.Next() {
		var file FolderMedia
		var created string
		var ids []byte
		var item MediaItem
		if err := rows.Scan(&file.ID, &file.Type, &file.Name, &file.Size, &created, &file.Author.ID, &file.Author.DisplayName, &item.Visibility, &ids); err != nil {
			return nil, err
		}
		item.OwnerID = file.Author.ID
		if err := json.Unmarshal(ids, &item.AllowedUserIDs); err != nil {
			return nil, err
		}
		if !item.AllowsViewer(actor, &f) {
			continue
		}
		if offset > 0 {
			offset--
			continue
		}
		file.Created, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}
