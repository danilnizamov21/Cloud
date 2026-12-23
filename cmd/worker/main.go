package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"cloud/internal/db"
	"cloud/internal/storage"
	"cloud/internal/trash"
)

type config struct {
	sqlitePath          string
	retention, interval time.Duration
	dryRun              bool
}

func loadConfig() (config, error) {
	const day = 24 * time.Hour
	cfg := config{sqlitePath: os.Getenv("SQLITE_PATH"), retention: trash.DefaultRetentionDays * day, interval: day}
	if cfg.sqlitePath == "" {
		cfg.sqlitePath = "./data/family-cloud.db"
	}
	if raw := os.Getenv("TRASH_RETENTION_DAYS"); raw != "" {
		days, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || days <= 0 || days > math.MaxInt64/int64(day) {
			return cfg, errors.New("TRASH_RETENTION_DAYS must be a positive number of days within duration range")
		}
		cfg.retention = time.Duration(days) * day
	}
	if raw := os.Getenv("TRASH_CLEANUP_INTERVAL"); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return cfg, errors.New("TRASH_CLEANUP_INTERVAL must be a positive duration")
		}
		cfg.interval = d
	}
	if raw := os.Getenv("DRY_RUN"); raw != "" {
		dry, err := strconv.ParseBool(raw)
		if err != nil {
			return cfg, errors.New("DRY_RUN must be a boolean")
		}
		cfg.dryRun = dry
	}
	return cfg, nil
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("worker failed", "error", err)
		os.Exit(1)
	}
	log.Info("worker stopped")
}

func run(ctx context.Context, log *slog.Logger) (err error) {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	// Отсутствие каталога (например, не подключён том) нельзя принимать за
	// отсутствие каждого отдельного файла в корзине.
	const dir = "./storage"
	if _, err := os.Stat(dir); err != nil {
		return fmt.Errorf("storage unavailable: %w", err)
	}
	store, err := storage.NewLocal(dir)
	if err != nil {
		return err
	}
	conn, err := db.Open(ctx, cfg.sqlitePath)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, conn.Close()) }()
	cleaner := trash.Cleaner{DB: conn, Store: store, Retention: cfg.retention, DryRun: cfg.dryRun, Log: log}
	log.Info("worker started", "database", cfg.sqlitePath, "retention", cfg.retention.String(), "interval", cfg.interval.String(), "dry_run", cfg.dryRun)
	ticker := time.NewTicker(cfg.interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if _, err := os.Stat(dir); err != nil {
			log.Error("storage unavailable, skipping cleanup", "error", err)
		} else {
			// Run логирует ошибки. Следующий проход повторит незавершённые удаления.
			if _, err := cleaner.Run(ctx, time.Now().UTC()); errors.Is(err, context.Canceled) {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}
