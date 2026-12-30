package database

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"vps-monitor/internal/alerts"
	"vps-monitor/internal/metrics"
)

func storeForTest(t *testing.T, path string) Store {
	t.Helper()
	db, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return Store{DB: db, Thresholds: alerts.DiskThresholds{Recovery: 80, Warning: 85, Critical: 95}, Destination: "mock"}
}

func sample(at time.Time, disk int64) metrics.Sample {
	return metrics.Sample{ServerID: "dev", Source: "system", Mount: "/", ObservedAt: at, CPU: 25, MemoryTotal: 100, MemoryAvailable: 50, DiskUsed: disk, DiskAvailable: 100 - disk}
}

func TestIngestAndRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "test.db")
	s := storeForTest(t, path)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	save := func(offset int, disk int64) {
		t.Helper()
		at := now.Add(time.Duration(offset) * time.Minute)
		if err := s.Save(ctx, sample(at, disk), now.Add(10*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	save(0, 87)
	save(0, 87)
	if err := s.Save(ctx, sample(now.Add(time.Second), 88), now); !errors.Is(err, metrics.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	save(-4, 50)
	if scalar(t, s.DB, "SELECT count(*) FROM metric_snapshots") != 2 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs") != 1 {
		t.Fatal("duplicate/conflict/late sample changed state")
	}
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	s = storeForTest(t, path)
	save(5, 96)
	save(10, 89)
	st, err := LocalStatus(ctx, s.DB, "dev", now.Add(25*time.Minute))
	if err != nil || st.System != "stale" || st.Pending != 1 || len(st.Active) != 1 || st.Active[0].Peak != "critical" || st.Active[0].Value != 89 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs WHERE state='skipped'") != 1 {
		t.Fatalf("status: %+v %v", st, err)
	}
	save(10, 89)
	at := now.Add(15 * time.Minute)
	if err := s.Save(ctx, sample(at, 80), at); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s.DB, "SELECT count(*) FROM alerts WHERE resolved_at IS NOT NULL") != 1 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs") != 3 {
		t.Fatal("expected one closure")
	}
}

func TestQueueFailureRollsBack(t *testing.T) {
	s := storeForTest(t, filepath.Join(t.TempDir(), "test.db"))
	if _, err := s.DB.Exec("CREATE TRIGGER fail_queue BEFORE INSERT ON notification_logs BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1800000000, 0).UTC()
	if err := s.Save(t.Context(), sample(now, 96), now); err == nil {
		t.Fatal("expected failure")
	}
	if scalar(t, s.DB, "SELECT (SELECT count(*) FROM metric_snapshots)+(SELECT count(*) FROM alerts)+(SELECT count(*) FROM notification_logs)") != 0 {
		t.Fatal("partial write")
	}
}

func TestBoundedCleanup(t *testing.T) {
	s := storeForTest(t, filepath.Join(t.TempDir(), "test.db"))
	now := time.Unix(1800000000, 0).UTC()
	for i := 0; i < 101; i++ {
		at := now.Add(-91 * 24 * time.Hour).Add(time.Duration(i) * 5 * time.Minute)
		if err := s.Save(t.Context(), sample(at, 96), at); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB.Exec("INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state,sent_at) VALUES(?, 'mock','{}','sent',?)", i, at.UnixNano()); err != nil {
			t.Fatal(err)
		}
	}
	if err := Cleanup(t.Context(), s.DB, now); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s.DB, "SELECT count(*) FROM metric_snapshots") != 1 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs WHERE state='sent'") != 1 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs WHERE state='pending'") != 1 || scalar(t, s.DB, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL") != 1 {
		t.Fatal("incorrect cleanup batch")
	}
}

func TestRetentionCutoffs(t *testing.T) {
	s := storeForTest(t, filepath.Join(t.TempDir(), "test.db"))
	now := time.Unix(1800000000, 0).UTC()
	at := now.Add(-30 * 24 * time.Hour)
	if err := s.Save(t.Context(), sample(at, 25), at); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"sent", "skipped", "failed", "pending"} {
		if _, err := s.DB.Exec("INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state,completed_at) VALUES(?, 'mock','{}',?,?)", state, state, now.Add(-90*24*time.Hour).UnixNano()); err != nil {
			t.Fatal(err)
		}
	}
	if err := Cleanup(t.Context(), s.DB, now); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s.DB, "SELECT count(*) FROM metric_snapshots") != 1 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs") != 4 {
		t.Fatal("removed records at cutoff")
	}
	if err := Cleanup(t.Context(), s.DB, now.Add(time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	if scalar(t, s.DB, "SELECT count(*) FROM metric_snapshots") != 0 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs") != 2 {
		t.Fatal("incorrect retention")
	}
}

func TestEscalationRollback(t *testing.T) {
	s := storeForTest(t, filepath.Join(t.TempDir(), "test.db"))
	now := time.Unix(1800000000, 0).UTC()
	if err := s.Save(t.Context(), sample(now, 87), now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec("CREATE TRIGGER fail_queue BEFORE INSERT ON notification_logs BEGIN SELECT RAISE(ABORT,'forced'); END"); err != nil {
		t.Fatal(err)
	}
	at := now.Add(5 * time.Minute)
	if err := s.Save(t.Context(), sample(at, 96), at); err == nil {
		t.Fatal("expected failure")
	}
	st, err := LocalStatus(t.Context(), s.DB, "dev", at)
	if err != nil || st.Pending != 1 || len(st.Active) != 1 || st.Active[0].Peak != "warning" || !st.LastObserved.Equal(now) {
		t.Fatal("escalation rollback lost warning")
	}
}

func TestRepeatedCriticalAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	at := time.Unix(1800000000, 0).UTC()
	for _, disk := range []int64{96, 97} {
		s := storeForTest(t, path)
		if err := s.Save(t.Context(), sample(at, disk), at); err != nil {
			t.Fatal(err)
		}
		if scalar(t, s.DB, "SELECT count(*) FROM alerts") != 1 || scalar(t, s.DB, "SELECT count(*) FROM notification_logs WHERE state='pending'") != 1 {
			t.Fatal("duplicate critical opening")
		}
		if err := s.DB.Close(); err != nil {
			t.Fatal(err)
		}
		at = at.Add(5 * time.Minute)
	}
}
