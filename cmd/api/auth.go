package main

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"uuid"

	"cloud/internal/auth"
	"cloud/internal/db"

	"golang.org/x/crypto/bcrypt"
)

type accounts struct {
	repo   db.Repository
	tokens *auth.Tokens
	invite string
}

type credentials struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
	InviteCode  string `json:"invite_code"`
}

func registerAuth(public, protected *http.ServeMux, repo db.Repository, cfg config) {
	a := accounts{repo, cfg.tokens, cfg.inviteCode}
	public.HandleFunc("POST /api/v1/auth/register", a.register)
	public.HandleFunc("POST /api/v1/auth/login", a.login)
	public.HandleFunc("POST /api/v1/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		sessionCookie(w, r, "", -1)
		w.WriteHeader(http.StatusNoContent)
	})
	protected.HandleFunc("GET /api/v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		reply(w, http.StatusOK, auth.CurrentUser(r.Context()))
	})
	protected.HandleFunc("GET /api/v1/users", a.directory)
	admin := auth.RequireRole(db.RoleAdmin)
	protected.Handle("GET /api/v1/admin/users", admin(http.HandlerFunc(a.users)))
	protected.Handle("POST /api/v1/admin/users", admin(http.HandlerFunc(a.createUser)))
}

func reply(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(data); err != nil {
		log.Printf("write response: %v", err)
	}
}

func fail(w http.ResponseWriter, err error) {
	log.Printf("API operation: %v", err)
	http.Error(w, "internal server error", http.StatusInternalServerError)
}

func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return false
	}
	return true
}

func validPassword(password string) bool {
	return len(password) >= 8 && len(password) <= 72
}

func (a accounts) register(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readBody(w, r, &c) {
		return
	}
	if a.invite != "" && subtle.ConstantTimeCompare([]byte(c.InviteCode), []byte(a.invite)) != 1 {
		http.Error(w, "invalid invite code", http.StatusForbidden)
		return
	}
	a.saveUser(w, r, c, "")
}

func (a accounts) createUser(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Email       string `json:"email"`
		Password    string `json:"password"`
		DisplayName string `json:"display_name"`
		Role        string `json:"role"`
	}
	if !readBody(w, r, &input) {
		return
	}
	if input.Role != db.RoleUser && input.Role != db.RoleAdmin {
		http.Error(w, "invalid role", http.StatusBadRequest)
		return
	}
	a.saveUser(w, r, credentials{Email: input.Email, Password: input.Password, DisplayName: input.DisplayName}, input.Role)
}

// Только обработчик администратора передаёт явную роль.
func (a accounts) saveUser(w http.ResponseWriter, r *http.Request, c credentials, role string) {
	c.Email = strings.TrimSpace(c.Email)
	c.DisplayName = strings.TrimSpace(c.DisplayName)
	addr, err := mail.ParseAddress(c.Email)
	if err != nil || addr.Address != c.Email || c.DisplayName == "" || !validPassword(c.Password) {
		http.Error(w, "invalid email, display name or password (8-72 bytes)", http.StatusBadRequest)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(c.Password), bcrypt.DefaultCost)
	if err != nil {
		fail(w, err)
		return
	}
	u := db.User{
		ID: uuid.NewV4().String(), Role: role, Email: strings.ToLower(c.Email), DisplayName: c.DisplayName,
		PasswordHash: string(hash), CreatedAt: time.Now().UTC(),
	}
	if role == "" {
		u, err = a.repo.RegisterUser(r.Context(), u)
	} else {
		err = a.repo.CreateUser(r.Context(), u)
	}
	if errors.Is(err, db.ErrEmailTaken) {
		http.Error(w, "email already registered", http.StatusConflict)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if role != "" {
		reply(w, http.StatusCreated, u)
		return
	}
	a.session(w, r, u, http.StatusCreated)
}

func (a accounts) login(w http.ResponseWriter, r *http.Request) {
	var c credentials
	if !readBody(w, r, &c) {
		return
	}
	u, err := a.repo.GetUserByEmail(r.Context(), strings.TrimSpace(c.Email))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		fail(w, err)
		return
	}
	if err != nil || len(c.Password) > 72 || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(c.Password)) != nil {
		http.Error(w, "invalid email or password", http.StatusUnauthorized)
		return
	}
	a.session(w, r, u, http.StatusOK)
}

func sessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: auth.CookieName, Value: value, Path: "/api/v1/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
}

func (a accounts) session(w http.ResponseWriter, r *http.Request, u db.User, status int) {
	token, err := a.tokens.Issue(u.ID, u.Role)
	if err != nil {
		fail(w, err)
		return
	}
	if r.Header.Get("X-Family-Cloud") == "web" {
		sessionCookie(w, r, token, 0)
	}
	reply(w, status, map[string]any{"access_token": token, "user": u})
}

func (a accounts) directory(w http.ResponseWriter, r *http.Request) {
	users, err := a.repo.ListUsers(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	out := make([]db.Author, len(users))
	for i, u := range users {
		out[i] = db.Author{ID: u.ID, DisplayName: u.DisplayName}
	}
	reply(w, http.StatusOK, out)
}

func (a accounts) users(w http.ResponseWriter, r *http.Request) {
	users, err := a.repo.ListUsers(r.Context())
	if err != nil {
		fail(w, err)
		return
	}
	reply(w, http.StatusOK, users)
}
