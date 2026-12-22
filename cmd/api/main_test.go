package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("DATABASE_URL", "postgres://localhost/cloud")
	t.Setenv("MAX_UPLOAD_BYTES", "")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.port != "8080" || cfg.databaseURL != "postgres://localhost/cloud" || cfg.maxUploadBytes != 100<<20 {
		t.Fatal("expected default port, upload limit and DATABASE_URL from environment")
	}

	t.Setenv("PORT", "9090")
	t.Setenv("MAX_UPLOAD_BYTES", "1024")
	cfg, err = loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.port != "9090" || cfg.maxUploadBytes != 1024 {
		t.Error("expected port and upload limit from environment")
	}
	for _, invalid := range []string{"0", "-1", "abc"} {
		t.Setenv("MAX_UPLOAD_BYTES", invalid)
		if _, err := loadConfig(); err == nil {
			t.Errorf("accepted invalid MAX_UPLOAD_BYTES=%q", invalid)
		}
	}
}

func TestHealthz(t *testing.T) {
	handler := newHandler(nil, defaultMaxUploadBytes)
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
