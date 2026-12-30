package notifications

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDailyWindowAndRollover(t *testing.T) {
	messages := make(chan string, 2)
	d, path, end := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		var p struct{ Text string }
		if r.URL.Path != "/mock-daily" || json.NewDecoder(r.Body).Decode(&p) != nil {
			t.Error("bad summary request")
		}
		messages <- p.Text
		fmt.Fprint(w, "ok")
	})
	queue := func(now time.Time) {
		t.Helper()
		if err := d.QueueDaily(t.Context(), "dev", now); err != nil {
			t.Fatal(err)
		}
	}
	queue(end.Add(-time.Nanosecond))
	dispatch(t, d, end, false)
	record(t, d.db, end.Add(-24*time.Hour), 84)
	record(t, d.db, end.Add(-5*time.Minute), 79)
	record(t, d.db, end, 85)
	queue(end.Add(2 * time.Hour))
	queue(end.Add(3 * time.Hour))
	if err := d.db.Close(); err != nil {
		t.Fatal(err)
	}
	d.db = openTest(t, path)
	queue(end.Add(4 * time.Hour))
	dispatch(t, d, end.Add(4*time.Hour), true)
	dispatch(t, d, end.Add(4*time.Hour), false)
	msg := <-messages
	for _, part := range []string{"2025-12-31 08:00", "2026-01-01 08:00", "2/288", "286 gaps", "79.00%", "84.00%", "62.50%", "25.00%", "5m0s", "mock", "dev"} {
		if !strings.Contains(msg, part) {
			t.Errorf("missing %q from %s", part, msg)
		}
	}
	if strings.Contains(msg, "85.00%") {
		t.Error("included endpoint")
	}
	queue(end.Add(24 * time.Hour))
	dispatch(t, d, end.Add(24*time.Hour), true)
	if msg := <-messages; !strings.Contains(msg, "1/288") || !strings.Contains(msg, "85.00%") {
		t.Fatal(msg)
	}
}

func TestZeroSamplesAndObsoleteDaily(t *testing.T) {
	d, _, now := fixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	for _, at := range []time.Time{now, now.Add(24 * time.Hour)} {
		if err := d.QueueDaily(t.Context(), "dev", at); err != nil {
			t.Fatal(err)
		}
	}
	checkRow(t, d.db, 1, "skipped", 0, "", time.Time{})
	var payload string
	if err := d.db.QueryRow("SELECT safe_payload FROM notification_logs WHERE id=2").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "0/288") || !strings.Contains(payload, "No data") || strings.Contains(payload, "0.00%") {
		t.Fatal(payload)
	}
}

func TestSummaryOpenIncident(t *testing.T) {
	d, _, end := fixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") })
	record(t, d.db, end.Add(-10*time.Minute), 96)
	record(t, d.db, end.Add(-5*time.Minute), 89)
	if err := d.QueueDaily(t.Context(), "dev", end); err != nil {
		t.Fatal(err)
	}
	var payload string
	if err := d.db.QueryRow("SELECT safe_payload FROM notification_logs WHERE alert_id IS NULL").Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "critical") || !strings.Contains(payload, "89.00%") || !strings.Contains(payload, "96.00%") {
		t.Fatal(payload)
	}
}
