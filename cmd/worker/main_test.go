package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"
)

func resetConfig(t *testing.T) {
	t.Helper()
	for _, name := range []string{"SQLITE_PATH", "TRASH_RETENTION_DAYS", "TRASH_CLEANUP_INTERVAL", "DRY_RUN"} {
		t.Setenv(name, "")
	}
}

func TestWorkerConfig(t *testing.T) {
	resetConfig(t)
	cfg, err := loadConfig()
	if err != nil || cfg.sqlitePath != "./data/family-cloud.db" || cfg.retention != 30*24*time.Hour || cfg.interval != 24*time.Hour || cfg.dryRun {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	t.Setenv("SQLITE_PATH", "test.db")
	t.Setenv("TRASH_RETENTION_DAYS", "45")
	t.Setenv("TRASH_CLEANUP_INTERVAL", "1h30m")
	t.Setenv("DRY_RUN", "true")
	cfg, err = loadConfig()
	if err != nil || cfg.sqlitePath != "test.db" || cfg.retention != 45*24*time.Hour || cfg.interval != 90*time.Minute || !cfg.dryRun {
		t.Fatalf("custom: %+v %v", cfg, err)
	}
	for name, values := range map[string][]string{
		"TRASH_RETENTION_DAYS":   {"0", "-1", "1.5", "99999999"},
		"TRASH_CLEANUP_INTERVAL": {"0s", "-24h", "bad"},
		"DRY_RUN":                {"typo"},
	} {
		t.Run(name, func(t *testing.T) {
			for _, value := range values {
				t.Setenv(name, value)
				if _, err := loadConfig(); err == nil {
					t.Fatalf("accepted %s=%s", name, value)
				}
			}
		})
	}
}

type logSink struct {
	t      *testing.T
	cancel context.CancelFunc
	runs   int
}

func (s *logSink) Write(data []byte) (int, error) {
	var record map[string]any
	if err := json.Unmarshal(data, &record); err != nil {
		s.t.Fatal(err)
	}
	if record["msg"] == "trash cleanup finished" {
		if record["dry_run"] != true || record["deleted"] != float64(0) ||
			record["skipped"] != float64(0) || record["errors"] != float64(0) {
			s.t.Fatalf("invalid summary: %s", data)
		}
		s.runs++
		if s.runs == 2 {
			s.cancel()
		}
	}
	return len(data), nil
}

func TestWorkerRepeatsAndStops(t *testing.T) {
	resetConfig(t)
	t.Chdir(t.TempDir())
	if err := os.Mkdir("storage", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DRY_RUN", "true")
	t.Setenv("TRASH_CLEANUP_INTERVAL", "10ms")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	sink := &logSink{t: t, cancel: cancel}
	if err := run(ctx, slog.New(slog.NewJSONHandler(sink, nil))); err != nil {
		t.Fatal(err)
	}
	if sink.runs != 2 || ctx.Err() != context.Canceled {
		t.Fatalf("runs=%d, context=%v", sink.runs, ctx.Err())
	}
}
