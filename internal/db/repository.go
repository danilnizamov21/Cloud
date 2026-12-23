package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

type Repository interface {
	CreateUser(context.Context, User) error
	RegisterUser(context.Context, User) (User, error)
	GetUserByEmail(context.Context, string) (User, error)
	ListUsers(context.Context) ([]User, error)
	TrashMedia(ctx context.Context, id, actor string) error
	TrashFolder(ctx context.Context, id, actor string) error
	GetUser(context.Context, string) (User, error)
	CheckUpload(ctx context.Context, folderID, actor, detectedType string) error
	SetUploadPolicy(ctx context.Context, folderID, actor, policy string, userIDs []string) error
	ListFolderMedia(ctx context.Context, folderID, actor string, limit, offset int) ([]FolderMedia, error)
	CreateUpload(ctx context.Context, item MediaItem, detectedType string) error
	CreateFolder(context.Context, Folder) error
	GetFolder(context.Context, string) (Folder, error)
	SetFolderPermissions(ctx context.Context, folderID, actor string, userIDs []string) error
	CreateMediaItem(context.Context, MediaItem) error
	GetMediaItem(context.Context, string) (MediaItem, error)
	ListMedia(ctx context.Context, trash bool) ([]MediaItem, error)
	ListFolders(ctx context.Context, trash bool) ([]Folder, error)
	RestoreFolder(ctx context.Context, id, actor string) error
	RestoreMedia(ctx context.Context, id, actor string) error
	RenameFolder(ctx context.Context, id, actor, name string) error
	SetMediaVisibility(ctx context.Context, id, actor, visibility string, ids []string) error
	SetFolderVisibility(ctx context.Context, id, actor, visibility string, ids []string) error
	SetMediaPermissions(ctx context.Context, mediaID, actor string, userIDs []string) error
}

type repository struct{ conn *sql.DB }

func NewRepository(conn *sql.DB) Repository {
	return &repository{conn: conn}
}

// Фиксированная точность и UTC сохраняют порядок дат при сравнении TEXT.
func timestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}

func optionalTimestamp(t *time.Time) any {
	if t == nil {
		return nil
	}
	return timestamp(*t)
}

