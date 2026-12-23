package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/storage"

	"golang.org/x/crypto/bcrypt"
)

func devConfig(t *testing.T, limit int64) config {
	t.Helper()
	tokens, err := auth.NewTokens(rand.Text()+rand.Text(), time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return config{maxUploadBytes: limit, tokens: tokens, allowDevUserHeader: true}
}

func TestSecretAndTTL(t *testing.T) {
	t.Setenv("DEV_MODE", "")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("JWT_TTL", "")
	t.Setenv("SEED_DEV_USERS", "true")
	t.Setenv("ALLOW_DEV_USER_HEADER", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("missing secret accepted")
	}
	t.Setenv("DEV_MODE", "true")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.allowDevUserHeader {
		t.Fatal("dev header enabled implicitly")
	}
	raw, err := cfg.tokens.Issue("u", db.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cfg.tokens.Parse(raw)
	if err != nil || c.ExpiresAt.Sub(c.IssuedAt.Time) != 24*time.Hour {
		t.Fatal("unexpected default TTL")
	}
	for _, bad := range []string{"0s", "-1h", "invalid"} {
		t.Setenv("JWT_TTL", bad)
		if _, err := loadConfig(); err == nil {
			t.Fatalf("accepted TTL %s", bad)
		}
	}
}

func TestAuthAPI(t *testing.T) {
	ctx := t.Context()
	conn, err := db.Open(ctx, filepath.Join(t.TempDir(), "auth.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	repo := db.NewRepository(conn)
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg := devConfig(t, defaultMaxUploadBytes)
	cfg.allowDevUserHeader = false
	cfg.inviteCode = "family"
	handler := newHandler(store, repo, cfg)
	request := func(method, path, body, token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-User-Id", "u-1")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: got %d want %d", method, path, rec.Code, want)
		}
		if strings.Contains(rec.Body.String(), "password") && rec.Code < 300 || strings.Contains(rec.Body.String(), "test-secret") || strings.Contains(rec.Body.String(), "$2a$") {
			t.Fatalf("password data in %s response", path)
		}
		return rec
	}
	type session struct {
		Token string  `json:"access_token"`
		User  db.User `json:"user"`
	}
	login := func(email, role string) session {
		t.Helper()
		rec := request("POST", "auth/login", `{"email":"`+email+`","password":"test-secret"}`, "", 200)
		var s session
		if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
			t.Fatal(err)
		}
		if s.User.ID == "" || s.User.Email != email || s.Token == "" || s.User.Role != role || s.User.DisplayName == "" {
			t.Fatal("bad profile")
		}
		return s
	}
	const first = `{"email":"First@example.test","password":"test-secret","display_name":"First","invite_code":"family"}`
	const second = `{"email":"second@example.test","password":"test-secret","display_name":"Second","invite_code":"family"}`
	request("POST", "auth/register", strings.Replace(first, "family", "wrong", 1), "", 403)
	request("POST", "auth/register", first, "", 201)
	request("POST", "auth/register", strings.Replace(first, "First@", "first@", 1), "", 409)
	request("POST", "auth/register", strings.Replace(second, "{", `{"role":"admin",`, 1), "", 400)
	request("POST", "auth/register", second, "", 201)
	request("POST", "auth/login", `{"email":"first@example.test","password":"wrong"}`, "", 401)
	request("POST", "auth/login", `{"email":"nobody@example.test","password":"wrong"}`, "", 401)
	admin := login("first@example.test", db.RoleAdmin)
	member := login("second@example.test", db.RoleUser)
	u, err := repo.GetUser(ctx, member.User.ID)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("test-secret")) != nil {
		t.Fatal("password not hashed with bcrypt")
	}
	for _, path := range []string{"auth/me", "admin/users", "media", "media/item", "folders", "folders/item"} {
		request("GET", path, "", "", 401)
	}
	request("POST", "media/upload", "", "", 401)
	request("GET", "auth/me", "", "invalid", 401)
	rec := request("GET", "auth/me", "", member.Token, 200)
	var me db.User
	if err := json.Unmarshal(rec.Body.Bytes(), &me); err != nil || me.ID != member.User.ID || me.Role != db.RoleUser {
		t.Fatal("bad /me")
	}
	request("GET", "admin/users", "", member.Token, 403)
	rec = request("GET", "admin/users", "", admin.Token, 200)
	var users []db.User
	if err := json.Unmarshal(rec.Body.Bytes(), &users); err != nil || len(users) != 2 {
		t.Fatal("admin list failed")
	}

	req := uploadRequest(t, "file", "file.png", []byte("\x89PNG\r\n\x1a\n"))
	req.Header.Set("X-User-Id", admin.User.ID)
	req.Header.Set("Authorization", "Bearer "+member.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var uploaded uploadResponse
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &uploaded) != nil {
		t.Fatalf("upload: %d", rec.Code)
	}
	id := uploaded.ID.String()
	item, err := repo.GetMediaItem(ctx, id)
	if err != nil || item.OwnerID != member.User.ID {
		t.Fatal("upload owner mismatch")
	}
	folder := db.Folder{ID: "folder", OwnerID: member.User.ID, Name: "Private", CreatedAt: time.Now().UTC()}
	if err := repo.CreateFolder(ctx, folder); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetFolderPermissions(ctx, folder.ID, admin.User.ID, nil); !errors.Is(err, db.ErrNotOwner) {
		t.Fatal("unauthorized folder change")
	}
	if err := repo.SetMediaPermissions(ctx, id, admin.User.ID, nil); !errors.Is(err, db.ErrNotOwner) {
		t.Fatal("unauthorized media change")
	}
	for _, path := range []string{"media/" + id, "folders/folder"} {
		request("DELETE", path, "", admin.Token, 403)
		request("DELETE", path, "", member.Token, 204)
	}
	item, err = repo.GetMediaItem(ctx, id)
	if err != nil || item.DeletedAt == nil {
		t.Fatal("expected soft delete")
	}
	folder, err = repo.GetFolder(ctx, folder.ID)
	if err != nil || folder.DeletedAt == nil {
		t.Fatal("expected folder in trash")
	}
	request("GET", "media/"+id, "", admin.Token, 404)
	if _, err := conn.ExecContext(ctx, "UPDATE users SET role='user' WHERE id=?", admin.User.ID); err != nil {
		t.Fatal(err)
	}
	request("GET", "admin/users", "", admin.Token, 401)
}

