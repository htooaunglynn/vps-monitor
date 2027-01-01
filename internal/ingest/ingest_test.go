package ingest

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/history"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func example(t *testing.T) string {
	b, err := os.ReadFile("../../deploy/config.example.toml")
	must(t, err)
	return string(b)
}

func TestConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	valid := example(t)
	must(t, os.WriteFile(path, []byte(valid), 0600))
	c, err := Load(path)
	must(t, err)
	if c.Server != "arch-dev" || c.Disk.Warning != 85 || c.Ingestion.System.Body != 16384 {
		t.Fatal("example mismatch")
	}
	for _, pair := range [][2]string{
		{"85", "95"}, {"95", "101"}, {"80", "85"}, {"80", "-1"}, {"arch-dev", "bad alias"},
		{"Asia/Yangon", "UTC"}, {"0660", "0666"}, {"16384", "16385"}, {"300", "60"},
		{"/var/lib", "relative"}, {"max_age_seconds", "unexpected"}, {"daily_local_time = \"08:00\"", "daily_local_time = \"09:00\""},
		{"server_id", "server_id = 'duplicate'\nserver_id"}, {"recover_at_or_below_percent = 80", ""},
	} {
		must(t, os.WriteFile(path, []byte(strings.Replace(valid, pair[0], pair[1], 1)), 0600))
		if _, err = Load(path); err == nil {
			t.Errorf("accepted override %q", pair)
		}
	}
}

const payload = `{"schema_version":1,"server_id":"fixture","source":"system","observed_at":"2026-01-01T00:00:00Z","cpu_percent":25,"memory_total_bytes":1024,"memory_available_bytes":256,"mount":"/","disk_used_bytes":87,"disk_available_bytes":13}`

