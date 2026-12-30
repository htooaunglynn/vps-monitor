package app

import (
	"io"
	"log/slog"
	"time"
)

func logger(out io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(out, nil)).With("source", "vps-monitor")
}

func logMigration(log *slog.Logger, start time.Time, code string) {
	duration := time.Since(start)
	if code != "" {
		log.Error("migration failed", "event", "db_migrate", "duration", duration, "error_code", code)
		return
	}
	log.Info("migration complete", "event", "db_migrate", "duration", duration)
}
