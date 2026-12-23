package media

import (
	"context"
	"database/sql"
	"errors"

	"cloud/internal/db"
)

// Policy живёт один запрос. Список и прямая выдача используют одни правила.
type Policy struct {
	repo    db.Repository
	user    string
	folders map[string]db.Folder
}

func NewPolicy(repo db.Repository, user string, folders []db.Folder) *Policy {
	p := &Policy{repo: repo, user: user, folders: make(map[string]db.Folder, len(folders))}
	for _, f := range folders {
		p.folders[f.ID] = f
	}
	return p
}

func (p *Policy) folder(ctx context.Context, id string) (db.Folder, error) {
	if f, ok := p.folders[id]; ok {
		return f, nil
	}
	f, err := p.repo.GetFolder(ctx, id)
	if err == nil {
		p.folders[id] = f
	}
	return f, err
}

// Обычный список и корзина разделены. Удалённые объекты доступны только владельцу.
func (p *Policy) CanViewFolder(ctx context.Context, f db.Folder, trash bool) (bool, error) {
	if p.user == "" || (f.DeletedAt != nil) != trash {
		return false, nil
	}
	if trash {
		return p.user == f.OwnerID, nil
	}
	err := db.CheckFolderPath(ctx, f, p.user, p.folder)
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, db.ErrTrashState) {
		return false, nil
	}
	return err == nil, err
}

func (p *Policy) CanViewMedia(ctx context.Context, m db.MediaItem, trash bool) (bool, error) {
	if p.user == "" || (m.DeletedAt != nil) != trash {
		return false, nil
	}
	if p.user == m.OwnerID || m.FolderID == nil || trash {
		return m.AllowsViewer(p.user, nil), nil
	}
	f, err := p.folder(ctx, *m.FolderID)
	if err != nil {
		return false, err
	}
	if !m.AllowsViewer(p.user, &f) {
		return false, nil
	}
	return p.CanViewFolder(ctx, f, false)
}
