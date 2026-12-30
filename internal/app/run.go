package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"vps-monitor/internal/alerts"
	"vps-monitor/internal/config"
	"vps-monitor/internal/database"
	"vps-monitor/internal/ingestion"
	"vps-monitor/internal/notifications"
)

func Run(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	log := logger(diagnostics)
	if len(args) == 4 && args[0] == "db" && args[1] == "migrate" {
		args = args[1:]
	}
	if len(args) != 3 || args[1] != "-config" {
		log.Error("expected serve, migrate, mock-dispatch, status or cleanup followed by -config PATH")
		return 2
	}
	cmd := args[0]
	switch cmd {
	case "serve", "migrate", "status", "cleanup", "mock-dispatch":
	default:
		log.Error("unknown command")
		return 2
	}
	start := time.Now()
	cfg, err := config.Load(args[2])
	if err != nil {
		log.Error("configuration rejected", "event", cmd, "error_code", "invalid_config")
		return 1
	}
	var scope ingestion.Scope
	if cmd == "serve" {
		if cfg.CheckIngestion() != nil {
			log.Error("ingestion configuration rejected")
			return 1
		}
		token, err := readToken(cfg.SystemTokenFile)
		if err != nil {
			log.Error("system credential unavailable")
			return 1
		}
		scope = ingestion.Scope{ServerID: cfg.ServerID, UID: *cfg.SystemUID, Token: token}
	}
	op, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if cmd == "mock-dispatch" && cfg.IncidentDestination != notifications.Incidents {
		log.Error("mock-dispatch requires the mock-incidents alias")
		return 2
	}
	if cmd == "status" || cmd == "cleanup" || cmd == "mock-dispatch" {
		db, err := database.Existing(op, cfg.DatabasePath, cmd == "status")
		if err != nil {
			log.Error("database unavailable")
			return 1
		}
		defer db.Close()
		if cmd == "mock-dispatch" {
			log.Info("local mock delivery enabled", "event", cmd)
			if err := notifications.RunMock(ctx, db, cfg.ServerID); err != nil && ctx.Err() == nil {
				log.Error("mock worker stopped", "event", cmd, "error_code", "queue_error")
				return 1
			}
			return 0
		}
		if cmd == "cleanup" {
			if err := database.Cleanup(op, db, time.Now()); err != nil {
				log.Error("cleanup failed")
				return 1
			}
			log.Info("cleanup batch complete")
			return 0
		}
		status, err := database.LocalStatus(op, db, cfg.ServerID, time.Now())
		if err != nil || json.NewEncoder(out).Encode(status) != nil {
			log.Error("status unavailable")
			return 1
		}
		return 0
	}
	db, err := database.Open(op, cfg.DatabasePath)
	if err != nil {
		logMigration(log, start, "database_unavailable")
		return 1
	}
	defer db.Close()
	logMigration(log, start, "")
	if cmd == "migrate" {
		return 0
	}
	store := database.Store{DB: db, Destination: cfg.IncidentDestination, Thresholds: alerts.DiskThresholds{
		Recovery: cfg.DiskRecovery, Warning: cfg.DiskWarning, Critical: cfg.DiskCritical}}
	server, listener, err := ingestion.Listen(cfg.SocketPath, scope, store.Save, time.Now)
	if err != nil {
		log.Error("ingestion listener unavailable")
		return 1
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	log.Info("ingestion ready", "event", "serve")
	select {
	case <-ctx.Done():
		stop, release := context.WithTimeout(context.Background(), 5*time.Second)
		defer release()
		if err := server.Shutdown(stop); err != nil {
			server.Close()
			log.Error("shutdown failed")
			return 1
		}
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("ingestion stopped")
			return 1
		}
	}
	return 0
}

func readToken(path string) (string, error) {
	invalid := errors.New("invalid token file")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0037 != 0 || info.Size() > 257 {
		return "", invalid
	}
	data, err := os.ReadFile(path)
	token := strings.TrimSuffix(string(data), "\n")
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9._~-]{32,256}$`).MatchString(token) {
		return "", invalid
	}
	return token, nil
}
