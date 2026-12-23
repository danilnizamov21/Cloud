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
	ErrInvalidUploadPolicy = errors.New("invalid upload_policy")
	ErrForeignContent      = errors.New("folder contains another user's files or folders")
	ErrUnsupportedMedia    = errors.New("unsupported media format")
	ErrParentAccess        = errors.New("uploader cannot view parent folder")
	ErrNotOwner            = errors.New("owner required")
	ErrInvalidAccess       = errors.New("invalid visibility or user id")
	ErrTrashState          = errors.New("invalid trash state")
)

type permissions struct {
	isFolder                         bool
	owner, clear, insert, visibility string
}

var folderPermissions = permissions{
	isFolder:   true,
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
	return normalizeIDs(ids), nil
}

func normalizeIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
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
	if owner != actor && p.isFolder {
		if _, err := visibleFolder(ctx, tx, id, actor); err != nil {
			return state{}, err
		}
	}
	if actor == "" || owner != actor {
		return state{}, ErrNotOwner
	}
	return s, nil
}

// AllowsViewer проверяет разрешения самого файла. Проверка пути к папке
// выполняется отдельно и обязательна для чужих файлов.
func (m MediaItem) AllowsViewer(actor string, parent *Folder) bool {
	if actor == "" {
		return false
	}
	if actor == m.OwnerID {
		return true
	}
	if m.DeletedAt != nil {
		return false
	}
	if m.Visibility == VisibilityAll {
		return true
	}
	if len(m.AllowedUserIDs) > 0 {
		return slices.Contains(m.AllowedUserIDs, actor)
	}
	return parent != nil && slices.Contains(parent.AllowedUserIDs, actor)
}

func ValidUploadPolicy(value string) bool {
	return value == UploadOwner || value == UploadMembers || value == UploadSelected
}

// CheckFolderPath проверяет каждый уровень одинаково для чтения и записи.
// Загрузчик родителя работает как с кэшем запроса, так и внутри транзакции.
func CheckFolderPath(ctx context.Context, f Folder, actor string, load func(context.Context, string) (Folder, error)) error {
	return walkFolderPath(ctx, f, load, func(f Folder) error {
		if actor == "" {
			return sql.ErrNoRows
		}
		if f.DeletedAt != nil {
			if actor == f.OwnerID {
				return ErrTrashState
			}
			return sql.ErrNoRows
		}
		if actor != f.OwnerID && f.Visibility != VisibilityAll && !slices.Contains(f.AllowedUserIDs, actor) {
			return sql.ErrNoRows
		}
		return nil
	})
}

func walkFolderPath(ctx context.Context, f Folder, load func(context.Context, string) (Folder, error), check func(Folder) error) error {
	seen := map[string]bool{}
	for {
		if seen[f.ID] {
			return ErrTrashState
		}
		seen[f.ID] = true
		if err := check(f); err != nil {
			return err
		}
		if f.ParentID == nil {
			return nil
		}
		parent, err := load(ctx, *f.ParentID)
		if err != nil {
			return err
		}
		f = parent
	}
}

func folderLoader(q rowQuerier) func(context.Context, string) (Folder, error) {
	return func(ctx context.Context, id string) (Folder, error) { return getFolder(ctx, q, id) }
}

func visibleFolder(ctx context.Context, q rowQuerier, id, actor string) (Folder, error) {
	f, err := getFolder(ctx, q, id)
	if err != nil {
		return Folder{}, err
	}
	err = CheckFolderPath(ctx, f, actor, folderLoader(q))
	return f, err
}

// Создавать подпапки может только владелец родительской папки.
func checkParent(ctx context.Context, q rowQuerier, parent *string, actor string) error {
	if parent == nil {
		return nil
	}
	f, err := visibleFolder(ctx, q, *parent, actor)
	if err != nil {
		return err
	}
	if actor != f.OwnerID {
		return ErrNotOwner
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
		if err := p.add(ctx, tx, id, users); err != nil {
			return err
		}
		if p.isFolder && visibility == VisibilityRestricted {
			return grantUploadersView(ctx, tx, id)
		}
		return nil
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
