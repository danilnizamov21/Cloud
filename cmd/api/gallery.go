package main

import (
	"database/sql"
	"embed"
	"errors"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"strings"
	"time"
	"uuid"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/media"
	"cloud/internal/storage"
)

//go:embed web/*
var web embed.FS

func registerGallery(mux, protected *http.ServeMux, store storage.Store, repo db.Repository, limit int64) {
	assets, err := fs.Sub(web, "web")
	if err != nil {
		panic(err)
	}
	webFiles := http.FileServerFS(assets)
	mux.Handle("GET /{$}", webFiles)
	mux.Handle("GET /{file}", webFiles)
	mux.HandleFunc("GET /admin", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, assets, "admin.html")
	})
	g := gallery{store: store, repo: repo, limit: limit}
	protected.HandleFunc("GET /api/v1/media", g.list)
	protected.HandleFunc("GET /api/v1/media/{id}", g.file)
	protected.HandleFunc("GET /api/v1/media/{id}/preview", g.preview)
}

type gallery struct {
	store storage.Store
	repo  db.Repository
	limit int64
}

type galleryItem struct {
	db.MediaMetadata
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Type           string    `json:"type"`
	Size           int64     `json:"size"`
	FolderID       *string   `json:"folder_id"`
	Visibility     string    `json:"visibility"`
	AllowedUserIDs []string  `json:"allowed_user_ids,omitempty"`
	Created        time.Time `json:"created"`
}

func galleryItemFor(m db.MediaItem, actor string) galleryItem {
	item := galleryItem{
		MediaMetadata: m.Metadata(actor), ID: m.ID, Name: m.OriginalName, Type: m.MediaType, Size: m.SizeBytes,
		Created: m.CreatedAt, FolderID: m.FolderID, Visibility: m.Visibility,
	}
	if m.OwnerID == actor {
		item.AllowedUserIDs = m.AllowedUserIDs
	}
	return item
}

func galleryError(w http.ResponseWriter, err error) {
	if errors.Is(err, sql.ErrNoRows) || errors.Is(err, fs.ErrNotExist) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	log.Printf("gallery: %v", err)
	http.Error(w, "gallery unavailable", http.StatusInternalServerError)
}

func (g gallery) list(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	user := auth.CurrentUser(r.Context())
	policy := media.NewPolicy(g.repo, user.ID, nil)
	trash := inTrash(r)
	items, err := g.repo.ListMedia(r.Context(), trash)
	if err != nil {
		galleryError(w, err)
		return
	}
	out := make([]galleryItem, 0)
	for _, m := range items {
		ok, err := policy.CanViewMedia(r.Context(), m, trash)
		if err != nil {
			galleryError(w, err)
			return
		}
		if ok {
			out = append(out, galleryItemFor(m, user.ID))
		}
	}
	reply(w, http.StatusOK, map[string]any{
		"user_id": user.ID, "role": user.Role, "display_name": user.DisplayName,
		"limit": g.limit, "items": out,
	})
}

func (g gallery) file(w http.ResponseWriter, r *http.Request) {
	g.serveMedia(w, r, false)
}

func (g gallery) preview(w http.ResponseWriter, r *http.Request) {
	g.serveMedia(w, r, true)
}

func (g gallery) open(key string) (io.ReadSeekCloser, error) {
	id, err := uuid.Parse(key)
	if err != nil {
		return nil, err
	}
	return g.store.Open(id)
}

func (g gallery) serveMedia(w http.ResponseWriter, r *http.Request, preview bool) {
	w.Header().Set("Cache-Control", "private, no-store")
	user := auth.CurrentUser(r.Context())
	m, err := g.repo.GetMediaItem(r.Context(), r.PathValue("id"))
	if err != nil {
		galleryError(w, err)
		return
	}
	ok, err := media.NewPolicy(g.repo, user.ID, nil).CanViewMedia(r.Context(), m, inTrash(r))
	if err != nil {
		galleryError(w, err)
		return
	}
	if !ok || (preview && m.MediaType != "image") {
		http.NotFound(w, r)
		return
	}
	// Сохраняем бинарную выдачу для img, video, Range и скачивания.
	w.Header().Add("Vary", "Accept")
	if !preview && !r.URL.Query().Has("download") && r.Header.Get("Range") == "" {
		for _, accept := range strings.Split(r.Header.Get("Accept"), ",") {
			kind, params, _ := mime.ParseMediaType(accept)
			if kind == "application/json" && params["q"] != "0" {
				reply(w, http.StatusOK, galleryItemFor(m, user.ID))
				return
			}
		}
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	var file io.ReadSeekCloser
	if preview && m.ThumbKey != nil {
		file, err = g.open(*m.ThumbKey)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			log.Printf("preview %s: %v", m.ID, err)
		}
	}
	name := ""
	// У миниатюры может быть свой формат. Для неё ServeContent определит MIME по байтам.
	if err != nil || file == nil {
		file, err = g.open(m.StorageKey)
		if err != nil {
			galleryError(w, err)
			return
		}
		name = m.OriginalName
		w.Header().Set("Content-Type", m.MimeType)
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Printf("close media: %v", err)
		}
	}()
	if !preview && r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	}
	http.ServeContent(w, r, name, m.CreatedAt, file)
}
