package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	conn, err := Open(t.Context(), filepath.Join(t.TempDir(), "data", "family-cloud.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	return conn
}

func checkCount(t *testing.T, conn *sql.DB, query string, want int) {
	t.Helper()
	var got int
	if err := conn.QueryRowContext(t.Context(), query).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("%s: got %d, want %d", query, got, want)
	}
}

func TestMigrationsAndConnections(t *testing.T) {
	ctx := t.Context()
	conn := testDB(t)
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	checkCount(t, conn, "SELECT count(*) FROM schema_migrations", 3)
	checkCount(t, conn, "SELECT count(*) FROM users", 0)
	checkCount(t, conn, `SELECT count(*) FROM sqlite_schema WHERE type='index' AND name IN (
		'idx_folders_owner','idx_folders_parent','idx_media_owner','idx_media_folder',
		'idx_media_year_active','idx_media_trash_ttl')`, 6)

	// Удерживаем первое соединение, чтобы пул открыл второе.
	for range 2 {
		c, err := conn.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		})
		for pragma, want := range map[string]string{
			"foreign_keys": "1", "journal_mode": "wal", "busy_timeout": "5000",
		} {
			var got string
			if err := c.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != want {
				t.Errorf("%s = %s, want %s", pragma, got, want)
			}
		}
	}
}

