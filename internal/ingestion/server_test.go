package ingestion

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vps-monitor/internal/metrics"
)

const body = `{"schema_version":1,"server_id":"dev","source":"system","observed_at":"2026-01-01T00:00:00Z","cpu_percent":0,"mount":"/","memory_total_bytes":8,"memory_available_bytes":3,"disk_used_bytes":87,"disk_available_bytes":13}`
const route = "/api/v1/ingest/system"

func start(t *testing.T, uid uint32, save Save) (string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ingest.sock")
	token := strings.Repeat("x", 32)
	server, ln, err := Listen(path, Scope{"dev", token, uid}, save, func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close() })
	return path, token
}

func TestSocket(t *testing.T) {
	uid := uint32(os.Getuid())
	for _, tc := range []struct {
		name          string
		peer          uint32
		path, payload string
		result        error
		want          int
	}{
		{"allowed", uid, route, body, nil, 204},
		{"peer", uid + 1, route, body, nil, 403},
		{"token", uid, route, body, nil, 403},
		{"anonymous", uid, route, body, nil, 403},
		{"wrong server", uid, route, strings.Replace(body, "dev", "other", 1), nil, 403},
		{"wrong source", uid, route, strings.Replace(body, "system", "users", 1), nil, 400},
		{"wrong route", uid, "/api/v1/ingest/users", body, nil, 404},
		{"oversized", uid, route, strings.Repeat(" ", 16385), nil, 413},
		{"conflict", uid, route, body, metrics.ErrConflict, 409},
		{"write failure", uid, route, body, errors.New("test failure"), 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path, token := start(t, tc.peer, func(_ context.Context, _ metrics.Sample, _ time.Time) error {
				if tc.want >= 400 && tc.result == nil {
					t.Error("unauthorized write")
				}
				return tc.result
			})
			client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", path)
			}}}
			defer client.CloseIdleConnections()
			req, err := http.NewRequest("POST", "http://localhost"+tc.path, strings.NewReader(tc.payload))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", "application/json")
			if tc.name == "token" {
				token += "bad"
			}
			if tc.name != "anonymous" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("status %d", resp.StatusCode)
			}
		})
	}
}

func TestTransport(t *testing.T) {
	path, token := start(t, uint32(os.Getuid()), func(_ context.Context, s metrics.Sample, _ time.Time) error {
		if s.DiskUsed != 87 {
			return metrics.ErrConflict
		}
		return nil
	})
	file := filepath.Join(t.TempDir(), "test.token")
	if err := os.WriteFile(file, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{body, strings.Replace(body, "87", "88", 1)} {
		ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
		cmd := exec.CommandContext(ctx, "bash", "../../collectors/lib/transport.sh", path, file)
		cmd.Stdin = strings.NewReader(payload)
		output, err := cmd.CombinedOutput()
		cancel()
		if (err == nil) != (payload == body) || strings.Contains(string(output), token) {
			t.Fatal("unexpected transport result or credential disclosure")
		}
	}
}

func TestTransportRetry(t *testing.T) {
	for _, tc := range []struct {
		name, epoch string
		want        int32
	}{
		{"same slot", "1767225601", 2}, {"next slot", "1767225900", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			path, token := start(t, uint32(os.Getuid()), func(context.Context, metrics.Sample, time.Time) error {
				attempts.Add(1)
				return errors.New("temporary")
			})
			dir := t.TempDir()
			file := filepath.Join(dir, "test.token")
			if err := os.WriteFile(file, []byte(token), 0600); err != nil {
				t.Fatal(err)
			}
			for name, script := range map[string]string{"date": "echo " + tc.epoch, "sleep": "exit 0"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/usr/bin/env bash\n"+script+"\n"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "bash", "../../collectors/lib/transport.sh", path, file)
			cmd.Env = []string{"PATH=" + dir + ":" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader(body)
			if err := cmd.Run(); err == nil || attempts.Load() != tc.want {
				t.Fatalf("attempts=%d", attempts.Load())
			}
		})
	}
}
