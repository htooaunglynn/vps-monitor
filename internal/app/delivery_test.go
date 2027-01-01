package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/history"
)

func TestDeliveryCommands(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "monitor.sqlite")
	cfg := filepath.Join(dir, "config.toml")
	data, err := os.ReadFile("../../deploy/config.example.toml")
	if err != nil {
		t.Fatal(err)
	}
	settings := strings.NewReplacer("/var/lib/vps-monitor/monitor.sqlite", path, "/etc/vps-monitor", dir, "arch-dev", "fixture").Replace(string(data))
	if !strings.Contains(settings, path) {
		t.Fatal("test requires a temporary database")
	}
	if err = os.WriteFile(cfg, []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, err := history.OpenSystem(ctx, path, "fixture", history.DiskPolicy{Mount: "/", Warning: 85, Critical: 95, Recovery: 80}, now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	run := func(args ...string) string {
		t.Helper()
		var out bytes.Buffer
		if err := deliveryCommand(ctx, append(args, "--config", cfg), &out, now); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	if run("report") != run("report") {
		t.Fatal("report keys differ")
	}
	d, err := s.Claim(ctx, now)
	if err != nil || d == nil {
		t.Fatal("report missing")
	}
	if err = s.Finish(ctx, *d, now, "http_403", time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	status := run("slack", "status")
	if !strings.Contains(status, "http_403") || !strings.Contains(status, d.Key) || strings.Contains(status, "No samples") || !strings.Contains(status, `"enabled":false`) {
		t.Fatal("incorrect delivery status")
	}
	run("slack", "retry-failed", d.Key)
	if !strings.Contains(run("slack", "status"), `"pending":1`) {
		t.Fatal("failed event not requeued")
	}
}
