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
	for _, path := range []string{
		"/", "/app.js", "/style.css", "/landscape.svg", "/home.svg", "/media.css",
		"/media-waves.svg", "/media-all.svg", "/media-photo.svg", "/media-video.svg",
		"/media-trash.svg", "/media-filter.svg", "/InterVariable.woff2", "/Inter-LICENSE.txt",
		"/media-back.svg", "/viewer-line.svg", "/folders.css",
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Errorf("%s: status %d, size %d", path, rec.Code, rec.Body.Len())
		}
	}
}

func TestMediaPreview(t *testing.T) {
	repo := uploadRepository(t)
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := newHandler(store, repo, devConfig(t, defaultMaxUploadBytes))
	const original = "\xff\xd8\xfforiginal"
	const preview = "\x89PNG\r\n\x1a\nthumb"
	file, thumb := uuid.NewV4(), uuid.NewV4()
	if err := store.Save(file, strings.NewReader(original)); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(thumb, strings.NewReader(preview)); err != nil {
		t.Fatal(err)
	}
	key := thumb.String()
	item := db.MediaItem{
		ID: uuid.NewV4().String(), OwnerID: "u-2", StorageKey: file.String(), ThumbKey: &key,
		OriginalName: "photo.jpg", MediaType: "image", MimeType: "image/jpeg",
		SizeBytes: int64(len(original)), CreatedAt: time.Now().UTC(),
		Visibility: db.VisibilityRestricted, AllowedUserIDs: []string{"u-3"},
	}
	if err := repo.CreateMediaItem(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	check := func(user string, status int, body, mime string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/media/"+item.ID+"/preview", nil)
		if user != "" {
			req.Header.Set("X-User-Id", user)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status || (status == http.StatusOK && (rec.Body.String() != body || rec.Header().Get("Content-Type") != mime)) {
			t.Errorf("preview for %q: %d %q %q", user, rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
		}
	}
	check("", http.StatusUnauthorized, "", "")
	check("u-1", http.StatusNotFound, "", "")
	check("u-2", http.StatusOK, preview, "image/png")
	check("u-3", http.StatusOK, preview, "image/png")
	if err := store.Remove(thumb); err != nil {
		t.Fatal(err)
	}
	check("u-3", http.StatusOK, original, "image/jpeg")
	if err := repo.TrashMedia(t.Context(), item.ID, item.OwnerID); err != nil {
		t.Fatal(err)
	}
	check("u-3", http.StatusNotFound, "", "")
	check("u-2", http.StatusNotFound, "", "")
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
		for _, item := range response.Items {
			if !item.TakenAt.Equal(now) || !item.CreatedAt.Equal(now) {
				t.Fatalf("legacy item without taken_at: %+v", item)
			}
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

func TestViewerMetadata(t *testing.T) {
	a := testFamily(t)
	f := a.folder(`{"name":"View","upload_policy":"members"}`)
	id := a.upload("u-3", f.ID, 201)
	path := "/api/v1/media/" + id
	for _, actor := range []string{"u-3", "u-2", "u-1"} {
		check := func(raw json.RawMessage) {
			t.Helper()
			var got struct {
				ID        string    `json:"id"`
				OwnerID   string    `json:"owner_id"`
				Author    string    `json:"owner_display_name"`
				Name      string    `json:"original_name"`
				CanDelete *bool     `json:"can_delete"`
				Taken     time.Time `json:"taken_at"`
				Created   time.Time `json:"created_at"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.ID != id || got.OwnerID != "u-3" || got.Author != "Dev 3" || got.Name != "sample.png" ||
				got.CanDelete == nil || *got.CanDelete != (actor == "u-3") || got.Created.IsZero() ||
				!got.Taken.Equal(got.Created) || strings.Contains(string(raw), "storage_key") {
				t.Fatalf("metadata for %s: %s", actor, raw)
			}
		}
		for _, url := range []string{"media", "folders/" + f.ID + "/media"} {
			var list struct {
				Items []json.RawMessage `json:"items"`
			}
			if err := json.Unmarshal([]byte(a.call(actor, "GET", url, "", 200)), &list); err != nil || len(list.Items) != 1 {
				t.Fatalf("list: %+v %v", list, err)
			}
			check(list.Items[0])
		}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Accept", "application/json")
		check([]byte(a.do(actor, req, 200)))
		if actor != "u-3" {
			a.call(actor, "DELETE", "media/"+id, "", 403)
		}
	}
	a.call("u-3", "PATCH", "media/"+id+"/visibility", `{"visibility":"restricted","allowed_user_ids":["u-2"]}`, 204)
	req := httptest.NewRequest("GET", path, nil)
	req.Header.Set("Accept", "application/json")
	a.do("u-1", req, 404)
}
