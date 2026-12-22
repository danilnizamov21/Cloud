package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"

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
	g := gallery{store: store, repo: repo, limit: limit}
	protected.HandleFunc("GET /api/v1/media", g.list)
	protected.HandleFunc("GET /api/v1/media/{id}", g.file)
}

type gallery struct {
	access media.Policy
	store  storage.Store
	repo   db.Repository
	limit  int64
}

type galleryItem struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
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
	items, err := g.repo.ListActiveMedia(r.Context())
	if err != nil {
		galleryError(w, err)
		return
	}
	out := make([]galleryItem, 0)
	for _, m := range items {
		ok, err := g.access.CanViewInFolder(r.Context(), g.repo, user.ID, m)
		if err != nil {
			galleryError(w, err)
			return
		}
		if ok {
			out = append(out, galleryItem{m.ID, m.OriginalName, m.MediaType, m.SizeBytes, m.CreatedAt})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"display_name": user.DisplayName, "limit": g.limit, "items": out,
	}); err != nil {
		log.Printf("write gallery: %v", err)
	}
}

func (g gallery) file(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	user := auth.CurrentUser(r.Context())
	m, err := g.repo.GetMediaItem(r.Context(), r.PathValue("id"))
	if err != nil {
		galleryError(w, err)
		return
	}
	ok, err := g.access.CanViewInFolder(r.Context(), g.repo, user.ID, m)
	if err != nil {
		galleryError(w, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	key, err := uuid.Parse(m.StorageKey)
	if err != nil {
		galleryError(w, err)
		return
	}
	file, err := g.store.Open(key)
	if err != nil {
		galleryError(w, err)
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			log.Printf("close media: %v", err)
		}
	}()
	w.Header().Set("Content-Type", m.MimeType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": m.OriginalName}))
	}
	http.ServeContent(w, r, m.OriginalName, m.CreatedAt, file)
}
