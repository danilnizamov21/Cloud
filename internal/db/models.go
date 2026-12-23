package db

import "time"

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	UploadOwner    = "owner"
	UploadMembers  = "members"
	UploadSelected = "selected"

	VisibilityAll        = "all"
	VisibilityRestricted = "restricted"
)

type User struct {
	ID           string    `json:"id"`
	Email        string    `json:"email"`
	Role         string    `json:"role"`
	PasswordHash string    `json:"-"`
	DisplayName  string    `json:"display_name"`
	CreatedAt    time.Time `json:"created_at"`
}

type Folder struct {
	UploadUserIDs  []string   `json:"upload_user_ids"`
	UploadPolicy   string     `json:"upload_policy"`
	DeletedAt      *time.Time `json:"deleted_at,omitempty"`
	ID             string     `json:"id"`
	OwnerID        string     `json:"owner_id"`
	ParentID       *string    `json:"parent_id"`
	Name           string     `json:"name"`
	Visibility     string     `json:"visibility"`
	AllowedUserIDs []string   `json:"allowed_user_ids"`
	CreatedAt      time.Time  `json:"created_at"`
}

type MediaItem struct {
	ID             string     `json:"id"`
	OwnerID        string     `json:"owner_id"`
	FolderID       *string    `json:"folder_id"`
	StorageKey     string     `json:"storage_key"`
	ThumbKey       *string    `json:"thumb_key"`
	OriginalName   string     `json:"original_name"`
	MimeType       string     `json:"mime_type"`
	MediaType      string     `json:"media_type"`
	SizeBytes      int64      `json:"size_bytes"`
	TakenAt        *time.Time `json:"taken_at"`
	YearGroup      *int       `json:"year_group"`
	Visibility     string     `json:"visibility"`
	AllowedUserIDs []string   `json:"allowed_user_ids"`
	DeletedAt      *time.Time `json:"deleted_at"`
	CreatedAt      time.Time  `json:"created_at"`
}
