package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"uuid"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/media"
)

func registerResources(mux *http.ServeMux, repo db.Repository) {
	if repo == nil {
		return
	}
	mux.HandleFunc("DELETE /api/v1/media/{id}", changeTrash(repo.TrashMedia))
	mux.HandleFunc("POST /api/v1/media/{id}/restore", changeTrash(repo.RestoreMedia))
	mux.HandleFunc("DELETE /api/v1/folders/{id}", changeTrash(repo.TrashFolder))
	mux.HandleFunc("POST /api/v1/folders/{id}/restore", changeTrash(repo.RestoreFolder))
	mux.HandleFunc("PATCH /api/v1/media/{id}/visibility", changeVisibility(repo.SetMediaVisibility))
	mux.HandleFunc("PATCH /api/v1/folders/{id}/visibility", changeVisibility(repo.SetFolderVisibility))
	f := folders{repo}
	mux.HandleFunc("GET /api/v1/folders", f.list)
	mux.HandleFunc("GET /api/v1/folders/{id}", f.get)
	mux.HandleFunc("GET /api/v1/folders/{id}/media", f.media)
	mux.HandleFunc("PATCH /api/v1/folders/{id}/upload-policy", f.setUploadPolicy)
	mux.HandleFunc("POST /api/v1/folders", f.create)
	mux.HandleFunc("PATCH /api/v1/folders/{id}", f.rename)
}

func resourceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, db.ErrParentAccess):
		http.Error(w, "uploader cannot view parent folder", http.StatusBadRequest)
	case errors.Is(err, db.ErrInvalidUploadPolicy):
		http.Error(w, "invalid upload_policy", http.StatusBadRequest)
	case errors.Is(err, db.ErrForeignContent):
		http.Error(w, "folder contains files or folders owned by other users", http.StatusConflict)
	case errors.Is(err, db.ErrUnsupportedMedia):
		http.Error(w, "unsupported media format", http.StatusUnsupportedMediaType)
	case errors.Is(err, db.ErrNotOwner):
		http.Error(w, "owner required", http.StatusForbidden)
	case errors.Is(err, sql.ErrNoRows):
		http.NotFound(w, r)
	case errors.Is(err, db.ErrTrashState):
		http.Error(w, "invalid trash state", http.StatusConflict)
	case errors.Is(err, db.ErrInvalidAccess):
		http.Error(w, "invalid visibility or user id", http.StatusBadRequest)
	default:
		fail(w, err)
	}
}

func changed(w http.ResponseWriter, r *http.Request, err error) {
	if err != nil {
		resourceError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func changeTrash(move func(context.Context, string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		changed(w, r, move(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID))
	}
}

type sharing struct {
	Visibility     string   `json:"visibility"`
	AllowedUserIDs []string `json:"allowed_user_ids"`
}

func changeVisibility(set func(context.Context, string, string, string, []string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in sharing
		if !readBody(w, r, &in) {
			return
		}
		changed(w, r, set(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID, in.Visibility, in.AllowedUserIDs))
	}
}

func inTrash(r *http.Request) bool {
	value := r.URL.Query().Get("trash")
	return value == "1" || value == "true"
}

type folders struct{ repo db.Repository }

type folderResponse struct {
	db.Folder
	CanUpload bool `json:"can_upload"`
}

func folderFor(f db.Folder, actor string) folderResponse {
	canUpload := f.CanUpload(actor)
	if actor != f.OwnerID {
		f.AllowedUserIDs = nil
		f.UploadUserIDs = nil
	}
	return folderResponse{f, canUpload}
}

func (h folders) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user := auth.CurrentUser(ctx).ID
	trash := inTrash(r)
	all, err := h.repo.ListFolders(ctx, trash)
	if err != nil {
		resourceError(w, r, err)
		return
	}
	policy := media.NewPolicy(h.repo, user, all)
	out := []folderResponse{}
	for _, f := range all {
		ok, err := policy.CanViewFolder(ctx, f, trash)
		if err != nil {
			resourceError(w, r, err)
			return
		}
		if ok {
			out = append(out, folderFor(f, user))
		}
	}
	reply(w, http.StatusOK, out)
}

func (h folders) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name          string   `json:"name"`
		ParentID      *string  `json:"parent_id"`
		UploadPolicy  string   `json:"upload_policy"`
		UploadUserIDs []string `json:"upload_user_ids"`
		sharing
	}
	in.UploadPolicy = db.UploadOwner
	if !readBody(w, r, &in) {
		return
	}
	if !db.ValidUploadPolicy(in.UploadPolicy) {
		resourceError(w, r, db.ErrInvalidUploadPolicy)
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	if in.Visibility == "" {
		in.Visibility = db.VisibilityAll
	}
	ids, err := db.NormalizeAccess(in.Visibility, in.AllowedUserIDs)
	if err != nil {
		resourceError(w, r, err)
		return
	}
	f := db.Folder{
		ID: uuid.NewV4().String(), OwnerID: auth.CurrentUser(r.Context()).ID,
		ParentID: in.ParentID, Name: name, Visibility: in.Visibility, UploadPolicy: in.UploadPolicy,
		AllowedUserIDs: ids, UploadUserIDs: in.UploadUserIDs, CreatedAt: time.Now().UTC(),
	}
	if err := h.repo.CreateFolder(r.Context(), f); err != nil {
		resourceError(w, r, err)
		return
	}
	f, err = h.repo.GetFolder(r.Context(), f.ID)
	if err != nil {
		resourceError(w, r, err)
		return
	}
	reply(w, http.StatusCreated, folderFor(f, f.OwnerID))
}

func (h folders) rename(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readBody(w, r, &in) {
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	changed(w, r, h.repo.RenameFolder(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID, name))
}

func (h folders) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	actor := auth.CurrentUser(ctx).ID
	f, err := h.repo.GetFolder(ctx, r.PathValue("id"))
	if err != nil {
		resourceError(w, r, err)
		return
	}
	ok, err := media.NewPolicy(h.repo, actor, nil).CanViewFolder(ctx, f, inTrash(r))
	if err != nil {
		resourceError(w, r, err)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	reply(w, http.StatusOK, folderFor(f, actor))
}

func (h folders) setUploadPolicy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		UploadPolicy  string   `json:"upload_policy"`
		UploadUserIDs []string `json:"upload_user_ids"`
	}
	if !readBody(w, r, &in) {
		return
	}
	changed(w, r, h.repo.SetUploadPolicy(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID, in.UploadPolicy, in.UploadUserIDs))
}

func (h folders) media(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, offset := 50, 0
	var err error
	if q.Has("limit") {
		limit, err = strconv.Atoi(q.Get("limit"))
	}
	if err == nil && q.Has("offset") {
		offset, err = strconv.Atoi(q.Get("offset"))
	}
	if err != nil || limit < 1 || limit > 100 || offset < 0 {
		http.Error(w, "invalid limit or offset", http.StatusBadRequest)
		return
	}
	items, err := h.repo.ListFolderMedia(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID, limit+1, offset)
	if err != nil {
		resourceError(w, r, err)
		return
	}
	more := len(items) > limit
	if more {
		items = items[:limit]
	}
	reply(w, http.StatusOK, map[string]any{"items": items, "limit": limit, "offset": offset, "has_more": more})
}
