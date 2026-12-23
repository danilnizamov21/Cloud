package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"cloud/internal/auth"
	"cloud/internal/db"
	"cloud/internal/storage"

	"golang.org/x/crypto/bcrypt"
)

const defaultMaxUploadBytes = 2 << 30

type config struct {
	port               string
	databaseURL        string
	sqlitePath         string
	seedDevUsers       bool
	maxUploadBytes     int64
	tokens             *auth.Tokens
	inviteCode         string
	allowDevUserHeader bool
	devAdminHash       string
}

func loadConfig() (config, error) {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	limit := int64(defaultMaxUploadBytes)
	if raw := os.Getenv("MAX_UPLOAD_BYTES"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n <= 0 || n > math.MaxInt64-multipartOverhead {
			return config{}, errors.New("MAX_UPLOAD_BYTES must be a positive integer")
		}
		limit = n
	}
	sqlitePath := os.Getenv("SQLITE_PATH")
	if sqlitePath == "" {
		sqlitePath = "./data/family-cloud.db"
	}
	var seed bool
	if raw := os.Getenv("SEED_DEV_USERS"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return config{}, errors.New("SEED_DEV_USERS must be a boolean")
		}
		seed = v
	}
	ttl := 24 * time.Hour
	if raw := os.Getenv("JWT_TTL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, errors.New("invalid JWT_TTL duration")
		}
		ttl = d
	}
	dev := os.Getenv("DEV_MODE") == "true"
	secret := os.Getenv("JWT_SECRET")
	if strings.TrimSpace(secret) == "" {
		if !dev {
			return config{}, errors.New("JWT_SECRET is required")
		}
		secret = rand.Text() + rand.Text()
	}
	tokens, err := auth.NewTokens(secret, ttl)
	if err != nil {
		return config{}, err
	}
	var adminHash []byte
	if password := os.Getenv("DEV_ADMIN_PASSWORD"); dev && seed && password != "" {
		if !validPassword(password) {
			return config{}, errors.New("DEV_ADMIN_PASSWORD must be 8-72 bytes")
		}
		adminHash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return config{}, err
		}
	}
	return config{
		tokens:             tokens,
		inviteCode:         os.Getenv("FAMILY_INVITE_CODE"),
		allowDevUserHeader: os.Getenv("ALLOW_DEV_USER_HEADER") == "true",
		port:               port,
		databaseURL:        os.Getenv("DATABASE_URL"),
		maxUploadBytes:     limit,
		sqlitePath:         sqlitePath,
		seedDevUsers:       seed,
		devAdminHash:       string(adminHash),
	}, nil
}

func newHandler(store storage.Store, repo db.Repository, cfg config) http.Handler {
	mux := http.NewServeMux()
	protected := http.NewServeMux()
	guard := auth.Middleware{Tokens: cfg.tokens, Users: repo, AllowDevUserHeader: cfg.allowDevUserHeader}
	mux.Handle("/api/v1/", guard.AuthMiddleware(protected))
	registerAuth(mux, protected, repo, cfg)
	registerGallery(mux, protected, store, repo, cfg.maxUploadBytes)
	registerResources(protected, repo)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	protected.Handle("POST /api/v1/media/upload", uploadHandler{store: store, repo: repo, limit: cfg.maxUploadBytes})
	return http.NewCrossOriginProtection().Handler(mux)
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) (err error) {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	conn, err := db.Open(ctx, cfg.sqlitePath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	if cfg.seedDevUsers {
		if err := db.SeedDevUsers(ctx, conn); err != nil {
			return err
		}
		if cfg.devAdminHash != "" {
			if err := db.InitDevAdminPassword(ctx, conn, cfg.devAdminHash); err != nil {
				return err
			}
		}
	}
	store, err := storage.NewLocal("./storage")
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(os.Getenv("LISTEN_HOST"), cfg.port)
	log.Printf("Family Cloud http://localhost:%s", cfg.port)
	return http.ListenAndServe(addr, newHandler(store, db.NewRepository(conn), cfg))
}
