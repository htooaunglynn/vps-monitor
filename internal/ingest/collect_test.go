package ingest

import (
	"context"
	"io"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSubmit(t *testing.T) {
	observed := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		first    int
		elapsed  time.Duration
		attempts int
		success  bool
	}{
		{204, 0, 1, true},
		{503, time.Second, 2, true},
		{0, time.Second, 2, true},
		{429, 5 * time.Minute, 1, false},
		{409, 0, 1, false},
		{307, 0, 1, false},
		{403, 0, 1, false},
		{500, 0, 2, false},
	} {
		attempts := 0
		now := observed
		rt := mockTransport(func(r *http.Request) (*http.Response, error) {
			attempts++
			b, err := io.ReadAll(r.Body)
			must(t, err)
			if string(b) != payload || r.Method != "POST" || r.URL.Path != "/api/v1/ingest/system" || r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Authorization") != "Bearer fixture" {
				t.Fatal("incorrect submission")
			}
			now = observed.Add(tc.elapsed)
			code := tc.first
			if attempts == 2 && code != 500 {
				code = 204
			}
			if code == 0 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{StatusCode: code, Body: http.NoBody}, nil
		})
		err := submit(context.Background(), rt, []byte("Bearer fixture"), []byte(payload), observed, func() time.Time { return now })
		if attempts != tc.attempts || (err == nil) != tc.success {
			t.Errorf("%+v: attempts=%d err=%v", tc, attempts, err)
		}
	}
}

func TestCollectorOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "metrics.sh")
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{"printf '%s' '" + payload + "'", true},
		{"echo '" + payload + "'; exit 1", false},
		{"echo '" + payload + payload + "'", false},
		{"echo '" + strings.Repeat(" ", 1025) + payload + "'", false},
		{"echo '" + strings.Replace(payload, "fixture", "wrong", 1) + "'", false},
		{"echo '" + strings.Replace(payload, "25", "125", 1) + "'", false},
	} {
		must(t, os.WriteFile(path, []byte("#!/bin/sh\n[ \"$SERVER_ID\" = fixture ] && [ -z \"$NOTIFY_SOCKET\" ] || exit 2\n"+tc.body+"\n"), 0700))
		t.Setenv("NOTIFY_SOCKET", "private")
		b, _, err := sample(context.Background(), path, "fixture", 1024, func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) })
		if (err == nil) != tc.ok || tc.ok && string(b) != payload {
			t.Fatalf("valid=%v err=%v", tc.ok, err)
		}
	}
	must(t, os.Chmod(path, 0777))
	if checkCollector(path) == nil {
		t.Fatal("accepted writable executable")
	}
}

func TestDoctorOffline(t *testing.T) {
	root := t.TempDir()
	must(t, os.Chmod(root, 0700))
	account, err := user.Current()
	must(t, err)
	path := filepath.Join(root, "config")
	fixture := strings.NewReplacer("/var/lib/vps-monitor", root, "/run/vps-monitor", root+"/runtime", "/etc/vps-monitor", root, `peer_user = "vps-monitor"`, `peer_user = "`+account.Username+`"`).Replace(example(t))
	must(t, os.WriteFile(path, []byte(fixture), 0600))
	c, err := Load(path)
	must(t, err)
	token := c.Ingestion.System.TokenFile
	must(t, os.WriteFile(token, []byte(strings.Repeat("a", 64)), 0600))
	bin := filepath.Join(root, "bin")
	must(t, os.Mkdir(bin, 0700))
	for _, name := range []string{"env", "bash", "awk", "df", "sleep", "jq"} {
		must(t, os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexit 1\n"), 0700))
	}
	t.Setenv("PATH", bin)
	must(t, Doctor(c))
	if _, err := os.Stat(c.Database); !os.IsNotExist(err) {
		t.Fatal("doctor created storage")
	}
	c.Slack.Enabled = true
	if Doctor(c) == nil {
		t.Fatal("missing enabled destinations")
	}
	for _, p := range []string{c.Slack.Incident, c.Slack.Daily} {
		must(t, os.WriteFile(p, []byte("https://hooks.slack.com/services/test/mock/"+strings.TrimSuffix(filepath.Base(p), ".webhook")), 0600))
	}
	must(t, Doctor(c))
	must(t, os.Chmod(token, 0644))
	if Doctor(c) == nil {
		t.Fatal("accepted public token")
	}
	must(t, os.Chmod(token, 0600))
	must(t, os.Chmod(root, 0755))
	if Doctor(c) == nil {
		t.Fatal("accepted public storage")
	}
	must(t, os.Chmod(root, 0700))
	t.Setenv("PATH", root)
	if Doctor(c) == nil {
		t.Fatal("missing dependencies")
	}
}
