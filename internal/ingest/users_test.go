package ingest

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/history"
)

const agentPayload = `{"schema_version":1,"server_id":"fixture","source":"users","observed_at":"2026-01-01T00:00:00Z",
"memory":{"current_bytes":100,"max_bytes":"max","high_bytes":null,"swap_current_bytes":0,"swap_max_bytes":"max",
"pressure":{"some":{"avg10":1.2,"avg60":1,"avg300":1,"total_us":13},"full":null},"oom":3,"oom_kill":1,"oom_delta":1,"oom_kill_delta":1},
"services":[{"alias":"engine","state":"inactive","restarts":0}],"docker":{"state":"unknown","containers":[]}}`

func TestUsersBoundary(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	path := filepath.Join(dir, "monitor.sqlite")
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s, err := history.OpenSystem(ctx, path, "fixture", history.DiskPolicy{Mount: "/", Warning: 85, Critical: 95, Recovery: 80}, now)
	must(t, err)
	defer s.Close()
	sel := Selection{Services: []string{"engine"}}
	h := receiver{s, []byte("Bearer fixture"), 16384, func() time.Time { return now }, slog.Default(), &sel, ""}
	submit := func(body, source, token string, peer bool, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://localhost/api/v1/ingest/"+source, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+token)
		got := h.receive(httptest.NewRecorder(), r.WithContext(context.WithValue(ctx, authorizedPeer{}, peer)))
		if got != want {
			t.Fatalf("got %d want %d", got, want)
		}
	}
	submit(agentPayload, "users", "fixture", false, 403)
	submit(agentPayload, "users", "system", true, 403)
	submit(payload, "system", "fixture", true, 404)
	for _, change := range [][2]string{{"engine", "SSH"}, {"inactive", "shell"}, {"1.2", "101"}, {"100", "-1"}, {`"source":`, `"source":"users","source":`}, {"00:00:00", "00:03:00"}} {
		submit(strings.Replace(agentPayload, change[0], change[1], 1), "users", "fixture", true, 400)
	}
	submit(strings.Replace(agentPayload, "users", "system", 1), "users", "fixture", true, 403)
	submit(strings.Replace(agentPayload, "fixture", "other", 1), "users", "fixture", true, 403)
	submit(agentPayload, "users", "fixture", true, 204)
	submit(agentPayload, "users", "fixture", true, 204)
	submit(strings.Replace(agentPayload, "100", "90", 1), "users", "fixture", true, 409)
	d, err := history.OpenDashboard(ctx, path, "fixture")
	must(t, err)
	defer d.Close()
	w, err := d.Workloads(ctx, now)
	must(t, err)
	if !w.Warning || w.Latest == nil || *w.Latest.Memory.Max != -1 || *w.Latest.Memory.Some != 1.2 || w.Latest.Docker != "unknown" {
		t.Fatal(w)
	}
	w, err = d.Workloads(ctx, now.Add(15*time.Minute))
	must(t, err)
	if !w.Warning || w.Freshness != "stale" || len(w.Latest.Services) != 0 {
		t.Fatal(w)
	}
	status, err := history.SystemStatus(ctx, path, "fixture", now)
	must(t, err)
	if status.Pending != 2 || status.LastObserved != nil {
		t.Fatal(status)
	}
}

func TestOptionalCounters(t *testing.T) {
	v := parseTrends("eth0", "SwapTotal: 4096 kB\nSwapFree: 1024 kB", "eth0: 999 0 0 0 0 0 0 0 345 0 0 0 0 0 0 0")
	if v.Swap == nil || *v.Swap != 3072*1024 || v.RX != 999 || v.TX != 345 {
		t.Fatal(v)
	}
	v = parseTrends("eth0", "SwapTotal: 4 kB\nSwapFree: 5 kB", "eth0: 12")
	if v.Swap != nil || v.Interface != "" {
		t.Fatal(v)
	}
}