func TestLocalIngestion(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "ingest-")
	must(t, err)
	defer os.RemoveAll(dir)
	account, err := user.Current()
	must(t, err)
	cfg := strings.NewReplacer("arch-dev", "fixture", "/var/lib/vps-monitor", dir, "/run/vps-monitor", dir, "/etc/vps-monitor", dir, `peer_user = "vps-monitor"`, fmt.Sprintf("peer_user = %q", account.Username)).Replace(example(t))
	path := filepath.Join(dir, "config.toml")
	must(t, os.WriteFile(path, []byte(cfg), 0600))
	c, err := Load(path)
	must(t, err)
	s := c.Ingestion.System
	if filepath.Dir(c.Database) != dir || filepath.Dir(s.Socket) != dir || filepath.Dir(s.TokenFile) != dir {
		t.Fatal("test paths must be isolated")
	}
	token := strings.Repeat("a", 64)
	must(t, os.WriteFile(s.TokenFile, []byte(token+"\n"), 0600))
	must(t, os.Chmod(s.TokenFile, 0644))
	if _, _, err := credentials(s); err == nil {
		t.Fatal("read public token")
	}
	must(t, os.Chmod(s.TokenFile, 0600))
	uid, secret, err := credentials(s)
	must(t, err)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	store, err := history.OpenSystem(t.Context(), c.Database, c.Server, c.Disk, now)
	must(t, err)
	defer store.Close()
	var log bytes.Buffer
	h := receiver{store, secret, s.Body, func() time.Time { return now }, slog.New(slog.NewJSONHandler(&log, nil)), nil, ""}
	start := func(peer uint32) func() {
		l, err := listen(s)
		must(t, err)
		i, err := os.Stat(s.Socket)
		must(t, err)
		if i.Mode().Perm() != 0660 {
			t.Fatal("wrong socket mode")
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- serve(ctx, l, peer, h) }()
		return func() {
			cancel()
			select {
			case err := <-done:
				must(t, err)
			case <-time.After(6 * time.Second):
				t.Fatal("server did not stop")
			}
		}
	}
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", s.Socket)
	}}}
	const route = "/api/v1/ingest/system"
	post := func(t *testing.T, path, body, bearer string, want int) {
		t.Helper()
		req, err := http.NewRequest("POST", "http://local"+path, strings.NewReader(body))
		must(t, err)
		req.Header.Set("Content-Type", "application/json")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := client.Do(req)
		must(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		must(t, err)
		if resp.StatusCode != want || len(data) != 0 {
			t.Fatalf("got %d, want %d with empty body", resp.StatusCode, want)
		}
	}
	stop := start(uid + 1)
	post(t, route, payload, token, 403)
	stop()
	stop = start(uid)
	defer stop()
	post(t, route, payload, "", 403)
	post(t, route, payload, "wrong", 403)
	post(t, "/api/v1/ingest/users", payload, token, 404)
	post(t, "/api/v1/overview", payload, token, 404)
	post(t, route, payload+strings.Repeat(" ", 16384), token, 413)
	for _, tc := range []struct {
		old, new string
		code     int
	}{
		{"fixture", "wrong", 403}, {"system", "users", 403}, {`"/"`, `"/home"`, 403},
		{"version\":1", "version\":2", 400}, {"25", "101", 400}, {"25", "null", 400}, {"25", "-1", 400},
		{"1024", "0", 400}, {"256", "1025", 400}, {"256", "-1", 400}, {"87", "-1", 400},
		{"87,\"disk_available_bytes\":13", "0,\"disk_available_bytes\":0", 400},
		{"00:00:00", "00:01:01", 400}, {"2026-01-01T00:00", "2025-12-31T23:44", 400},
		{"00:00:00Z", "00:00:00+01:00", 400}, {"00:00:00Z", "00:00:00.1234567899Z", 400},
		{"cpu_percent", "CPU_PERCENT", 400}, {`"cpu_percent":25,`, "", 400},
		{"}", `,"cpu_percent":0}`, 400}, {"}", `,"extra":1}`, 400}, {"}", "} {}", 400},
	} {
		t.Run(tc.old+"-"+tc.new, func(t *testing.T) {
			body := strings.Replace(payload, tc.old, tc.new, 1)
			if body == payload {
				t.Fatal("bad fixture")
			}
			post(t, route, body, token, tc.code)
		})
	}
	status, err := history.SystemStatus(t.Context(), c.Database, c.Server, now)
	must(t, err)
	if status.LastObserved != nil || status.Freshness != "waiting" || status.Pending != 0 {
		t.Fatal("rejected request wrote data")
	}
	post(t, route, payload, token, 204)
	post(t, route, payload, token, 204)
	post(t, route, strings.Replace(payload, "87", "88", 1), token, 409)
	status, err = history.SystemStatus(t.Context(), c.Database, c.Server, now)
	must(t, err)
	if status.Pending != 1 || *status.Memory != 75 || *status.Disk != 87 || !status.LastObserved.Equal(now) {
		t.Fatal(status)
	}
	if strings.Contains(log.String(), token) || strings.Contains(log.String(), "cpu_percent") {
		t.Fatal("secret or body in log")
	}
}

func TestSlackConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	enabled := strings.Replace(example(t), "enabled = false", "enabled = true", 1)
	must(t, os.WriteFile(path, []byte(enabled), 0600))
	cfg, err := Load(path)
	must(t, err)
	if !cfg.Slack.Enabled || cfg.Slack.Timeout != 10 {
		t.Fatal("invalid delivery policy")
	}
	for _, pair := range [][2]string{
		{"timeout_seconds = 10", "timeout_seconds = 0"},
		{"1, 5, 15, 60", "1, 5, 15"},
		{"1, 5, 15, 60", "1, 5, 0, 60"},
		{"daily.webhook", "incident.webhook"},
		{"incident.webhook", "system.token"},
	} {
		must(t, os.WriteFile(path, []byte(strings.Replace(enabled, pair[0], pair[1], 1)), 0600))
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %q", pair)
		}
	}
	file := filepath.Join(dir, "endpoint")
	must(t, os.WriteFile(file, []byte("https://fixture.invalid/secret"), 0600))
	if _, err := webhook(file); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatal("unsafe destination")
	}
}
