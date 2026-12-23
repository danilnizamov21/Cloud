package main

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
	"uuid"

	"cloud/internal/db"
	"cloud/internal/storage"
)

const uploadURL = "/api/v1/media/upload"

func uploadRepository(t *testing.T) db.Repository {
	t.Helper()
	conn, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "cloud.db"))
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
	return db.NewRepository(conn)
}

func uploadRequest(t *testing.T, field, name string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile(field, name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, uploadURL, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestUpload(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir := filepath.Join(t.TempDir(), "storage")
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	repo := uploadRepository(t)
	handler := newHandler(store, repo, devConfig(t, defaultMaxUploadBytes))
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 1<<20)...)
	mp4 := []byte("\x00\x00\x00\x14ftypmp42\x00\x00\x00\x00mp42")
	var previous uuid.UUID
	for _, tc := range []struct {
		filename, original, mimeType, mediaType, owner string
		data                                           []byte
	}{
		{"../../photo.png", "photo.png", "image/png", "image", "u-1", png},
		{`..\..\photo.png`, "photo.png", "image/png", "image", "u-2", png},
		{"clip.mp4", "clip.mp4", "video/mp4", "video", "u-3", mp4},
	} {
		req := uploadRequest(t, "file", tc.filename, tc.data)
		req.Header.Set("X-User-Id", tc.owner)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected response: %d %s", rec.Code, rec.Body)
		}
		var got struct {
			ID           uuid.UUID `json:"id"`
			OriginalName string    `json:"original_name"`
			ContentType  string    `json:"content_type"`
			Size         int64     `json:"size"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.ID == uuid.Nil() || got.ID == previous {
			t.Fatalf("expected unique UUID, got %s", got.ID)
		}
		previous = got.ID
		if got.OriginalName != tc.original || got.ContentType != tc.mimeType || got.Size != int64(len(tc.data)) {
			t.Fatalf("unexpected metadata: %+v", got)
		}
		stored, err := os.ReadFile(filepath.Join(dir, got.ID.String()))
		if err != nil || !bytes.Equal(stored, tc.data) {
			t.Fatalf("stored file differs from upload, err = %v", err)
		}
		item, err := repo.GetMediaItem(t.Context(), got.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if item.OwnerID != tc.owner || item.StorageKey != got.ID.String() || item.OriginalName != got.OriginalName ||
			item.MediaType != tc.mediaType || item.MimeType != got.ContentType || item.SizeBytes != got.Size ||
			item.Visibility != db.VisibilityAll || item.CreatedAt.IsZero() || item.DeletedAt != nil {
			t.Fatalf("unexpected media row: %+v", item)
		}
	}
}

func TestUploadRejected(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(store, uploadRepository(t), devConfig(t, 1024))
	unknownOwner := uploadRequest(t, "file", "a.png", []byte("\x89PNG\r\n\x1a\n"))
	unknownOwner.Header.Set("X-User-Id", "missing")
	large := uploadRequest(t, "file", "a.mp4", make([]byte, 1025))
	unknownSize := uploadRequest(t, "file", "a.mp4", make([]byte, 2048))
	unknownSize.ContentLength = -1
	for _, tc := range []struct {
		name string
		req  *http.Request
		want int
	}{
		{"not multipart", httptest.NewRequest(http.MethodPost, uploadURL, nil), http.StatusBadRequest},
		{"missing file", uploadRequest(t, "other", "a.png", []byte("a")), http.StatusBadRequest},
		{"empty file", uploadRequest(t, "file", "a.png", nil), http.StatusBadRequest},
		{"unsupported type", uploadRequest(t, "file", "a.txt", []byte("hello")), http.StatusUnsupportedMediaType},
		{"unknown user", unknownOwner, http.StatusUnauthorized},
		{"too large file", large, http.StatusRequestEntityTooLarge},
		{"too large without length", unknownSize, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			if tc.req != unknownOwner {
				tc.req.Header.Set("X-User-Id", "u-1")
			}
			handler.ServeHTTP(rec, tc.req)
			if rec.Code != tc.want {
				t.Errorf("got %d, want %d", rec.Code, tc.want)
			}
		})
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected empty storage, got %v, err = %v", entries, err)
	}
}

func TestStreamLimitAndRollback(t *testing.T) {
	const limit = 8192
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	repo := uploadRepository(t)
	h := newHandler(store, repo, devConfig(t, limit))
	data := make([]byte, limit+1)
	copy(data, "\x89PNG\r\n\x1a\n")
	truncated := uploadRequest(t, "file", "cut.png", data[:limit])
	payload, err := io.ReadAll(truncated.Body)
	if err != nil {
		t.Fatal(err)
	}
	truncated.Body = io.NopCloser(bytes.NewReader(payload[:len(payload)-20]))
	truncated.ContentLength = -1
	chunked := uploadRequest(t, "file", "file.png", data)
	chunked.ContentLength = -1
	for _, tc := range []struct {
		req    *http.Request
		status int
	}{
		{uploadRequest(t, "file", "file.png", data), 413},
		{chunked, 413},
		{truncated, 400},
		{folderUpload(t, "unknown", "file.png", data[:limit], true), 404},
		{uploadRequest(t, "file", "file.png", data[:limit]), 201},
	} {
		tc.req.Header.Set("X-User-Id", "u-2")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, tc.req)
		if rec.Code != tc.status {
			t.Fatalf("got %d, want %d: %s", rec.Code, tc.status, rec.Body)
		}
		want := 0
		if tc.status == 201 {
			want = 1
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != want {
			t.Fatalf("unexpected files: %v %v", entries, err)
		}
		media, err := repo.ListMedia(t.Context(), false)
		if err != nil || len(media) != want || (want == 1 && media[0].SizeBytes != limit) {
			t.Fatalf("unexpected media: %+v %v", media, err)
		}
	}
}

type observingStore struct {
	storage.Store
	onSave func()
}

func (s observingStore) Save(id uuid.UUID, src io.Reader) error {
	s.onSave()
	return s.Store.Save(id, src)
}

func TestRevokeDuringStreamingUpload(t *testing.T) {
	ctx := t.Context()
	repo := uploadRepository(t)
	f := db.Folder{ID: "trip", Name: "Trip", OwnerID: "u-2", UploadPolicy: db.UploadSelected, UploadUserIDs: []string{"u-3"}, CreatedAt: time.Now().UTC()}
	if err := repo.CreateFolder(ctx, f); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 128<<10)
	copy(data, mp4Data)
	req := folderUpload(t, f.ID, "movie.mp4", data, false)
	req.Header.Set("X-User-Id", "u-3")
	remaining := &io.LimitedReader{R: req.Body, N: req.ContentLength}
	req.Body = io.NopCloser(remaining)
	req.ContentLength = -1
	observed := observingStore{store, func() {
		if remaining.N < int64(len(data)/2) {
			t.Fatal("upload buffered before Store.Save")
		}
		if err := repo.SetUploadPolicy(ctx, f.ID, f.OwnerID, db.UploadSelected, nil); err != nil {
			t.Fatal(err)
		}
	}}
	rec := httptest.NewRecorder()
	newHandler(observed, repo, devConfig(t, defaultMaxUploadBytes)).ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rec.Code)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("orphan: %v %v", entries, err)
	}
	if items, err := repo.ListMedia(ctx, false); err != nil || len(items) != 0 {
		t.Fatalf("media: %v %v", items, err)
	}
}

func TestUploadDatePriority(t *testing.T) {
	a := testFamily(t)
	// Минимальный APP1 с TIFF DateTimeOriginal без часового пояса.
	jpeg := []byte("\xff\xd8\xff\xe1\x00\x36Exif\x00\x00" +
		"II\x2a\x00\x08\x00\x00\x00\x01\x00" +
		"\x03\x90\x02\x00\x14\x00\x00\x00\x1a\x00\x00\x00\x00\x00\x00\x00" +
		"2019:05:04 10:11:12\x00\xff\xd9")
	png := testPNG(t)
	client := "2022-01-03T11:00:00+02:00"
	for _, tc := range []struct {
		name                   string
		data                   []byte
		client, modified, want string
	}{
		{"exif.jpg", jpeg, client, "1609459200000", "2019-05-04T10:11:12Z"},
		{"client.png", png, client, "1609459200000", "2022-01-03T09:00:00Z"},
		{"browser.png", png, "", "1609459200123", "2021-01-01T00:00:00.123Z"},
		{"missing.png", png, "", "", ""},
		{"broken.jpg", jpeg[:24], "invalid", "not-a-number", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var body bytes.Buffer
			form := multipart.NewWriter(&body)
			if tc.modified != "" {
				if err := form.WriteField("lastModified", tc.modified); err != nil {
					t.Fatal(err)
				}
			}
			part, err := form.CreateFormFile("file", tc.name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := part.Write(tc.data); err != nil {
				t.Fatal(err)
			}
			if tc.client != "" {
				if err := form.WriteField("client_created_at", tc.client); err != nil {
					t.Fatal(err)
				}
			}
			if err := form.Close(); err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest("POST", uploadURL, &body)
			req.Header.Set("Content-Type", form.FormDataContentType())
			var result uploadResponse
			raw := a.do("u-2", req, 201)
			if err := json.Unmarshal([]byte(raw), &result); err != nil {
				t.Fatal(err)
			}
			want := tc.want
			if want == "" {
				want = result.CreatedAt.Format(time.RFC3339Nano)
			}
			if result.CreatedAt.IsZero() || result.TakenAt.Format(time.RFC3339Nano) != want {
				t.Fatalf("wrong dates: %s, want %s", raw, want)
			}
			m, err := a.repo.GetMediaItem(t.Context(), result.ID.String())
			if err != nil || m.TakenAt == nil || !m.TakenAt.Equal(result.TakenAt) || !m.CreatedAt.Equal(result.CreatedAt) {
				t.Fatalf("stored dates: %+v %v", m, err)
			}
			detail := httptest.NewRequest("GET", "/api/v1/media/"+m.ID, nil)
			detail.Header.Set("Accept", "application/json")
			var metadata db.MediaMetadata
			if err := json.Unmarshal([]byte(a.do("u-3", detail, 200)), &metadata); err != nil ||
				!metadata.TakenAt.Equal(result.TakenAt) || !metadata.CreatedAt.Equal(result.CreatedAt) {
				t.Fatalf("API dates: %+v %v", metadata, err)
			}
		})
	}
}
