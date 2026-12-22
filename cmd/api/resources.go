package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"cloud/internal/auth"
	"cloud/internal/db"
)

func registerResources(mux *http.ServeMux, repo db.Repository) {
	if repo == nil {
		return
	}
	mux.HandleFunc("DELETE /api/v1/media/{id}", trash(repo.TrashMedia))
	mux.HandleFunc("DELETE /api/v1/folders/{id}", trash(repo.TrashFolder))
}

func trash(move func(context.Context, string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := move(r.Context(), r.PathValue("id"), auth.CurrentUser(r.Context()).ID)
		switch {
		case errors.Is(err, db.ErrNotOwner):
			http.Error(w, "owner required", http.StatusForbidden)
		case errors.Is(err, sql.ErrNoRows):
			http.NotFound(w, r)
		case err != nil:
			fail(w, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}
}
