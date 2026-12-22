package main

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"path"
	"strings"
	"time"
	"uuid"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/storage"
)

type uploadHandler struct {
	store storage.Store
	repo  db.Repository
	limit int64
}

type uploadResponse struct {
	ID           uuid.UUID `json:"id"`
	OriginalName string    `json:"original_name"`
	ContentType  string    `json:"content_type"`
	Size         int64     `json:"size"`
}

func (h uploadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > h.limit {
		http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, h.limit)
	// Файлы больше 1 МиБ multipart временно сохраняет на диске.
	err := r.ParseMultipartForm(1 << 20)
	if err == nil {
		// Лимит включает и данные после последней границы multipart.
		_, err = io.Copy(io.Discard, r.Body)
	}
	if err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge || errors.Is(err, multipart.ErrMessageTooLarge) {
			http.Error(w, "request too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid multipart/form-data", http.StatusBadRequest)
		}
		return
	}

	files := r.MultipartForm.File["file"]
	if len(files) != 1 || len(r.MultipartForm.File) != 1 || files[0].Size == 0 {
		http.Error(w, "expected one non-empty file in field file", http.StatusBadRequest)
		return
	}
	header := files[0]
	name := path.Base(strings.ReplaceAll(header.Filename, `\`, "/"))
	if name == "." || name == ".." || name == "/" {
		http.Error(w, "invalid file name", http.StatusBadRequest)
		return
	}

	file, err := header.Open()
	if err != nil {
		uploadFailure(w, err)
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Printf("close upload: %v", err)
		}
	}()

	var prefix [512]byte
	n, err := file.ReadAt(prefix[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		uploadFailure(w, err)
		return
	}
	contentType := http.DetectContentType(prefix[:n])
	if contentType == "application/octet-stream" {
		// Для HEIC, MOV и других форматов без сигнатуры в net/http.
		contentType = mime.TypeByExtension(path.Ext(name))
	}
	mediaType, _, _ := strings.Cut(contentType, "/")
	if mediaType != "image" && mediaType != "video" {
		http.Error(w, "expected image or video", http.StatusUnsupportedMediaType)
		return
	}
	ownerID := auth.CurrentUser(r.Context()).ID
	var folderID *string
	if values := r.MultipartForm.Value["folder_id"]; len(values) > 1 {
		http.Error(w, "multiple folder_id fields", http.StatusBadRequest)
		return
	} else if len(values) == 1 {
		if parent := strings.TrimSpace(values[0]); parent != "" {
			if err := h.repo.CheckDestination(r.Context(), parent, ownerID); err != nil {
				resourceError(w, r, err)
				return
			}
			folderID = &parent
		}
	}
	id := uuid.NewV4()
	if err := h.store.Save(id, file); err != nil {
		uploadFailure(w, err)
		return
	}
	item := db.MediaItem{
		ID: id.String(), OwnerID: ownerID, FolderID: folderID, StorageKey: id.String(),
		OriginalName: name, MimeType: contentType, MediaType: mediaType,
		SizeBytes: header.Size, Visibility: db.VisibilityAll, CreatedAt: time.Now().UTC(),
	}
	if err := h.repo.CreateMediaItem(r.Context(), item); err != nil {
		if cleanupErr := h.store.Remove(id); cleanupErr != nil {
			uploadFailure(w, errors.Join(err, cleanupErr))
			return
		}
		resourceError(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	if err := json.NewEncoder(w).Encode(uploadResponse{
		ID:           id,
		OriginalName: name,
		ContentType:  contentType,
		Size:         header.Size,
	}); err != nil {
		log.Printf("write upload response: %v", err)
	}
}

func uploadFailure(w http.ResponseWriter, err error) {
	log.Printf("upload: %v", err)
	http.Error(w, "failed to save file", http.StatusInternalServerError)
}
