package maintenance

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

func fixture(j job) snapshot {
	slot := j.slot(now)
	return snapshot{Version: 1, Source: j.source, Observed: now, Enabled: true, Grace: 3600, Runs: []Run{
		{Scheduled: slot, Started: slot, Finished: slot.Add(time.Minute), Complete: true, Error: "none"},
	}}
}

func publish(t *testing.T, dir string, j job, s snapshot) {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, j.source+".json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, dir string) []Status {
	t.Helper()
	got, err := reconcile(context.Background(), dir, dir, os.Geteuid(), now)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestReconcile(t *testing.T) {
	dir := privateDir(t)
	for i, j := range jobs {
		s := fixture(j)
		switch i {
		case 0:
			s.Runs[0].Exit = 2
			s.Runs[0].Error = "execution"
			s.Runs[0].Complete = false
		case 1:
			s.Runs[0].Error = "decoder"
			s.Runs[0].Complete = false
		case 2:
			s.Runs = []Run{}
		case 3:
			s.Runs[0].Findings = 2
		}
		publish(t, dir, j, s)
	}
	got := check(t, dir)
	for i, want := range []string{"failed", "warning", "overdue", "completed"} {
		if got[i].State != want {
			t.Fatalf("%d: %+v", i, got[i])
		}
	}
	if got[3].Latest.Findings != 2 || got[3].Latest.Fixes != 0 {
		t.Fatal(got[3])
	}
	j := jobs[1]
	s := fixture(j)
	s.Runs[0].Started = s.Runs[0].Started.Add(-24 * time.Hour)
	s.Runs[0].Scheduled = s.Runs[0].Started
	s.Runs[0].Finished = s.Runs[0].Started.Add(time.Minute)
	publish(t, dir, j, s)
	for range 2 {
		if v := check(t, dir)[1]; v.State != "warning" || !v.Latest.Scheduled.Equal(j.slot(now)) {
			t.Fatal(v)
		}
	}
	publish(t, dir, j, fixture(j))
	if v := check(t, dir)[1]; v.State != "unavailable" || v.Reason != "conflict" {
		t.Fatal(v)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, "maintenance.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err = db.QueryRow("SELECT count(*) FROM maintenance_runs").Scan(&n); err != nil || n != 4 {
		t.Fatal(n, err)
	}
}

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestUntrustedInputs(t *testing.T) {
	dir := privateDir(t)
	j := jobs[1]
	path := filepath.Join(dir, j.source+".json")
	publish(t, dir, j, fixture(j))
	if err := os.Rename(path, path+".other"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".other", path); err != nil {
		t.Fatal(err)
	}
	for _, v := range check(t, dir) {
		if v.State != "unavailable" || v.Latest != nil {
			t.Fatal(v)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	publish(t, dir, j, fixture(jobs[0]))
	if v := check(t, dir)[1]; v.State != "unavailable" {
		t.Fatal(v)
	}
	publish(t, dir, j, fixture(j))
	if err := os.Chmod(path, 0666); err != nil {
		t.Fatal(err)
	}
	if v := check(t, dir)[1]; v.State != "unavailable" {
		t.Fatal(v)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, maxBytes+1); err != nil {
		t.Fatal(err)
	}
	if v := check(t, dir)[1]; v.State != "unavailable" {
		t.Fatal(v)
	}
}

func TestContract(t *testing.T) {
	j := jobs[1]
	b, err := json.Marshal(fixture(j))
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{
		{`"exit_status":0,`, ""}, {`"complete":true`, `"complete":null`},
		{`"schema_version":1`, `"schema_version":2`},
		{`"findings":0`, `"findings":-1`}, {`"fixes_available":0`, `"fixes_available":1`},
		{`"complete":true`, `"complete":true,"complete":false`},
		{`"complete":true`, `"complete":true,"log":"private"`},
		{`"none"`, `"decoder"`}, {"20:00:00Z", "20:01:00Z"},
		{"00:00:00Z", "00:05:00Z"},
	} {
		data := strings.Replace(string(b), pair[0], pair[1], 1)
		if _, ok := j.parse([]byte(data), now); ok {
			t.Errorf("accepted %q", pair)
		}
	}
	if _, ok := j.parse(b, now.Add(16*time.Minute)); ok {
		t.Fatal("stale")
	}
}

func TestDeadlineAndRecovery(t *testing.T) {
	dir := privateDir(t)
	j := jobs[1]
	s := fixture(j)
	r := s.Runs[0]
	s.Runs = []Run{}
	s.Grace = 0
	publish(t, dir, j, s)
	if v := check(t, dir)[1]; v.State != "enabled" || v.Overdue {
		t.Fatal(v)
	}
	s.Grace = int(now.Sub(r.Scheduled) / time.Second)
	s.Observed = now.Add(-time.Second)
	publish(t, dir, j, s)
	if v := check(t, dir)[1]; v.State != "enabled" || v.Overdue {
		t.Fatal(v)
	}
	s.Observed = now
	publish(t, dir, j, s)
	if v := check(t, dir)[1]; v.State != "overdue" || !v.Overdue {
		t.Fatal(v)
	}
	s.Running = &r.Scheduled
	publish(t, dir, j, s)
	if v := check(t, dir)[1]; v.State != "running" || !v.Overdue {
		t.Fatal(v)
	}
	s.Running = nil
	r.Findings = 1
	r.Exit = 1
	s.Runs = []Run{r}
	publish(t, dir, j, s)
	if v := check(t, dir)[1]; v.State != "completed" || v.Severity != "critical" {
		t.Fatal(v)
	}
	tomorrow := now.Add(24 * time.Hour)
	s.Observed = tomorrow
	s.Runs = []Run{{Scheduled: j.slot(tomorrow), Started: j.slot(tomorrow), Finished: tomorrow, Complete: true, Error: "none"}}
	publish(t, dir, j, s)
	got, err := reconcile(t.Context(), dir, dir, os.Geteuid(), tomorrow)
	if err != nil || got[1].State != "completed" || got[1].Severity != "" || got[1].Latest.Findings != 0 {
		t.Fatal(got, err)
	}
}

func TestConflictRollsBackBatch(t *testing.T) {
	dir := privateDir(t)
	j := jobs[0]
	s := fixture(j)
	r := s.Runs[0]
	r.Exit = 1
	s.Runs = append(s.Runs, r)
	publish(t, dir, j, s)
	if v := check(t, dir)[0]; v.Reason != "conflict" || v.Latest != nil {
		t.Fatal(v)
	}
	publish(t, dir, j, fixture(j))
	if v := check(t, dir)[0]; v.State != "completed" {
		t.Fatal(v)
	}
}

func TestMigrationRecovery(t *testing.T) {
	dir := privateDir(t)
	db, err := openStore(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, version := range []int{2, 0} {
		if _, err := db.Exec("PRAGMA user_version=" + strconv.Itoa(version)); err != nil {
			t.Fatal(err)
		}
		if err := migrate(t.Context(), db); err == nil {
			t.Fatal("accepted incompatible database")
		}
		var got int
		if err := db.QueryRow("PRAGMA user_version").Scan(&got); err != nil || got != version {
			t.Fatal(got, err)
		}
	}
	if _, err := db.Exec("DROP TABLE maintenance_runs"); err != nil {
		t.Fatal(err)
	}
	if err := migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentedScan(t *testing.T) {
	data, err := os.ReadFile("testdata/vps-malware-scan.json")
	if err != nil {
		t.Fatal(err)
	}
	s, ok := jobs[1].parse(data, now)
	if !ok {
		t.Fatal("invalid example")
	}
	dir := privateDir(t)
	publish(t, dir, jobs[1], s)
	if v := check(t, dir)[1]; v.State != "warning" || v.Severity != "warning" {
		t.Fatal(v)
	}
}

func TestAuditPackageDetails(t *testing.T) {
	j := jobs[3]
	s := fixture(j)
	r := &s.Runs[0]
	r.Findings = 2
	r.Fixes = 1
	r.Packages = []Package{{"sample-1", true}, {"sample-2", false}}
	dir := privateDir(t)
	publish(t, dir, j, s)
	if v := check(t, dir)[3]; v.Latest == nil || len(v.Latest.Packages) != 2 || v.Latest.Packages[1].Fix {
		t.Fatal(v)
	}
	for _, p := range []Package{{"bad/name", true}, {"sample-2", true}, {"sample-1", false}} {
		r.Packages[0] = p
		b, _ := json.Marshal(s)
		if _, ok := j.parse(b, now); ok {
			t.Fatal(p)
		}
	}
}
