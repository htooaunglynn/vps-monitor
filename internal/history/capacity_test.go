//go:build capacity && (darwin || linux)

package history

import (
	"context"
	"database/sql"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestCapacity is an opt-in measurement run. Only setup's disposable
// database, age identity and local destination are used.
func TestCapacity(t *testing.T) {
	dir, dest, _, db := setup(t)
	path := filepath.Join(dir, mainFile)
	end := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var mode, version string
	must(t, db.QueryRow("PRAGMA journal_mode=WAL").Scan(&mode))
	if mode != "wal" {
		t.Fatal("WAL unavailable")
	}
	must(t, db.QueryRow("SELECT sqlite_version()").Scan(&version))
	t.Logf("%s/%s %s sqlite=%s GOMAXPROCS=%d", runtime.GOOS, runtime.GOARCH, runtime.Version(), version, runtime.GOMAXPROCS(0))
	check(t, db, "PRAGMA wal_autocheckpoint=1000", 1000)
	exec(t, db, "PRAGMA synchronous=FULL")
	// Fold a day at a time to avoid sizing the file for a year of raw rows.
	const insert = `WITH RECURSIVE slots(i) AS (VALUES(?) UNION ALL SELECT i+1 FROM slots WHERE i<?)
 INSERT INTO metric_snapshots SELECT 'fixture','system','/',?+300*i,
 (i*37%1000)/10.0,8589934592,1073741824+(i*101%6000)*1048576,
 42949672960+i*1048576,21474836480-i*1048576 FROM slots`
	for d := 365; d > 1; d-- {
		start := end.AddDate(0, 0, -d)
		exec(t, db, insert, 0, 287, start.Unix())
		if d > 30 {
			ok, err := aggregate(t.Context(), db, start.AddDate(0, 0, 1).Unix())
			must(t, err)
			if !ok {
				t.Fatal("missing hourly batch")
			}
		}
	}
	check(t, db, "SELECT count(*) FROM metric_hourly WHERE samples=12", 335*24*3)
	checkpoint(t, db)
	base := fileBytes(t, path)
	wal := fileBytes(t, path+"-wal")
	var peak int64
	for i := range 288 {
		exec(t, db, insert, i, i, end.AddDate(0, 0, -1).Unix())
		peak = max(peak, fileBytes(t, path+"-wal"))
	}
	check(t, db, "SELECT count(*) FROM metric_snapshots", 8640)
	t.Logf("288 commits: db_before=%d wal_before=%d wal_end=%d wal_peak=%d bytes", base, wal, fileBytes(t, path+"-wal"), peak)
	checkpoint(t, db)
	t.Logf("checkpoint: db=%d wal=%d bytes", fileBytes(t, path), fileBytes(t, path+"-wal"))

	measure(t, "idle", func() {
		select {
		case <-time.After(3 * time.Second):
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		}
	})
	const raw = `SELECT slot_utc,cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes
 FROM metric_snapshots WHERE server_id='fixture' AND source='system' AND mount='/' AND slot_utc>=? AND slot_utc<?
 ORDER BY slot_utc LIMIT ?`
	const hourly = `SELECT hour_utc,minimum,maximum,total,samples,total/samples
 FROM metric_hourly WHERE server_id='fixture' AND source='system' AND mount='/' AND metric='cpu_percent'
 AND hour_utc>=? AND hour_utc<? ORDER BY hour_utc LIMIT ?`
	for _, q := range []struct {
		name, query string
		to          time.Time
		step, rows  int
	}{
		{"1h", raw, end, 300, 12}, {"24h", raw, end, 300, 288}, {"7d", raw, end, 300, 2016},
		{"30d-hourly", hourly, end.AddDate(0, 0, -30), 3600, 720},
	} {
		read := func() {
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			rows, err := db.QueryContext(ctx, q.query, q.to.Unix()-int64(q.step*q.rows), q.to.Unix(), q.rows+1)
			must(t, err)
			defer rows.Close()
			n := 0
			for rows.Next() {
				var stamp int64
				var a, b, c, d, e float64
				must(t, rows.Scan(&stamp, &a, &b, &c, &d, &e))
				if stamp != q.to.Unix()-int64((q.rows-n)*q.step) {
					t.Fatal("unexpected slot")
				}
				n++
			}
			must(t, rows.Err())
			if n != q.rows {
				t.Fatalf("expected %d rows, got %d", q.rows, n)
			}
		}
		read()
		var times [50]time.Duration
		measure(t, q.name, func() {
			for i := range times {
				start := time.Now()
				read()
				times[i] = time.Since(start)
			}
		})
		slices.Sort(times[:])
		t.Logf("%s rows=%d n=50 p50=%s p95=%s", q.name, q.rows, times[24], times[47])
	}
	measure(t, "backup", func() { must(t, Run(t.Context(), []string{"backup", dir, dest}, end)) })
	t.Logf("encrypted=%d bytes", fileBytes(t, filepath.Join(dest, "monitor-"+day(end)+".tar.age")))
}

func checkpoint(t *testing.T, db *sql.DB) {
	var busy, frames, done int
	must(t, db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &frames, &done))
	if busy != 0 || frames != 0 || done != 0 {
		t.Fatal("checkpoint incomplete")
	}
}

func fileBytes(t *testing.T, path string) int64 {
	info, err := os.Stat(path)
	must(t, err)
	return info.Size()
}

func measure(t *testing.T, name string, work func()) {
	cpu := func() time.Duration {
		var usage syscall.Rusage
		must(t, syscall.Getrusage(syscall.RUSAGE_SELF, &usage))
		return time.Duration(usage.Utime.Nano() + usage.Stime.Nano())
	}
	initial := cpu()
	start := time.Now()
	work()
	elapsed := time.Since(start)
	used := cpu() - initial
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	out, err := osexec.CommandContext(ctx, "/bin/ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	must(t, err)
	kib, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	must(t, err)
	t.Logf("%s wall=%s cpu=%s one_core=%.3f%% rss=%.2f MiB", name, elapsed, used, 100*float64(used)/float64(elapsed), float64(kib)/1024)
}
