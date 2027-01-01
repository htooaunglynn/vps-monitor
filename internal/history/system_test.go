package history

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func policy() DiskPolicy { return DiskPolicy{Mount: "/", Warning: 85, Critical: 95, Recovery: 80} }
func reading(at time.Time, used int64) Sample {
	return Sample{Version: 1, Server: "fixture", Source: "system", Observed: at, CPU: 25, Total: 1024, Available: 256, Mount: "/", Used: used, Free: 100 - used}
}

func TestDiskTransitions(t *testing.T) {
	peak := ""
	for _, s := range []struct {
		used        int64
		peak, event string
	}{
		{85, "", ""}, {87, "warning", "warning"}, {95, "warning", ""}, {96, "critical", "critical"},
		{89, "critical", ""}, {80, "", "resolved"}, {96, "critical", "critical"}, {97, "critical", ""},
	} {
		var event string
		peak, event = policy().transition(peak, s.used, 100)
		if peak != s.peak || event != s.event {
			t.Fatalf("%d: %s %s", s.used, peak, event)
		}
	}
	// A single byte above the boundary must survive floating point rounding.
	if _, event := policy().transition("", 850000000000000001, 1000000000000000000); event != "warning" {
		t.Fatal(event)
	}
}

func TestSystemHistory(t *testing.T) {
	ctx := t.Context()
	dir, _, _, db := setup(t)
	path := filepath.Join(dir, mainFile)
	now := time.Date(2026, 1, 2, 5, 0, 0, 0, time.UTC)
	store, err := OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	defer store.Close()
	save := func(used int64) {
		s := reading(now, used)
		must(t, store.Accept(ctx, s, now))
		must(t, store.Accept(ctx, s, now.Add(time.Second)))
		s.CPU++
		if !errors.Is(store.Accept(ctx, s, now), ErrConflict) {
			t.Fatal("want conflict")
		}
		now = now.Add(5 * time.Minute)
	}
	save(85)
	save(87)
	save(95)
	save(96)
	must(t, store.Close())
	store, err = OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	defer store.Close()
	now = now.Add(10 * time.Minute)
	status, err := SystemStatus(ctx, path, "fixture", now)
	must(t, err)
	if status.Freshness != "stale" || status.Pending != 2 || len(status.Active) != 1 || status.Active[0].Peak != "critical" {
		t.Fatal(status)
	}
	save(89)
	must(t, store.Accept(ctx, reading(now.Add(-10*time.Minute), 1), now))
	status, err = SystemStatus(ctx, path, "fixture", now)
	must(t, err)
	if status.Freshness != "fresh" || *status.Active[0].Value != 89 || status.Active[0].Peak != "critical" || !status.LastObserved.Equal(now.Add(-5*time.Minute)) {
		t.Fatal(status)
	}
	save(80)
	check(t, db, "SELECT count(*) FROM metric_snapshots", 7)
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NOT NULL AND peak_severity='critical'", 1)
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='pending'", 3)
	exec(t, db, "CREATE TRIGGER fail_queue BEFORE INSERT ON notification_logs BEGIN SELECT RAISE(ABORT,'fail'); END")
	if store.Accept(ctx, reading(now, 96), now) == nil {
		t.Fatal("expected rollback")
	}
	check(t, db, "SELECT count(*) FROM metric_snapshots", 7)
	check(t, db, "SELECT count(*) FROM alerts", 1)
	exec(t, db, "DROP TRIGGER fail_queue")
	save(96)
	check(t, db, "SELECT count(*) FROM notification_logs", 4)
}

func TestSystemMigration(t *testing.T) {
	dir, _, _, db := setup(t)
	ctx := t.Context()
	path := filepath.Join(dir, mainFile)
	exec(t, db, "INSERT INTO metric_snapshots VALUES('fixture','system','/',300,50,100,70,10,90)")
	exec(t, db, "CREATE TABLE disk_open(id)")
	now := time.Now().UTC()
	if s, err := OpenSystem(ctx, path, "fixture", policy(), now); err == nil {
		s.Close()
		t.Fatal("expected migration failure")
	}
	check(t, db, "SELECT count(*) FROM pragma_table_info('metric_snapshots') WHERE name='observed_at'", 0)
	exec(t, db, "DROP TABLE disk_open")
	s, err := OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	must(t, s.Close())
	check(t, db, "SELECT count(*) FROM metric_snapshots WHERE slot_utc=300", 1)
	must(t, Run(ctx, []string{"verify", dir}, now))
	exec(t, db, "PRAGMA user_version=99")
	if s, err = OpenSystem(ctx, path, "fixture", policy(), now); err == nil {
		s.Close()
		t.Fatal("accepted unknown version")
	}
}