type failingRepo struct{ db.Repository }

func (f failingRepo) CreateUpload(_ context.Context, _ db.MediaItem, _ string) error {
	return sql.ErrConnDone
}

func TestUploadRollbackAfterLogin(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(store, failingRepo{uploadRepository(t)}, devConfig(t, defaultMaxUploadBytes))
	req := uploadRequest(t, "file", "file.png", []byte("\x89PNG\r\n\x1a\n"))
	req.Header.Set("X-User-Id", "u-1")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	entries, err := os.ReadDir(dir)
	if rec.Code != 500 || err != nil || len(entries) != 0 {
		t.Fatalf("rollback: %d, %v, %v", rec.Code, entries, err)
	}
}

func TestDevAdminAndHeader(t *testing.T) {
	t.Setenv("DEV_MODE", "true")
	t.Setenv("JWT_SECRET", "")
	t.Setenv("JWT_TTL", "1h")
	t.Setenv("DEV_ADMIN_PASSWORD", "dev-password")
	t.Setenv("SEED_DEV_USERS", "true")
	t.Setenv("ALLOW_DEV_USER_HEADER", "false")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "dev.db"))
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
	if err := db.InitDevAdminPassword(t.Context(), conn, cfg.devAdminHash); err != nil {
		t.Fatal(err)
	}
	if err := db.InitDevAdminPassword(t.Context(), conn, "replacement"); err != nil {
		t.Fatal(err)
	}
	h := newHandler(nil, db.NewRepository(conn), cfg)
	req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(`{"email":"u-1@example.test","password":"dev-password"}`))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatal("seed admin login failed")
	}
	for _, tc := range []struct {
		enable bool
		bearer string
		want   int
	}{
		{false, "", 401},
		{true, "Bearer invalid", 401},
		{true, "", 200},
	} {
		cfg.allowDevUserHeader = tc.enable
		h = newHandler(nil, db.NewRepository(conn), cfg)
		req = httptest.NewRequest("GET", "/api/v1/admin/users", nil)
		req.Header.Set("X-User-Id", "u-1")
		if tc.bearer != "" {
			req.Header.Set("Authorization", tc.bearer)
		}
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Fatalf("dev header=%t bearer=%q got %d", tc.enable, tc.bearer, rec.Code)
		}
	}
}
