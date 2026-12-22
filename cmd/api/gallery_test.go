package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	"cloud/internal/db"
	"cloud/internal/storage"
)

func TestWebAssets(t *testing.T) {
	handler := newHandler(nil, nil, config{})
	for _, path := range []string{"/", "/app.js", "/style.css", "/landscape.svg"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: status %d, size %d", path, rec.Code, rec.Body.Len())
		}
	}
}

func TestGalleryAccess(t *testing.T) {
	repo := uploadRepository(t)
	ctx := t.Context()
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(store, repo, devConfig(t, defaultMaxUploadBytes))
	request := func(path, user, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-User-Id", user)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	now := time.Now().UTC()
	parent := db.Folder{ID: "parent", OwnerID: "u-1", Visibility: db.VisibilityRestricted, CreatedAt: now}
	child := db.Folder{ID: "child", OwnerID: "u-1", ParentID: &parent.ID, CreatedAt: now}
	for _, folder := range []db.Folder{parent, child} {
		if err := repo.CreateFolder(ctx, folder); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name string, folder *string, deleted *time.Time, visibility string) string {
		t.Helper()
		key := uuid.NewV4()
		if err := store.Save(key, strings.NewReader("0123456789")); err != nil {
			t.Fatal(err)
		}
		item := db.MediaItem{
			ID: uuid.NewV4().String(), OwnerID: "u-1", StorageKey: key.String(), OriginalName: name,
			MediaType: "video", MimeType: "video/mp4", SizeBytes: 10, CreatedAt: now,
			FolderID: folder, DeletedAt: deleted, Visibility: visibility, AllowedUserIDs: []string{"u-2"},
		}
		if err := repo.CreateMediaItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		return "/api/v1/media/" + item.ID
	}
	public := add("family.mp4", nil, nil, db.VisibilityAll)
	private := add("shared.mp4", nil, nil, db.VisibilityRestricted)
	nested := add("nested.mp4", &child.ID, nil, db.VisibilityAll)
	trash := add("trash.mp4", nil, &now, db.VisibilityAll)
	for _, tc := range []struct {
		user   string
		want   int
		hidden []string
	}{
		{"u-1", 3, []string{trash}},
		{"u-2", 2, []string{trash, nested}},
		{"u-3", 1, []string{trash, nested, private}},
	} {
		rec := request("/api/v1/media", tc.user, "")
		var response struct {
			Items []galleryItem `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		if len(response.Items) != tc.want || strings.Contains(rec.Body.String(), "storage_key") {
			t.Fatalf("unexpected gallery for %q: %s", tc.user, rec.Body)
		}
		for _, path := range tc.hidden {
			if got := request(path+"?download", tc.user, "").Code; got != http.StatusNotFound {
				t.Errorf("hidden item %s, user %q: got %d", path, tc.user, got)
			}
		}
	}
	if got := request(public, "missing", "").Code; got != http.StatusUnauthorized {
		t.Errorf("unknown user got %d", got)
	}
	rec := request(private, "u-2", "bytes=2-5")
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "2345" {
		t.Errorf("range: %d %q", rec.Code, rec.Body)
	}
	rec = request(public+"?download", "u-3", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Disposition") != "attachment; filename=family.mp4" {
		t.Errorf("download: %d %v", rec.Code, rec.Header())
	}
}
