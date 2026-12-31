package history

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHeartbeatCommittedSlots(t *testing.T) {
	dir, channel, _, db := setup(t)
	exec(t, db, "PRAGMA journal_mode=WAL")
	var hits atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.Method != "POST" || r.URL.Path != "/private-test" || r.ContentLength != 0 || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Error("unexpected heartbeat payload")
		}
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	must(t, os.WriteFile(filepath.Join(channel, "receiver.url"), []byte(receiver.URL+"/private-test\n"), 0400))
	now := time.Date(2026, 12, 31, 0, 2, 0, 0, time.UTC)
	run := func() error {
		return heartbeat(t.Context(), dir, "fixture", channel, func() time.Time { return now }, receiver.Client().Transport)
	}
	slot := now.Truncate(5 * time.Minute).Unix()
	const insert = "INSERT INTO metric_snapshots VALUES(?,?,?, ?,25,100,50,3,1)"
	exec(t, db, insert, "fixture", "system", "/", slot-900)
	exec(t, db, insert, "fixture", "system", "/", slot-300)
	exec(t, db, insert, "fixture", "system", "/", slot+3600)
	exec(t, db, insert, "fixture", "agent", "/", slot)
	exec(t, db, insert, "other", "system", "/", slot)
	exec(t, db, insert, "fixture", "system", "/other", slot)
	if run() == nil {
		t.Fatal("accepted unrelated or outdated data")
	}
	tx, err := db.BeginTx(t.Context(), nil)
	must(t, err)
	_, err = tx.Exec(insert, "fixture", "system", "/", slot)
	must(t, err)
	if run() == nil {
		t.Fatal("accepted uncommitted data")
	}
	must(t, tx.Rollback())
	if run() == nil || hits.Load() != 0 {
		t.Fatal("ping before successful commit")
	}
	exec(t, db, insert, "fixture", "system", "/", slot)
	must(t, run())
	must(t, run())
	if hits.Load() != 1 {
		t.Fatal("expected one check-in per committed slot")
	}
	for range 3 {
		now = now.Add(5 * time.Minute)
		if run() == nil || hits.Load() != 1 {
			t.Fatal("false recovery during outage")
		}
	}
	exec(t, db, insert, "fixture", "system", "/", slot+900)
	must(t, run())
	if hits.Load() != 2 {
		t.Fatal("missing recovery")
	}
	check(t, db, "SELECT count(*) FROM metric_snapshots", 8)
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestHeartbeatFailures(t *testing.T) {
	dir, channel, _, db := setup(t)
	now := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	const endpoint = "https://fixture.invalid/private-token"
	path := filepath.Join(channel, "receiver.url")
	must(t, os.WriteFile(path, []byte(endpoint), 0600))
	calls := 0
	send := transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("missing deadline")
		}
		switch calls {
		case 1:
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://redirect.invalid"}}, Body: http.NoBody}, nil
		case 2:
			return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
		default:
			return nil, errors.New("private-token")
		}
	})
	run := func() error {
		return heartbeat(t.Context(), dir, "fixture", channel, func() time.Time { return now }, send)
	}
	for i := 1; i <= 3; i++ {
		exec(t, db, "INSERT INTO metric_snapshots VALUES('fixture','system','/',?,25,100,50,3,1)", now.Unix())
		if i == 1 {
			must(t, os.Chmod(path, 0644))
			if run() == nil || calls != 0 {
				t.Fatal("accepted exposed credential")
			}
			must(t, os.Chmod(path, 0600))
		}
		if err := run(); err == nil || strings.Contains(err.Error(), "private-token") {
			t.Fatal("missing or unsafe error")
		}
		must(t, run())
		if calls != i {
			t.Fatal("redirect or replay")
		}
		now = now.Add(5 * time.Minute)
	}
}

func TestHeartbeatChannelIsolation(t *testing.T) {
	dir, first, _, db := setup(t)
	second := t.TempDir()
	must(t, os.Chmod(second, 0700))
	now := time.Date(2026, 12, 31, 0, 2, 0, 0, time.UTC)
	exec(t, db, "INSERT INTO metric_snapshots VALUES('fixture','system','/',?,25,100,50,3,1)", now.Truncate(interval).Unix())
	var paths []string
	send := transportFunc(func(r *http.Request) (*http.Response, error) {
		paths = append(paths, r.URL.Path)
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})
	run := func(channel string) error {
		return heartbeat(t.Context(), dir, "fixture", channel, func() time.Time { return now }, send)
	}
	endpoint := filepath.Join(second, "receiver.url")
	must(t, os.WriteFile(endpoint, []byte("http://fixture.invalid/test"), 0600))
	if run(second) == nil {
		t.Fatal("accepted plaintext endpoint")
	}
	must(t, os.WriteFile(endpoint, []byte("https://fixture.invalid/test"), 0600))
	must(t, os.WriteFile(filepath.Join(first, "receiver.url"), []byte("https://fixture.invalid/main"), 0400))
	must(t, run(second))
	must(t, run(first))
	must(t, run(second))
	if strings.Join(paths, ",") != "/test,/main" {
		t.Fatal("channels shared attempt state")
	}
}
