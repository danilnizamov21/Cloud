package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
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
	large := uploadRequest(t, "file", "a.mp4", make([]byte, 900))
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
		{"too large including multipart headers", large, http.StatusRequestEntityTooLarge},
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
