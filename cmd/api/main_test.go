package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/cloud")
	cfg := loadConfig()
	if cfg.port != "8080" || cfg.databaseURL != "postgres://localhost/cloud" {
		t.Fatal("expected default port and DATABASE_URL from environment")
	}

	t.Setenv("PORT", "9090")
	if got := loadConfig().port; got != "9090" {
		t.Errorf("port = %q, want 9090", got)
	}
}

func TestHealthz(t *testing.T) {
	handler := newHandler()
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
