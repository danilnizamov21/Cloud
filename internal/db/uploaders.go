package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// CanUpload вызывается после проверки видимости всего пути к папке.
func (f Folder) CanUpload(actor string) bool {
	return actor != "" && f.DeletedAt == nil && (actor == f.OwnerID ||
		f.UploadPolicy == UploadMembers ||
		f.UploadPolicy == UploadSelected && slices.Contains(f.UploadUserIDs, actor))
}

func (r *repository) CheckUpload(ctx context.Context, id, actor, detectedType string) error {
	return checkUpload(ctx, r.conn, id, actor, detectedType)
}

func checkUpload(ctx context.Context, q rowQuerier, id, actor, detectedType string) error {
	f, err := visibleFolder(ctx, q, id, actor)
	if err != nil {
		return err
	}
	if !f.CanUpload(actor) {
		return ErrNotOwner
	}
	if f.UploadPolicy != UploadOwner {
		switch detectedType {
		case "image/jpeg", "image/png", "image/webp", "image/heic", "video/mp4", "video/quicktime", "video/webm":
		default:
			return ErrUnsupportedMedia
		}
	}
	return nil
}

func (r *repository) SetUploadPolicy(ctx context.Context, id, actor, policy string, userIDs []string) error {
	return withTx(ctx, r.conn, func(tx *sql.Tx) error {
		f, err := visibleFolder(ctx, tx, id, actor)
		if err != nil {
			return err
		}
		if actor != f.OwnerID {
			return ErrNotOwner
		}
		if !ValidUploadPolicy(policy) {
			return ErrInvalidUploadPolicy
		}
		f.UploadPolicy = policy
		if _, err := tx.ExecContext(ctx, "UPDATE folders SET upload_policy=? WHERE id=?", policy, id); err != nil {
			return err
		}
		return replaceUploaders(ctx, tx, f, userIDs)
	})
}

// Право просмотра сохраняется при отзыве загрузки. Его владелец меняет отдельно.
func replaceUploaders(ctx context.Context, tx *sql.Tx, f Folder, userIDs []string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM folder_uploaders WHERE folder_id=?", f.ID); err != nil {
		return err
	}
	for _, uid := range normalizeIDs(userIDs) {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", uid).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrInvalidAccess
		}
		if f.UploadPolicy != UploadSelected || uid == f.OwnerID {
			continue
		}
		if f.ParentID != nil {
			_, err := visibleFolder(ctx, tx, *f.ParentID, uid)
			if errors.Is(err, sql.ErrNoRows) || errors.Is(err, ErrTrashState) {
				return ErrParentAccess
			}
			if err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO folder_uploaders(folder_id,user_id) VALUES(?,?)", f.ID, uid); err != nil {
			return err
		}
	}
	if f.Visibility == VisibilityRestricted {
		return grantUploadersView(ctx, tx, f.ID)
	}
	return nil
}

func grantUploadersView(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO folder_permissions(folder_id,user_id,created_at)
		SELECT folder_id,user_id,? FROM folder_uploaders WHERE folder_id=?
		ON CONFLICT(folder_id,user_id) DO NOTHING`, timestamp(time.Now()), id)
	return err
}
