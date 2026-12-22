package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("JWT_SECRET", strings.Repeat("x", 32))
	t.Setenv("JWT_TTL", "")
	t.Setenv("ALLOW_DEV_USER_HEADER", "")
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/cloud")
	t.Setenv("MAX_UPLOAD_BYTES", "")
	t.Setenv("SQLITE_PATH", "")
	t.Setenv("SEED_DEV_USERS", "")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.port != "8080" || cfg.databaseURL != "postgres://localhost/cloud" || cfg.maxUploadBytes != 100<<20 {
		t.Fatal("expected default port, upload limit and DATABASE_URL from environment")
	}
	if cfg.sqlitePath != "./data/family-cloud.db" || cfg.seedDevUsers {
		t.Fatal("expected default SQLite path with seed disabled")
	}

	t.Setenv("PORT", "9090")
	t.Setenv("MAX_UPLOAD_BYTES", "1024")
	t.Setenv("SQLITE_PATH", "custom.db")
	t.Setenv("SEED_DEV_USERS", "true")
	cfg, err = loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.port != "9090" || cfg.maxUploadBytes != 1024 || cfg.sqlitePath != "custom.db" || !cfg.seedDevUsers {
		t.Error("expected configuration from environment")
	}
	for _, invalid := range []string{"0", "-1", "abc"} {
		t.Setenv("MAX_UPLOAD_BYTES", invalid)
		if _, err := loadConfig(); err == nil {
			t.Errorf("accepted invalid MAX_UPLOAD_BYTES=%q", invalid)
		}
	}
}

func TestHealthz(t *testing.T) {
	handler := newHandler(nil, nil, config{})
	for _, tc := range []struct {
		method string
		want   int
	}{
		{http.MethodGet, http.StatusOK},
		{http.MethodPost, http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(tc.method, "/healthz", nil))
		if rec.Code != tc.want {
			t.Errorf("%s /healthz: got %d, want %d", tc.method, rec.Code, tc.want)
		}
	}
}
