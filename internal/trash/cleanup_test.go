package trash

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"uuid"

	"cloud/internal/db"
	"cloud/internal/storage"
)

const day = 24 * time.Hour

var now = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

type fixture struct {
	*testing.T
	Cleaner
	log bytes.Buffer
}

func setup(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	conn, err := db.Open(t.Context(), filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.SeedDevUsers(t.Context(), conn); err != nil {
		t.Fatal(err)
	}
	store, err := storage.NewLocal(filepath.Join(root, "storage"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{T: t, Cleaner: Cleaner{DB: conn, Store: store, Retention: 30 * day}}
	f.Log = slog.New(slog.NewJSONHandler(&f.log, nil))
	return f
}

func (f *fixture) object() string {
	f.Helper()
	key := uuid.NewV4()
	if err := f.Store.Save(key, strings.NewReader("photo")); err != nil {
		f.Fatal(err)
	}
	return key.String()
}

func (f *fixture) add(id string, deleted *time.Time, folder, thumb *string) db.MediaItem {
	f.Helper()
	m := db.MediaItem{ID: id, OwnerID: "u-2", StorageKey: f.object(), ThumbKey: thumb, FolderID: folder,
		OriginalName: "family.jpg", MediaType: "image", MimeType: "image/jpeg", SizeBytes: 5,
		CreatedAt: now.Add(-100 * day), DeletedAt: deleted, Visibility: db.VisibilityRestricted, AllowedUserIDs: []string{"u-3"}}
	if err := db.NewRepository(f.DB).CreateMediaItem(f.Context(), m); err != nil {
		f.Fatal(err)
	}
	return m
}

func (f *fixture) checkFile(key string, want bool) {
	f.Helper()
	src, err := f.Store.Open(uuid.MustParse(key))
	if err == nil {
		if err := src.Close(); err != nil {
			f.Fatal(err)
		}
	}
	if want && err != nil || !want && !errors.Is(err, fs.ErrNotExist) {
		f.Fatalf("file %q present=%v: %v", key, want, err)
	}
}

func (f *fixture) checkRows(want int, query string, args ...any) {
	f.Helper()
	var got int
	if err := f.DB.QueryRowContext(f.Context(), query, args...).Scan(&got); err != nil || got != want {
		f.Fatalf("%s %v: got %d want %d, err=%v", query, args, got, want, err)
	}
}

func (f *fixture) checkItem(m db.MediaItem, present bool) {
	f.Helper()
	n := 0
	if present {
		n = 1
	}
	f.checkRows(n, "SELECT count(*) FROM media_items WHERE id=?", m.ID)
	f.checkRows(n, "SELECT count(*) FROM media_permissions WHERE media_id=?", m.ID)
	f.checkFile(m.StorageKey, present)
}

func (f *fixture) run() Stats {
	f.Helper()
	stats, err := f.Cleaner.Run(f.Context(), now.In(time.FixedZone("UTC+4", 4*3600)))
	if err != nil {
		f.Fatal(err)
	}
	return stats
}

func TestRetentionAndRetry(t *testing.T) {
	f := setup(t)
	cutoff := now.Add(-30 * day)
	old := now.Add(-31 * day)
	recent := now.Add(-29*day - 23*time.Hour)
	border := cutoff.Add(time.Nanosecond)
	thumb := f.object()
	exact := f.add("exact", &cutoff, nil, &thumb)
	older := f.add("older", &old, nil, nil)
	missing := f.add("missing", &old, nil, nil)
	young := f.add("young", &recent, nil, nil)
	almost := f.add("almost", &border, nil, nil)
	active := f.add("active", nil, nil, nil)
	if err := f.Store.Remove(uuid.MustParse(missing.StorageKey)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.DB.Exec("UPDATE media_items SET deleted_at=? WHERE id='exact'", cutoff.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got := f.run(); got != (Stats{Deleted: 3, Skipped: 2}) {
		t.Fatalf("stats: %+v", got)
	}
	f.checkFile(thumb, false)
	for _, m := range []db.MediaItem{exact, older, missing} {
		f.checkItem(m, false)
	}
	for _, m := range []db.MediaItem{young, almost, active} {
		f.checkItem(m, true)
	}
	if got := f.run(); got != (Stats{Skipped: 2}) {
		t.Fatalf("repeat: %+v", got)
	}
	f.checkRows(1, "SELECT count(*) FROM media_items WHERE id='active' AND deleted_at IS NULL")
}

func (f *fixture) folder(id string, parent *string) string {
	f.Helper()
	folder := db.Folder{ID: id, OwnerID: "u-2", Name: id, ParentID: parent, CreatedAt: now.Add(-90 * day),
		Visibility: db.VisibilityRestricted, UploadPolicy: db.UploadSelected, UploadUserIDs: []string{"u-3"}}
	if err := db.NewRepository(f.DB).CreateFolder(f.Context(), folder); err != nil {
		f.Fatal(err)
	}
	return id
}

func (f *fixture) expireFolders() {
	f.Helper()
	if _, err := f.DB.Exec("UPDATE folders SET deleted_at=?", now.Add(-31*day).Format(time.RFC3339Nano)); err != nil {
		f.Fatal(err)
	}
}

func TestFolderCleanupAndDryRun(t *testing.T) {
	f := setup(t)
	old, recent := now.Add(-31*day), now.Add(-time.Hour)
	parent := f.folder("top", nil)
	child := f.folder("child", &parent)
	thumb := f.object()
	expired := f.add("expired", &old, &child, &thumb)
	blocked := f.folder("blocked", nil)
	nested := f.folder("nested", &blocked)
	young := f.add("young", &recent, &nested, nil)
	withActive := f.folder("with-active", nil)
	active := f.add("active", nil, &withActive, nil)
	f.expireFolders()
	f.DryRun = true
	if got := f.run(); got != (Stats{WouldDelete: 1, WouldDeleteFolders: 2, Skipped: 1, FoldersSkipped: 3}) {
		t.Fatalf("dry run: %+v", got)
	}
	f.checkRows(5, "SELECT count(*) FROM folders")
	f.checkItem(expired, true)
	f.checkFile(thumb, true)
	f.DryRun = false
	if got := f.run(); got != (Stats{Deleted: 1, FoldersDeleted: 2, Skipped: 1, FoldersSkipped: 3}) {
		t.Fatalf("run: %+v", got)
	}
	f.checkRows(0, "SELECT count(*) FROM folders WHERE id IN ('top','child')")
	f.checkRows(3, "SELECT count(*) FROM folder_permissions")
	f.checkRows(3, "SELECT count(*) FROM folder_uploaders")
	f.checkRows(1, "SELECT count(*) FROM media_items WHERE id='young' AND folder_id='nested'")
	f.checkItem(young, true)
	f.checkItem(active, true)
	f.checkItem(expired, false)
	f.checkFile(thumb, false)
	stats, err := f.Cleaner.Run(t.Context(), now.Add(30*day))
	if err != nil || stats.FoldersDeleted != 2 || stats.Deleted != 1 {
		t.Fatalf("later: %+v %v", stats, err)
	}
	f.checkRows(1, "SELECT count(*) FROM folders WHERE id='with-active'")
}

type interceptStore struct {
	storage.Store
	remove func(uuid.UUID) error
}

func (s interceptStore) Remove(key uuid.UUID) error { return s.remove(key) }

func TestStorageErrorRetainsRowAndFolder(t *testing.T) {
	f := setup(t)
	old := now.Add(-40 * day)
	id := f.folder("trip", nil)
	thumb := f.object()
	failed := f.add("failed", &old, &id, &thumb)
	other := f.add("other", &old, nil, nil)
	f.expireFolders()
	store := f.Store
	f.Store = interceptStore{store, func(key uuid.UUID) error {
		if key.String() == failed.StorageKey {
			return fs.ErrPermission
		}
		return store.Remove(key)
	}}
	if got := f.run(); got != (Stats{Deleted: 1, Errors: 1, FoldersSkipped: 1}) {
		t.Fatalf("failed: %+v", got)
	}
	f.checkItem(failed, true)
	f.checkItem(other, false)
	f.checkFile(thumb, false)
	f.checkRows(1, "SELECT count(*) FROM folders")
	if !strings.Contains(f.log.String(), `"media_id":"failed"`) {
		t.Fatalf("missing error log: %s", f.log.String())
	}
	f.Store = store
	if got := f.run(); got != (Stats{Deleted: 1, FoldersDeleted: 1}) {
		t.Fatalf("retry: %+v", got)
	}
	f.checkItem(failed, false)
}

func TestRestoreBeforePurge(t *testing.T) {
	f := setup(t)
	old := now.Add(-40 * day)
	m := f.add("restore", &old, nil, nil)
	files, err := db.ListTrashFiles(t.Context(), f.DB)
	if err != nil || len(files) != 1 {
		t.Fatalf("candidates: %v %v", files, err)
	}
	if err := db.NewRepository(f.DB).RestoreMedia(t.Context(), m.ID, m.OwnerID); err != nil {
		t.Fatal(err)
	}
	ok, err := db.PurgeTrashFile(t.Context(), f.DB, files[0], now.Add(-30*day), false, func() error {
		t.Fatal("attempt to remove restored file")
		return nil
	})
	if err != nil || ok {
		t.Fatalf("purge: %t %v", ok, err)
	}
	f.checkItem(m, true)
}

func TestCancelFinishesCurrentFile(t *testing.T) {
	f := setup(t)
	old := now.Add(-31 * day)
	first := f.add("a", &old, nil, nil)
	second := f.add("b", &old, nil, nil)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	store := f.Store
	f.Store = interceptStore{store, func(id uuid.UUID) error {
		cancel()
		return store.Remove(id)
	}}
	stats, err := f.Cleaner.Run(ctx, now)
	if !errors.Is(err, context.Canceled) || stats.Deleted != 1 {
		t.Fatalf("cancel: %+v %v", stats, err)
	}
	f.checkItem(first, false)
	f.checkItem(second, true)
}

func TestUnsafeKeysAndRecentFolder(t *testing.T) {
	f := setup(t)
	old := now.Add(-40 * day)
	active := f.add("active", nil, nil, nil)
	invalid := "../unsafe"
	invalidThumb := f.add("invalid", &old, nil, &invalid)
	sharedThumb := f.add("shared", &old, nil, &active.StorageKey)
	parent := f.folder("parent", nil)
	f.folder("recent", &parent)
	f.expireFolders()
	if _, err := f.DB.Exec("UPDATE folders SET deleted_at=? WHERE id='recent'", now.Add(-day).Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	if got := f.run(); got != (Stats{Errors: 2, FoldersSkipped: 2}) {
		t.Fatalf("unexpected result: %+v", got)
	}
	f.checkItem(active, true)
	f.checkItem(invalidThumb, true)
	f.checkItem(sharedThumb, true)
	f.checkRows(2, "SELECT count(*) FROM folders")
}
