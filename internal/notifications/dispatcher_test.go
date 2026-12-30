package notifications

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vps-monitor/internal/alerts"
	"vps-monitor/internal/database"
	"vps-monitor/internal/metrics"
)

func openTest(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := database.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func record(t *testing.T, db *sql.DB, at time.Time, disk int64) {
	t.Helper()
	s := database.Store{DB: db, Thresholds: alerts.DiskThresholds{Recovery: 80, Warning: 85, Critical: 95}, Destination: Incidents}
	err := s.Save(t.Context(), metrics.Sample{ServerID: "dev", Source: "system", Mount: "/", ObservedAt: at, CPU: 25, MemoryTotal: 8, MemoryAvailable: 3, DiskUsed: disk, DiskAvailable: 100 - disk}, at)
	if err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T, h http.HandlerFunc) (*Dispatcher, string, time.Time) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	path := filepath.Join(t.TempDir(), "test.db")
	d := New(openTest(t, path), srv.URL)
	return d, path, time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
}

func dispatch(t *testing.T, d *Dispatcher, now time.Time, want bool) {
	t.Helper()
	got, err := d.DispatchOne(t.Context(), now)
	if err != nil || got != want {
		t.Fatalf("dispatch=%v want %v err=%v", got, want, err)
	}
}

func checkRow(t *testing.T, db *sql.DB, id int, state string, attempts int, code string, due time.Time) {
	t.Helper()
	var got, reason string
	var count int
	var next sql.NullInt64
	if err := db.QueryRow("SELECT state,attempts,coalesce(last_error_code,''),next_attempt_at FROM notification_logs WHERE id=?", id).Scan(&got, &count, &reason, &next); err != nil {
		t.Fatal(err)
	}
	if got != state || count != attempts || reason != code || next.Valid != !due.IsZero() || next.Valid && next.Int64 != due.UnixNano() {
		t.Fatalf("row %d: %s %d %s %v", id, got, count, reason, next)
	}
}

func TestRateLimitRestartAndLease(t *testing.T) {
	var calls atomic.Int32
	d, path, now := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			Text   string
			Blocks []any
		}
		if r.Method != "POST" || r.URL.Path != "/mock-incidents" || json.NewDecoder(r.Body).Decode(&msg) != nil || !strings.Contains(msg.Text, "87") || len(msg.Blocks) == 0 {
			t.Error("invalid incident message")
		}
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "180")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, "ok")
	})
	record(t, d.db, now, 87)
	dispatch(t, d, now, true)
	due := now.Add(3 * time.Minute)
	checkRow(t, d.db, 1, "retry", 1, "rate_limited", due)
	dispatch(t, d, due.Add(-1), false)
	if _, err := d.claim(t.Context(), due); err != nil {
		t.Fatal(err)
	}
	if err := d.db.Close(); err != nil {
		t.Fatal(err)
	}
	d.db = openTest(t, path)
	dispatch(t, d, due.Add(leaseTime-1), false)
	dispatch(t, d, due.Add(leaseTime), true)
	checkRow(t, d.db, 1, "sent", 2, "", time.Time{})
	if calls.Load() != 2 {
		t.Fatal("unexpected deliveries")
	}
}

func TestServerErrors(t *testing.T) {
	for _, disk := range []int64{87, 96} {
		t.Run(fmt.Sprint(disk), func(t *testing.T) {
			d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
			record(t, d.db, now, disk)
			for i, minutes := range []int{1, 5, 15, 60, 60, 60} {
				dispatch(t, d, now, true)
				if disk == 87 && i == 4 {
					checkRow(t, d.db, 1, "failed", 5, "server_error", time.Time{})
					dispatch(t, d, now.Add(time.Hour), false)
					return
				}
				now = now.Add(time.Duration(minutes) * time.Minute)
				checkRow(t, d.db, 1, "retry", i+1, "server_error", now)
				dispatch(t, d, now.Add(-1), false)
			}
			record(t, d.db, now.Add(-5*time.Minute), 80)
			checkRow(t, d.db, 1, "failed", 6, "server_error", time.Time{})
			dispatch(t, d, now, true)
			checkRow(t, d.db, 2, "retry", 1, "server_error", now.Add(time.Minute))
		})
	}
}

