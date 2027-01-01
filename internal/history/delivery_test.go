package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func queueStore(t *testing.T, now time.Time) (*SystemStore, *sql.DB, string) {
	t.Helper()
	dir, _, _, db := setup(t)
	path := filepath.Join(dir, mainFile)
	s, err := OpenSystem(t.Context(), path, "fixture", policy(), now)
	must(t, err)
	t.Cleanup(func() { s.Close() })
	return s, db, path
}

func TestDailyReport(t *testing.T) {
	ctx := t.Context()
	end := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, end)
	report := func(now time.Time) string {
		t.Helper()
		key, err := QueueReport(ctx, path, "fixture", "test", now)
		must(t, err)
		var body string
		must(t, db.QueryRow("SELECT safe_payload FROM notification_logs WHERE event_key=? AND destination_alias='daily'", key).Scan(&body))
		return body
	}
	if body := report(end.Add(-time.Second)); !strings.Contains(body, "2025-12-31 08:00") || !strings.Contains(body, "288 gaps") || !strings.Contains(body, "No samples") {
		t.Fatal(body)
	}
	for _, row := range []struct {
		offset time.Duration
		used   int64
	}{
		{-24*time.Hour - time.Minute, 75}, {-24 * time.Hour, 87}, {-5 * time.Minute, 90}, {0, 96}, {time.Hour, 80},
	} {
		m := reading(end.Add(row.offset), row.used)
		m.CPU = float64(row.used)
		must(t, s.Accept(ctx, m, m.Observed))
	}
	// A delayed trigger must see the warning, before escalation and closure.
	body := report(end.Add(2 * time.Hour))
	for _, part := range []string{"fixture", "test", "2026-01-01 08:00", "2/288", "286 gaps", "07:55", "5m", "CPU 90.0%", "Memory 75.0%", "Disk 90.0%", "warning"} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q in %q", part, body)
		}
	}
	if strings.Contains(body, "96.0%") || strings.Contains(body, "critical") {
		t.Fatal(body)
	}
	if report(end) != body {
		t.Fatal("duplicate report changed")
	}
	check(t, db, "SELECT count(*) FROM notification_logs WHERE event_key='fixture/daily/2026-01-01'", 1)
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='skipped'", 1)
}

func TestDeliveryLeaseAndOrdering(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	s, db, path := queueStore(t, now)
	for _, v := range []int64{87, 96, 80} {
		must(t, s.Accept(ctx, reading(now, v), now))
		now = now.Add(5 * time.Minute)
	}
	claim := func(ctx context.Context, at time.Time) *Delivery {
		t.Helper()
		d, err := s.Claim(ctx, at)
		must(t, err)
		return d
	}
	first := claim(ctx, now)
	if first == nil || first.Attempt != 1 || !strings.HasSuffix(first.Key, "/warning") {
		t.Fatal(first)
	}
	if claim(ctx, now) != nil {
		t.Fatal("leased incident was overtaken")
	}
	must(t, s.Close())
	var err error
	s, err = OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	defer s.Close()
	now = now.Add(time.Minute)
	second := claim(ctx, now)
	if second == nil || second.Key != first.Key || second.Attempt != 2 {
		t.Fatal(second)
	}
	if s.Finish(ctx, *first, now, "", time.Time{}, time.Time{}) == nil {
		t.Fatal("old lease acknowledged")
	}
	must(t, s.Finish(ctx, *second, now, "http_400", time.Time{}, time.Time{}))
	if claim(ctx, now) != nil {
		t.Fatal("overtook failed opening")
	}
	status, err := SlackStatus(ctx, path)
	must(t, err)
	if len(status.Failed) != 1 || status.Failed[0].Code != "http_400" {
		t.Fatal(status)
	}
	must(t, RetryFailed(ctx, path, first.Key))
	for _, stage := range []string{"warning", "critical", "resolved"} {
		d := claim(ctx, now)
		if d == nil || !strings.HasSuffix(d.Key, "/"+stage) {
			t.Fatal(stage, d)
		}
		must(t, s.Finish(ctx, *d, now, "", time.Time{}, time.Time{}))
	}
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='sent'", 3)
	exec(t, db, "UPDATE notification_logs SET state='held'")
	if claim(ctx, now) != nil || RetryFailed(ctx, path, first.Key) == nil {
		t.Fatal("replayed held work")
	}
}

func TestMigratePendingDelivery(t *testing.T) {
	ctx := t.Context()
	dir, dest, _, db := setup(t)
	path := filepath.Join(dir, mainFile)
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	exec(t, db, systemV1)
	exec(t, db, "INSERT INTO notification_logs VALUES('fixture/disk/1/warning',NULL,'incident','test','pending',NULL)")
	exec(t, db, "CREATE TABLE delivery_due(id)")
	if s, err := OpenSystem(ctx, path, "fixture", policy(), now); err == nil {
		s.Close()
		t.Fatal("migration should fail")
	}
	check(t, db, "SELECT system_version FROM settings", 1)
	check(t, db, "SELECT count(*) FROM pragma_table_info('notification_logs') WHERE name='attempts'", 0)
	exec(t, db, "DROP TABLE delivery_due")
	s, err := OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	defer s.Close()
	check(t, db, "SELECT system_version FROM settings", 3)
	d, err := s.Claim(ctx, now)
	must(t, err)
	if d == nil || d.Text != "test" || d.Attempt != 1 {
		t.Fatal("pending work lost")
	}
	// Existing queue producers still work with the added delivery columns.
	must(t, record(ctx, db, now, false))
	must(t, Run(ctx, []string{"backup", dir, dest}, now))
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='pending'", 3)
}

func TestExpiredFinalLease(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, _ := queueStore(t, now)
	must(t, s.Accept(ctx, reading(now, 96), now))
	for i := 1; i <= MaxAttempts; i++ {
		d, err := s.Claim(ctx, now)
		must(t, err)
		if d == nil || d.Attempt != i {
			t.Fatal(d)
		}
		now = now.Add(time.Minute)
	}
	d, err := s.Claim(ctx, now)
	must(t, err)
	if d != nil {
		t.Fatal("unbounded recovery attempts")
	}
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='failed' AND last_error_code='lease_expired'", 1)
}

func TestStatusReportEvidence(t *testing.T) {
	ctx := t.Context()
	end := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, end)
	// A legacy row with no observation must not count toward acceptance.
	exec(t, db, "INSERT INTO metric_snapshots(server_id,source,mount,slot_utc,cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes) VALUES('fixture','system','/',?,1,1,0,1,0)", end.Add(-time.Hour).Unix())
	status, err := SystemStatus(ctx, path, "fixture", end)
	must(t, err)
	if status.Slots != 0 {
		t.Fatal("counted unverified legacy slot")
	}
	_, err = QueueReport(ctx, path, "fixture", "test", end)
	must(t, err)
	d, err := s.Claim(ctx, end)
	must(t, err)
	sent := end.Add(5 * time.Minute)
	must(t, s.Finish(ctx, *d, sent, "", time.Time{}, time.Time{}))
	status, err = SystemStatus(ctx, path, "fixture", sent)
	must(t, err)
	if status.ReportState != "sent" || status.ReportSent == nil || !status.ReportSent.Equal(sent) || !status.ReportEnd.Equal(end) {
		t.Fatal(status)
	}
	status, err = SystemStatus(ctx, path, "fixture", end.Add(24*time.Hour))
	must(t, err)
	if status.ReportState != "missing" || status.ReportSent != nil {
		t.Fatal(status)
	}
}
