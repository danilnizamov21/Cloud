package main

import (
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"

	"cloud/internal/storage"
)

const defaultMaxUploadBytes = 100 << 20

type config struct {
	port           string
	databaseURL    string
	maxUploadBytes int64
}

func loadConfig() (config, error) {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	limit := int64(defaultMaxUploadBytes)
	if raw := os.Getenv("MAX_UPLOAD_BYTES"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 {
			return config{}, errors.New("MAX_UPLOAD_BYTES must be a positive integer")
		}
		limit = n
	}
	return config{port: port, databaseURL: os.Getenv("DATABASE_URL"), maxUploadBytes: limit}, nil
}

func newHandler(store storage.Store, maxUploadBytes int64) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("POST /api/v1/media/upload", uploadHandler{store: store, limit: maxUploadBytes})
	return mux
}

func main() {
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}
	store, err := storage.NewLocal("./storage")
	if err != nil {
		log.Fatalf("init storage: %v", err)
	}
	if err := http.ListenAndServe(":"+cfg.port, newHandler(store, cfg.maxUploadBytes)); err != nil {
		log.Fatalf("HTTP server: %v", err)
	}
}
