package main

import (
	"log"
	"net/http"
	"os"
)

type config struct {
	port        string
	databaseURL string
}

func loadConfig() config {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return config{port: port, databaseURL: os.Getenv("DATABASE_URL")}
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return mux
}

func main() {
	cfg := loadConfig()
	if err := http.ListenAndServe(":"+cfg.port, newHandler()); err != nil {
		log.Fatalf("HTTP server: %v", err)
	}
}