func TestSystemCleanup(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	now := time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC)
	ctx := t.Context()
	s, err := OpenSystem(ctx, filepath.Join(dir, mainFile), "fixture", policy(), now)
	must(t, err)
	defer s.Close()
	exec(t, s.db, "INSERT INTO metric_snapshots(server_id,source,mount,slot_utc,cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes) VALUES('fixture','system','/',?,1,1,0,1,0)", now.AddDate(0, 0, -31).Unix())
	exec(t, s.db, "INSERT INTO notification_logs(event_key,alert_id,destination_alias,safe_payload,state,sent_at) VALUES('a',NULL,'incident','','sent',1),('b',NULL,'incident','','pending',NULL)")
	must(t, s.Cleanup(ctx, now))
	check(t, s.db, "SELECT count(*) FROM metric_snapshots", 0)
	check(t, s.db, "SELECT count(*) FROM metric_hourly", 3)
	check(t, s.db, "SELECT count(*) FROM notification_logs WHERE state='pending'", 1)
	check(t, s.db, "SELECT count(*) FROM notification_logs WHERE state='sent'", 0)
}

func TestSystemTimeBoundaries(t *testing.T) {
	ctx := t.Context()
	dir, _, _, db := setup(t)
	path := filepath.Join(dir, mainFile)
	// The previous daily window ends at 01:30 UTC.
	end := time.Date(2026, 1, 2, 1, 30, 0, 0, time.UTC)
	s, err := OpenSystem(ctx, path, "fixture", policy(), end.Add(-15*time.Minute))
	must(t, err)
	defer s.Close()
	status, err := SystemStatus(ctx, path, "fixture", end)
	must(t, err)
	if status.Freshness != "no_data" || status.Disk != nil {
		t.Fatal(status)
	}
	for _, age := range []time.Duration{15*time.Minute + time.Nanosecond, -time.Minute - time.Nanosecond} {
		if !errors.Is(s.Accept(ctx, reading(end.Add(-age), 96), end), ErrSample) {
			t.Fatal("accepted observation outside window")
		}
	}
	must(t, s.Accept(ctx, reading(end.Add(-15*time.Minute), 96), end))
	check(t, db, "SELECT count(*) FROM alerts", 0)
	must(t, s.Accept(ctx, reading(end.Add(time.Minute), 96), end))
	must(t, s.Close())
	reopened, err := OpenSystem(ctx, path, "fixture", policy(), end)
	must(t, err)
	defer reopened.Close()
	must(t, reopened.Accept(ctx, reading(end.Add(5*time.Minute), 99), end.Add(5*time.Minute)))
	status, err = SystemStatus(ctx, path, "fixture", end.Add(5*time.Minute))
	must(t, err)
	if status.Slots != 1 || status.Pending != 1 || len(status.Active) != 1 || status.Active[0].Peak != "critical" {
		t.Fatal(status)
	}
	check(t, db, "SELECT count(*) FROM notification_logs WHERE event_key='fixture/disk/1/critical'", 1)
	// A database with an enrolled recipient retains the verified-backup gate.
	must(t, reopened.Cleanup(ctx, end.AddDate(0, 0, 31)))
	check(t, db, "SELECT count(*) FROM metric_snapshots", 3)
}

func TestLoadStreakRestartAndGap(t *testing.T) {
	ctx := t.Context()
	now := time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)
	s, db, path := queueStore(t, now)
	save := func(cpu float64) {
		m := reading(now, 60)
		m.CPU = cpu
		must(t, s.Accept(ctx, m, now))
		now = now.Add(interval)
	}
	save(91)
	save(92)
	now = now.Add(interval)
	save(93)
	save(94)
	check(t, db, "SELECT count(*) FROM alerts", 0)
	must(t, s.Close())
	s, err := OpenSystem(ctx, path, "fixture", policy(), now)
	must(t, err)
	defer s.Close()
	save(95)
	save(98)
	save(85)
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 1)
	save(80)
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 0)
	check(t, db, "SELECT count(*) FROM notification_logs", 2)
}