func TestSeedAndUsers(t *testing.T) {
	ctx := t.Context()
	conn := testDB(t)
	repo := NewRepository(conn)
	for range 2 {
		if err := SeedDevUsers(ctx, conn); err != nil {
			t.Fatal(err)
		}
	}
	checkCount(t, conn, "SELECT count(*) FROM users", 3)
	for _, id := range []string{"u-1", "u-2", "u-3"} {
		u, err := repo.GetUser(ctx, id)
		role := RoleUser
		if id == DefaultDevUserID {
			role = RoleAdmin
		}
		if err != nil || u.ID != id || u.CreatedAt.IsZero() || u.Role != role {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	u := User{ID: "u-4", Role: RoleUser, Email: "test@example.test", PasswordHash: "secret", DisplayName: "Test", CreatedAt: time.Now().UTC()}
	if err := repo.CreateUser(ctx, u); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetUser(ctx, u.ID)
	if err != nil || got != u {
		t.Fatalf("user round trip failed: %v", err)
	}
	data, err := json.Marshal(got)
	if err != nil || strings.Contains(string(data), u.PasswordHash) {
		t.Fatalf("invalid public user JSON: %v", err)
	}
}

func TestMediaAndPermissions(t *testing.T) {
	ctx := t.Context()
	conn := testDB(t)
	if err := SeedDevUsers(ctx, conn); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(conn)
	now := time.Now().UTC()
	folder := Folder{ID: "folder", OwnerID: "u-1", Name: "Family", CreatedAt: now,
		Visibility: VisibilityRestricted, AllowedUserIDs: []string{"u-2"}}
	if err := repo.CreateFolder(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetFolder(ctx, folder.ID); err != nil || !reflect.DeepEqual(got, folder) {
		t.Fatalf("folder = %+v, err = %v", got, err)
	}
	if err := repo.SetFolderPermissions(ctx, folder.ID, folder.OwnerID, nil); err != nil {
		t.Fatal(err)
	}
	checkCount(t, conn, "SELECT count(*) FROM folder_permissions", 0)

	thumb := "thumbnail"
	taken := now.Add(-time.Hour)
	year := taken.Year()
	item := MediaItem{
		ID: "m-1", OwnerID: "u-1", FolderID: &folder.ID, StorageKey: "key", ThumbKey: &thumb,
		OriginalName: "clip.mp4", MimeType: "video/mp4", MediaType: "video", SizeBytes: 12345,
		TakenAt: &taken, YearGroup: &year, Visibility: VisibilityRestricted, AllowedUserIDs: []string{"u-2"},
		CreatedAt: now,
	}
	invalid := item
	invalid.AllowedUserIDs = []string{"u-2", "missing"}
	if err := repo.CreateMediaItem(ctx, invalid); err == nil {
		t.Fatal("expected invalid initial permissions to fail")
	}
	checkCount(t, conn, "SELECT count(*) FROM media_items", 0)
	checkCount(t, conn, "SELECT count(*) FROM media_permissions", 0)
	if err := repo.CreateMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.GetMediaItem(ctx, item.ID); err != nil || !reflect.DeepEqual(got, item) {
		t.Fatalf("media = %+v, err = %v", got, err)
	}
	if err := repo.SetMediaPermissions(ctx, item.ID, item.OwnerID, []string{"u-3", "u-2"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetMediaPermissions(ctx, item.ID, item.OwnerID, []string{"u-3", "missing"}); err == nil {
		t.Fatal("expected invalid user to fail")
	}
	got, err := repo.GetMediaItem(ctx, item.ID)
	if err != nil || !slices.Equal(got.AllowedUserIDs, []string{"u-2", "u-3"}) {
		t.Fatalf("permissions after rollback = %v, err = %v", got.AllowedUserIDs, err)
	}
	if err := repo.SetMediaPermissions(ctx, item.ID, item.OwnerID, nil); err != nil {
		t.Fatal(err)
	}
	checkCount(t, conn, "SELECT count(*) FROM media_permissions", 0)
}

func TestCascades(t *testing.T) {
	ctx := t.Context()
	conn := testDB(t)
	if err := SeedDevUsers(ctx, conn); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(conn)
	parent := Folder{ID: "parent", OwnerID: "u-1", Name: "Parent", CreatedAt: time.Now().UTC()}
	child := Folder{ID: "child", OwnerID: "u-1", ParentID: &parent.ID, Name: "Child",
		CreatedAt: parent.CreatedAt, Visibility: VisibilityRestricted, AllowedUserIDs: []string{"u-3"}}
	for _, f := range []Folder{parent, child} {
		if err := repo.CreateFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	// Имитируем ветку со смешанным владением из прежней схемы.
	if _, err := conn.ExecContext(ctx, "UPDATE folders SET owner_id='u-2' WHERE id='child'"); err != nil {
		t.Fatal(err)
	}
	item := MediaItem{ID: "m", OwnerID: "u-2", FolderID: &child.ID, StorageKey: "key",
		OriginalName: "image.jpg", MimeType: "image/jpeg", MediaType: "image", SizeBytes: 42,
		Visibility: VisibilityRestricted, AllowedUserIDs: []string{"u-1", "u-3"}, CreatedAt: parent.CreatedAt}
	if err := repo.CreateMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := repo.TrashFolder(ctx, parent.ID, parent.OwnerID); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("mixed ownership: %v", err)
	}
	checkCount(t, conn, "SELECT count(*) FROM folders WHERE deleted_at IS NOT NULL", 0)
	if _, err := conn.ExecContext(ctx, "DELETE FROM users WHERE id='u-1'"); err != nil {
		t.Fatal(err)
	}
	checkCount(t, conn, "SELECT count(*) FROM folders", 0)
	checkCount(t, conn, "SELECT count(*) FROM folder_permissions", 0)
	got, err := repo.GetMediaItem(ctx, item.ID)
	if err != nil || got.FolderID != nil || !slices.Equal(got.AllowedUserIDs, []string{"u-3"}) {
		t.Fatalf("after deleting folder owner: %+v, err = %v", got, err)
	}
	if _, err := conn.ExecContext(ctx, "DELETE FROM users WHERE id='u-2'"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetMediaItem(ctx, item.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected media cascade, got %v", err)
	}
	checkCount(t, conn, "SELECT count(*) FROM media_permissions", 0)
}

func TestConcurrentFirstRegistration(t *testing.T) {
	conn := testDB(t)
	repo := NewRepository(conn)
	start := make(chan struct{})
	for _, id := range []string{"a", "b", "c", "d"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			<-start
			_, err := repo.RegisterUser(t.Context(), User{ID: id, Email: id + "@example.test", Role: RoleAdmin,
				PasswordHash: "!", DisplayName: id, CreatedAt: time.Now()})
			if err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	t.Cleanup(func() {
		var admins, users int
		if err := conn.QueryRow("SELECT sum(role='admin'),sum(role='user') FROM users").Scan(&admins, &users); err != nil {
			t.Fatal(err)
		}
		if admins != 1 || users != 3 {
			t.Fatalf("admins=%d users=%d", admins, users)
		}
	})
}
