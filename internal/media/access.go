package media

import (
	"context"
	"slices"

	"cloud/internal/db"
)

type Visibility = string

const (
	VisibilityAll        = db.VisibilityAll
	VisibilityRestricted = db.VisibilityRestricted
)

type AccessInfo = db.MediaItem

type AccessChecker interface {
	CanView(userID string, media AccessInfo) bool
}

type Policy struct{}

func (Policy) CanView(userID string, item AccessInfo) bool {
	return userID != "" && item.DeletedAt == nil &&
		allowed(userID, item.OwnerID, item.Visibility, item.AllowedUserIDs)
}

func allowed(user, owner, visibility string, ids []string) bool {
	return user == owner || visibility == VisibilityAll ||
		(visibility == VisibilityRestricted && slices.Contains(ids, user))
}

// CanViewInFolder проверяет объект и все родительские папки для списка и выдачи файла.
func (p Policy) CanViewInFolder(ctx context.Context, repo db.Repository, user string, item AccessInfo) (bool, error) {
	if !p.CanView(user, item) {
		return false, nil
	}
	seen := make(map[string]bool)
	for id := item.FolderID; id != nil; {
		if seen[*id] {
			return false, nil
		}
		seen[*id] = true
		f, err := repo.GetFolder(ctx, *id)
		if err != nil {
			return false, err
		}
		if f.DeletedAt != nil || !allowed(user, f.OwnerID, f.Visibility, f.AllowedUserIDs) {
			return false, nil
		}
		id = f.ParentID
	}
	return true, nil
}