func TestBadDestinationAndEscalation(t *testing.T) {
	d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private provider text", 404) })
	record(t, d.db, now, 87)
	now = now.Add(5 * time.Minute)
	record(t, d.db, now, 96)
	dispatch(t, d, now, true)
	checkRow(t, d.db, 2, "failed", 1, "bad_destination", time.Time{})
	dispatch(t, d, now.Add(3*time.Hour), false)
	status, err := database.LocalStatus(t.Context(), d.db, "dev", now)
	if err != nil || len(status.Failed) != 1 || status.Failed[0].Code != "bad_destination" {
		t.Fatal("missing redacted failure")
	}
}

func TestTimeoutAfterAcceptance(t *testing.T) {
	accepted := make(chan struct{})
	release := make(chan struct{})
	d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		close(accepted)
		<-release
	})
	defer close(release)
	d.client.Timeout = 250 * time.Millisecond
	record(t, d.db, now, 96)
	dispatch(t, d, now, true)
	select {
	case <-accepted:
	default:
		t.Fatal("request did not reach mock")
	}
	checkRow(t, d.db, 1, "retry", 1, "uncertain", now.Add(time.Minute))
}

func TestReclaimedLeaseRejectsStaleCompletion(t *testing.T) {
	d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	record(t, d.db, now, 96)
	old, err := d.claim(t.Context(), now)
	if err != nil {
		t.Fatal(err)
	}
	current, err := d.claim(t.Context(), now.Add(leaseTime))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.finish(t.Context(), old, now, result{}, true); err != nil {
		t.Fatal(err)
	}
	checkRow(t, d.db, 1, "leased", 0, "", time.Time{})
	if err := d.finish(t.Context(), current, now.Add(leaseTime), result{}, true); err != nil {
		t.Fatal(err)
	}
	checkRow(t, d.db, 1, "sent", 0, "", time.Time{})
}

func TestMockIsolation(t *testing.T) {
	d, _, now := fixture(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected request") })
	record(t, d.db, now, 96)
	if _, err := d.db.Exec("UPDATE notification_logs SET destination_alias='other'"); err != nil {
		t.Fatal(err)
	}
	dispatch(t, d, now, false)
	checkRow(t, d.db, 1, "pending", 0, "", now)
	if _, err := d.db.Exec("UPDATE notification_logs SET destination_alias=?", Incidents); err != nil {
		t.Fatal(err)
	}
	d.endpoint = "https://example.invalid"
	dispatch(t, d, now, true)
	checkRow(t, d.db, 1, "failed", 1, "bad_destination", time.Time{})
}

func TestIncidentOrderingAndNoTransactionDuringPost(t *testing.T) {
	var db atomic.Pointer[sql.DB]
	var calls atomic.Int32
	d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		// A single connection would block here if the dispatcher held its transaction.
		var n int
		if err := db.Load().QueryRowContext(r.Context(), "SELECT count(*) FROM notification_logs WHERE state='leased'").Scan(&n); err != nil || n != 1 {
			t.Error("queue connection unavailable")
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, "ok")
	})
	db.Store(d.db)
	record(t, d.db, now, 87)
	record(t, d.db, now.Add(5*time.Minute), 80)
	now = now.Add(5 * time.Minute)
	dispatch(t, d, now, true)
	dispatch(t, d, now, false)
	dispatch(t, d, now.Add(time.Minute), true)
	dispatch(t, d, now.Add(time.Minute), true)
	checkRow(t, d.db, 2, "sent", 1, "", time.Time{})
}

func TestBuiltInMock(t *testing.T) {
	mock := mockServer()
	defer mock.Close()
	db := openTest(t, filepath.Join(t.TempDir(), "mock.db"))
	d := New(db, mock.URL)
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	record(t, db, now.Add(-5*time.Minute), 87)
	if err := d.QueueDaily(t.Context(), "dev", now); err != nil {
		t.Fatal(err)
	}
	for id := 1; id <= 2; id++ {
		dispatch(t, d, now, true)
		checkRow(t, db, id, "sent", 1, "", time.Time{})
	}
	dispatch(t, d, now, false)
}
