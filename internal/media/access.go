package media

import "time"

type Visibility string

const (
	VisibilityAll        Visibility = "all"
	VisibilityRestricted Visibility = "restricted"
)

type AccessInfo struct {
	OwnerID        string
	DeletedAt      *time.Time
	Visibility     Visibility
	AllowedUserIDs []string
}

// AccessChecker централизует проверку права на просмотр медиа.
type AccessChecker interface {
	CanView(userID string, media AccessInfo) bool
}
