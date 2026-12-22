package auth

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"cloud/internal/db"
)

const CookieName = "family_cloud_access"

type userKey struct{}

func CurrentUser(ctx context.Context) db.User {
	u, _ := ctx.Value(userKey{}).(db.User)
	return u
}

type Middleware struct {
	Tokens             *Tokens
	Users              db.Repository
	AllowDevUserHeader bool
}

func (m Middleware) identity(r *http.Request) (string, string) {
	var raw string
	switch {
	case r.Header.Get("Authorization") != "":
		fields := strings.Fields(r.Header.Get("Authorization"))
		if len(fields) != 2 || !strings.EqualFold(fields[0], "Bearer") {
			return "", ""
		}
		raw = fields[1]
	default:
		// Браузер передаёт JWT в HttpOnly cookie и для тегов img/video.
		c, err := r.Cookie(CookieName)
		if err != nil {
			if m.AllowDevUserHeader {
				return strings.TrimSpace(r.Header.Get("X-User-Id")), ""
			}
			return "", ""
		}
		raw = c.Value
	}
	claims, err := m.Tokens.Parse(raw)
	if err != nil {
		return "", ""
	}
	return claims.Subject, claims.Role
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

func (m Middleware) AuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		id, role := m.identity(r)
		if id == "" {
			unauthorized(w)
			return
		}
		u, err := m.Users.GetUser(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			unauthorized(w)
			return
		}
		if err != nil {
			log.Printf("auth user: %v", err)
			http.Error(w, "user unavailable", http.StatusInternalServerError)
			return
		}
		// Удалённая учётная запись или смена роли аннулируют прежний токен.
		if role != "" && role != u.Role {
			unauthorized(w)
			return
		}
		u.PasswordHash = ""
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey{}, u)))
	})
}

func RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := CurrentUser(r.Context())
			if u.ID == "" {
				unauthorized(w)
				return
			}
			if !slices.Contains(roles, u.Role) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
