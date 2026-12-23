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

	"cloud/migrations"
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
	checkCount(t, conn, "SELECT count(*) FROM schema_migrations", 5)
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
	folder := Folder{UploadUserIDs: []string{}, UploadPolicy: UploadOwner, ID: "folder", OwnerID: "u-1", Name: "Family", CreatedAt: now,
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
	item.OwnerDisplayName = "Dev 1"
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
	if err := repo.TrashFolder(ctx, parent.ID, parent.OwnerID); !errors.Is(err, ErrForeignContent) {
		t.Fatalf("foreign subfolder without files: %v", err)
	}
	checkCount(t, conn, "SELECT count(*) FROM folders WHERE deleted_at IS NOT NULL", 0)
	item := MediaItem{ID: "m", OwnerID: "u-2", FolderID: &child.ID, StorageKey: "key",
		OriginalName: "image.jpg", MimeType: "image/jpeg", MediaType: "image", SizeBytes: 42,
		Visibility: VisibilityRestricted, AllowedUserIDs: []string{"u-1", "u-3"}, CreatedAt: parent.CreatedAt}
	if err := repo.CreateMediaItem(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err := repo.TrashFolder(ctx, parent.ID, parent.OwnerID); !errors.Is(err, ErrForeignContent) {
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

func TestFolderPolicyMigration(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	conn, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `CREATE TABLE schema_migrations(version TEXT PRIMARY KEY,applied_at TEXT NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"001_init.sql", "002_user_roles.sql", "003_folder_trash.sql"} {
		src, err := migrations.Files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, string(src)); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.ExecContext(ctx, "INSERT INTO schema_migrations(version) VALUES(?)", name); err != nil {
			t.Fatal(err)
		}
	}
	if err := SeedDevUsers(ctx, conn); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO folders(id,owner_id,name,created_at) VALUES('legacy','u-1','Original',?)`, timestamp(time.Now())); err != nil {
		t.Fatal(err)
	}
	script, err := migrations.Files.ReadFile("004_folder_upload_policy.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=ON;
		INSERT INTO schema_migrations(version) VALUES('004_folder_upload_policy.sql');
		INSERT INTO folders(id,owner_id,parent_id,name,visibility,upload_policy,created_at)
			SELECT 'shared',owner_id,id,'Family','restricted','members',created_at FROM folders WHERE id='legacy';
		INSERT INTO folder_permissions SELECT id,'u-2',created_at FROM folders WHERE id='shared';
		INSERT INTO media_items(id,owner_id,folder_id,storage_key,original_name,mime_type,media_type,size_bytes,created_at)
			SELECT 'existing','u-2',id,'existing','file.png','image/png','image',100,created_at FROM folders WHERE id='shared';`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, conn); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(conn)
	if err := repo.CheckUpload(ctx, "shared", "u-2", "image/png"); err != nil {
		t.Fatal(err)
	}
	checkCount(t, conn, "SELECT count(*) FROM folders WHERE id='shared' AND upload_policy='members' AND parent_id='legacy'", 1)
	checkCount(t, conn, "SELECT count(*) FROM media_items WHERE folder_id='shared'", 1)
	checkCount(t, conn, "SELECT count(*) FROM pragma_foreign_key_check", 0)
	f, err := repo.GetFolder(ctx, "legacy")
	if err != nil || f.UploadPolicy != UploadOwner || f.Name != "Original" {
		t.Fatalf("migration: %+v %v", f, err)
	}
	if err := repo.CheckUpload(ctx, f.ID, "u-2", "image/png"); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("legacy folder: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "UPDATE folders SET upload_policy='anyone'"); err == nil {
		t.Fatal("invalid policy accepted")
	}
}

func TestUploadRechecksPermissions(t *testing.T) {
	conn := testDB(t)
	ctx := t.Context()
	if err := SeedDevUsers(ctx, conn); err != nil {
		t.Fatal(err)
	}
	repo := NewRepository(conn)
	root := Folder{ID: "root", Name: "Root", OwnerID: "u-1", CreatedAt: time.Now().UTC()}
	child := Folder{ID: "child", ParentID: &root.ID, Name: "Pics", OwnerID: "u-1", UploadPolicy: UploadMembers, CreatedAt: root.CreatedAt}
	for _, f := range []Folder{root, child} {
		if err := repo.CreateFolder(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	m := MediaItem{ID: "photo", OwnerID: "u-2", FolderID: &child.ID, StorageKey: "key", OriginalName: "a.png", MediaType: "image", MimeType: "image/png", SizeBytes: 12, CreatedAt: root.CreatedAt}
	if err := repo.CheckUpload(ctx, child.ID, m.OwnerID, m.MimeType); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetUploadPolicy(ctx, child.ID, child.OwnerID, UploadOwner, nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateUpload(ctx, m, m.MimeType); !errors.Is(err, ErrNotOwner) {
		t.Fatalf("revoked permission: %v", err)
	}
	if err := repo.SetUploadPolicy(ctx, child.ID, child.OwnerID, UploadMembers, nil); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateUpload(ctx, m, "application/octet-stream"); !errors.Is(err, ErrUnsupportedMedia) {
		t.Fatalf("spoofed type: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "UPDATE folders SET deleted_at=? WHERE id=?", timestamp(time.Now()), root.ID); err != nil {
		t.Fatal(err)
	}
	if err := repo.CheckUpload(ctx, child.ID, m.OwnerID, m.MimeType); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("trashed ancestor: %v", err)
	}
	if err := repo.CreateUpload(ctx, m, m.MimeType); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("trashed ancestor: %v", err)
	}
	if err := repo.CheckUpload(ctx, child.ID, child.OwnerID, m.MimeType); !errors.Is(err, ErrTrashState) {
		t.Fatalf("owner and trashed ancestor: %v", err)
	}
	checkCount(t, conn, "SELECT count(*) FROM media_items", 0)
}
