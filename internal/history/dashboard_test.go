package history

import (
	"testing"
	"time"

	"vps-monitor/internal/httpserver"
	"vps-monitor/internal/maintenance"
)

func TestDashboardReads(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, now)
	d, err := OpenDashboard(ctx, path, "fixture")
	must(t, err)
	defer d.Close()
	m, err := d.Latest(ctx)
	must(t, err)
	if m != nil {
		t.Fatal("unexpected initial reading")
	}
	for i, v := range []int64{87, 96, 80} {
		at := now.Add(time.Duration(i) * 5 * time.Minute)
		must(t, s.Accept(ctx, reading(at, v), at))
	}
	m, err = d.Latest(ctx)
	must(t, err)
	if m == nil || m.DiskUsed != 80 || m.MemoryAvailable != 256 {
		t.Fatal(m)
	}
	rows, err := d.Metrics(ctx, now.Add(time.Nanosecond), now.Add(10*time.Minute), 1)
	must(t, err)
	if len(rows) != 1 || rows[0].DiskUsed != 96 {
		t.Fatal(rows)
	}
	page := httpserver.Page{Limit: 1}
	a, err := d.Alerts(ctx, page)
	must(t, err)
	if len(a) != 1 || a[0].ResolvedAt == nil || a[0].PeakSeverity != "critical" {
		t.Fatal(a)
	}
	_, err = QueueReport(ctx, path, "fixture", "test", now)
	must(t, err)
	exec(t, db, "INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state) VALUES('other/daily/2026-01-01','daily','private','pending')")
	n, err := d.Notifications(ctx, page)
	must(t, err)
	if len(n) != 1 || n[0].ID != 4 {
		t.Fatal(n)
	}
	page.BeforeID = n[0].ID
	n, err = d.Notifications(ctx, page)
	must(t, err)
	if len(n) != 1 || n[0].ID != 3 {
		t.Fatal(n)
	}
	if _, err = d.db.Exec("DELETE FROM alerts"); err == nil {
		t.Fatal("dashboard has write access")
	}
}

func TestProtectedEvidence(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, now)
	d, err := OpenDashboard(ctx, path, "fixture")
	must(t, err)
	defer d.Close()
	save := func(state string) {
		must(t, s.Reconcile(ctx, now, maintenance.Services{At: now, SSH: state}, nil))
		now = now.Add(interval)
	}
	save("inactive")
	save("inactive")
	save("unknown")
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 1)
	check(t, db, "SELECT count(*) FROM notification_logs", 1)
	save("active")
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 0)
	check(t, db, "SELECT count(*) FROM notification_logs", 2)
	f, err := d.Evidence(ctx, now)
	must(t, err)
	if f.View(now).Services[0].State != "active" || f.View(now.Add(15 * time.Minute)).Services[0].State != "unknown" {
		t.Fatal(f)
	}
}

func TestMalwareReview(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, now)
	d, err := OpenDashboard(ctx, path, "fixture")
	must(t, err)
	defer d.Close()
	scan := func(findings int, started time.Time) {
		r := maintenance.Run{Scheduled: started, Started: started, Finished: now, Complete: true, Findings: findings, Error: "none"}
		j := maintenance.Status{Observed: now, Scheduled: started, Latest: &r, State: "completed", Source: "vps-malware-scan"}
		must(t, s.Reconcile(ctx, now, maintenance.Services{}, []maintenance.Status{j}))
		now = now.Add(interval)
	}
	scan(1, now)
	scan(0, now)
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 1)
	must(t, Review(ctx, path, "fixture", 1, now))
	scan(0, now.Add(-time.Minute))
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 1)
	scan(0, now)
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 0)
	check(t, db, "SELECT count(*) FROM notification_logs", 2)
}

func TestCounterGaps(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, _, path := queueStore(t, now)
	d, err := OpenDashboard(ctx, path, "fixture")
	must(t, err)
	defer d.Close()
	for i, tc := range []struct {
		name string
		n    int64
		rate bool
	}{
		{"eth0", 100, false}, {"eth0", 400, true}, {"eth0", 10, false}, {"eth1", 310, false}, {"", 0, false}, {"eth1", 610, false},
	} {
		at := now.Add(time.Duration(i) * interval)
		must(t, s.AcceptWithTrends(ctx, reading(at, 50), at, Trends{Interface: tc.name, RX: tc.n, TX: tc.n, Swap: &tc.n}))
		m, err := d.Latest(ctx)
		must(t, err)
		if m.SwapUsed == nil || *m.SwapUsed != tc.n || (m.RXRate != nil) != tc.rate || (m.TXRate != nil) != tc.rate || tc.rate && *m.RXRate != 1 {
			t.Fatal(i, m)
		}
	}
}
