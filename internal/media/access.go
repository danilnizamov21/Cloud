package media

import (
	"context"
	"slices"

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
	if p.user == f.OwnerID || trash {
		return p.user == f.OwnerID, nil
	}
	seen := map[string]bool{}
	for {
		if seen[f.ID] || f.DeletedAt != nil {
			return false, nil
		}
		seen[f.ID] = true
		if p.user != f.OwnerID && f.Visibility != db.VisibilityAll && !slices.Contains(f.AllowedUserIDs, p.user) {
			return false, nil
		}
		if f.ParentID == nil {
			return true, nil
		}
		parent, err := p.folder(ctx, *f.ParentID)
		if err != nil {
			return false, err
		}
		f = parent
	}
}

func (p *Policy) CanViewMedia(ctx context.Context, m db.MediaItem, trash bool) (bool, error) {
	if p.user == "" || (m.DeletedAt != nil) != trash {
		return false, nil
	}
	if p.user == m.OwnerID || trash {
		return p.user == m.OwnerID, nil
	}
	if m.Visibility == db.VisibilityRestricted && len(m.AllowedUserIDs) > 0 {
		return slices.Contains(m.AllowedUserIDs, p.user), nil
	}
	if m.FolderID == nil {
		return m.Visibility == db.VisibilityAll, nil
	}
	f, err := p.folder(ctx, *m.FolderID)
	if err != nil {
		return false, err
	}
	// Пустой список restricted наследует только явные разрешения ближайшей папки.
	if m.Visibility == db.VisibilityRestricted && !slices.Contains(f.AllowedUserIDs, p.user) {
		return false, nil
	}
	return p.CanViewFolder(ctx, f, false)
}
