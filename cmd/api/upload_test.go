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

	"cloud/internal/storage"
)

const uploadURL = "/api/v1/media/upload"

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
	handler := newHandler(store, defaultMaxUploadBytes)
	data := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 1<<20)...)
	var previous uuid.UUID
	for _, name := range []string{"../../photo.png", `..\..\photo.png`} {
		req := uploadRequest(t, "file", name, data)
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
		if got.OriginalName != "photo.png" || got.ContentType != "image/png" || got.Size != int64(len(data)) {
			t.Fatalf("unexpected metadata: %+v", got)
		}
		stored, err := os.ReadFile(filepath.Join(dir, got.ID.String()))
		if err != nil || !bytes.Equal(stored, data) {
			t.Fatalf("stored file differs from upload, err = %v", err)
		}
	}
}

func TestUploadRejected(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(store, 1024)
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
		{"too large including multipart headers", large, http.StatusRequestEntityTooLarge},
		{"too large without length", unknownSize, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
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