func parseOptionalTime(s *string) (*time.Time, error) {
	if s == nil {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	return &t, err
}

func (r *repository) CreateFolder(ctx context.Context, f Folder) error {
	if f.UploadPolicy == "" {
		f.UploadPolicy = UploadOwner
	}
	if !ValidUploadPolicy(f.UploadPolicy) {
		return ErrInvalidUploadPolicy
	}
	if f.Visibility == "" {
		f.Visibility = VisibilityAll
	}
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		if err := checkParent(ctx, tx, f.ParentID, f.OwnerID); err != nil {
			return err
		}
		ids, err := NormalizeAccess(f.Visibility, f.AllowedUserIDs)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO folders (id, owner_id, parent_id, name, visibility, upload_policy, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`, f.ID, f.OwnerID, f.ParentID, f.Name, f.Visibility, f.UploadPolicy, timestamp(f.CreatedAt))
		if err != nil {
			return err
		}
		if err := folderPermissions.add(ctx, tx, f.ID, ids); err != nil {
			return err
		}
		return replaceUploaders(ctx, tx, f, f.UploadUserIDs)
	})
}

const selectFolder = `SELECT id, owner_id, parent_id, name, visibility, upload_policy, created_at, deleted_at,
		(SELECT json_group_array(user_id ORDER BY user_id) FROM folder_permissions WHERE folder_id=folders.id),
		(SELECT json_group_array(user_id ORDER BY user_id) FROM folder_uploaders WHERE folder_id=folders.id)
		FROM folders`

func (r *repository) GetFolder(ctx context.Context, id string) (Folder, error) {
	return getFolder(ctx, r.conn, id)
}

func getFolder(ctx context.Context, q rowQuerier, id string) (Folder, error) {
	return scanFolder(q.QueryRowContext(ctx, selectFolder+" WHERE id=?", id))
}

func (r *repository) ListFolders(ctx context.Context, trash bool) ([]Folder, error) {
	rows, err := r.conn.QueryContext(ctx, selectFolder+" WHERE (deleted_at IS NOT NULL)=? ORDER BY name,id", trash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var folders []Folder
	for rows.Next() {
		f, err := scanFolder(rows)
		if err != nil {
			return nil, err
		}
		folders = append(folders, f)
	}
	return folders, rows.Err()
}

func scanFolder(row interface{ Scan(...any) error }) (Folder, error) {
	var f Folder
	var deleted *string
	var created string
	var ids, uploaders []byte
	err := row.Scan(&f.ID, &f.OwnerID, &f.ParentID, &f.Name, &f.Visibility, &f.UploadPolicy, &created, &deleted, &ids, &uploaders)
	if err != nil {
		return Folder{}, err
	}
	if f.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return Folder{}, err
	}
	if f.DeletedAt, err = parseOptionalTime(deleted); err != nil {
		return Folder{}, err
	}
	if err := json.Unmarshal(uploaders, &f.UploadUserIDs); err != nil {
		return Folder{}, err
	}
	err = json.Unmarshal(ids, &f.AllowedUserIDs)
	return f, err
}

func (r *repository) CreateMediaItem(ctx context.Context, m MediaItem) error {
	return r.CreateUpload(ctx, m, m.MimeType)
}

func (r *repository) CreateUpload(ctx context.Context, m MediaItem, detectedType string) error {
	if m.Visibility == "" {
		m.Visibility = VisibilityAll
	}
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		if m.FolderID != nil {
			if err := checkUpload(ctx, tx, *m.FolderID, m.OwnerID, detectedType); err != nil {
				return err
			}
		}
		ids, err := NormalizeAccess(m.Visibility, m.AllowedUserIDs)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO media_items
			(id, owner_id, folder_id, storage_key, thumb_key, original_name, mime_type,
			 media_type, size_bytes, taken_at, year_group, visibility, deleted_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.ID, m.OwnerID, m.FolderID, m.StorageKey, m.ThumbKey, m.OriginalName, m.MimeType,
			m.MediaType, m.SizeBytes, optionalTimestamp(m.TakenAt), m.YearGroup, m.Visibility,
			optionalTimestamp(m.DeletedAt), timestamp(m.CreatedAt))
		if err != nil {
			return err
		}
		return mediaPermissions.add(ctx, tx, m.ID, ids)
	})
}

const selectMedia = `SELECT m.id, m.owner_id, m.folder_id, m.storage_key, m.thumb_key,
		m.original_name, m.mime_type, m.media_type, m.size_bytes, m.taken_at, m.year_group,
		m.visibility, m.deleted_at, m.created_at, u.display_name,
		(SELECT json_group_array(user_id ORDER BY user_id) FROM media_permissions WHERE media_id=m.id)
		FROM media_items m JOIN users u ON u.id=m.owner_id`

func (r *repository) GetMediaItem(ctx context.Context, id string) (MediaItem, error) {
	return scanMedia(r.conn.QueryRowContext(ctx, selectMedia+" WHERE m.id=?", id))
}

func (r *repository) ListMedia(ctx context.Context, trash bool) ([]MediaItem, error) {
	rows, err := r.conn.QueryContext(ctx, selectMedia+" WHERE (m.deleted_at IS NOT NULL)=? ORDER BY m.created_at DESC, m.id", trash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []MediaItem
	for rows.Next() {
		m, err := scanMedia(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

func scanMedia(row interface{ Scan(...any) error }) (MediaItem, error) {
	var m MediaItem
	var taken, deleted *string
	var created string
	var ids []byte
	err := row.Scan(
		&m.ID, &m.OwnerID, &m.FolderID, &m.StorageKey, &m.ThumbKey, &m.OriginalName, &m.MimeType,
		&m.MediaType, &m.SizeBytes, &taken, &m.YearGroup, &m.Visibility, &deleted, &created, &m.OwnerDisplayName, &ids)
	if err != nil {
		return MediaItem{}, err
	}
	if m.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return MediaItem{}, err
	}
	if m.TakenAt, err = parseOptionalTime(taken); err != nil {
		return MediaItem{}, err
	}
	if m.DeletedAt, err = parseOptionalTime(deleted); err != nil {
		return MediaItem{}, err
	}
	err = json.Unmarshal(ids, &m.AllowedUserIDs)
	return m, err
}
