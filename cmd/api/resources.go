package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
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
	mux.HandleFunc("POST /api/v1/folders", f.create)
	mux.HandleFunc("PATCH /api/v1/folders/{id}", f.rename)
}

func resourceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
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
	out := []db.Folder{}
	for _, f := range all {
		ok, err := policy.CanViewFolder(ctx, f, trash)
		if err != nil {
			resourceError(w, r, err)
			return
		}
		if ok {
			if f.OwnerID != user {
				f.AllowedUserIDs = nil
			}
			out = append(out, f)
		}
	}
	reply(w, http.StatusOK, out)
}

func (h folders) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"`
		sharing
	}
	if !readBody(w, r, &in) {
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
		ParentID: in.ParentID, Name: name, Visibility: in.Visibility,
		AllowedUserIDs: ids, CreatedAt: time.Now().UTC(),
	}
	if err := h.repo.CreateFolder(r.Context(), f); err != nil {
		resourceError(w, r, err)
		return
	}
	reply(w, http.StatusCreated, f)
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
