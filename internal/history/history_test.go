package history

import (
	"archive/tar"
	"bytes"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func exec(t *testing.T, db *sql.DB, q string, args ...any) {
	t.Helper()
	_, err := db.Exec(q, args...)
	must(t, err)
}
func check(t *testing.T, db *sql.DB, q string, want int) {
	t.Helper()
	var got int
	must(t, db.QueryRow(q).Scan(&got))
	if got != want {
		t.Fatalf("%s got %d want %d", q, got, want)
	}
}
func setup(t *testing.T) (string, string, *age.X25519Identity, *sql.DB) {
	t.Helper()
	dir, dest := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, dest} {
		must(t, os.Chmod(d, 0700))
	}
	key, err := age.GenerateX25519Identity()
	must(t, err)
	must(t, Run(t.Context(), []string{"init", dir, key.Recipient().String()}, time.Time{}))
	db, err := open(filepath.Join(dir, mainFile), "rw")
	must(t, err)
	t.Cleanup(func() { db.Close() })
	return dir, dest, key, db
}

func TestBackup(t *testing.T) {
	dir, dest, key, db := setup(t)
	now := time.Date(2026, 12, 30, 18, 30, 0, 0, time.UTC)
	exec(t, db, "PRAGMA journal_mode=WAL")
	exec(t, db, "INSERT INTO security_reports VALUES(1,123,'known fixture')")
	run := func(d string) error { return Run(t.Context(), []string{"backup", dir, d}, now) }
	must(t, run(dest))
	file := filepath.Join(dest, "monitor-2026-12-31.tar.age")
	data, err := os.ReadFile(file)
	must(t, err)
	if bytes.Contains(data, []byte("known fixture")) {
		t.Fatal("plaintext")
	}
	r, err := age.Decrypt(bytes.NewReader(data), key)
	must(t, err)
	plain, err := io.ReadAll(r)
	must(t, err)
	tr := tar.NewReader(bytes.NewReader(plain))
	header, err := tr.Next()
	must(t, err)
	if header.Name != mainFile {
		t.Fatal("unexpected archive")
	}
	snapshot, err := io.ReadAll(tr)
	must(t, err)
	restored := t.TempDir()
	must(t, os.Chmod(restored, 0700))
	path := filepath.Join(restored, mainFile)
	must(t, os.WriteFile(path, snapshot, 0600))
	must(t, Run(t.Context(), []string{"verify", restored}, now))
	copyDB, err := open(path, "ro")
	must(t, err)
	check(t, copyDB, "SELECT count(*) FROM security_reports WHERE report='known fixture'", 1)
	must(t, copyDB.Close())
	must(t, os.Truncate(path, 300))
	if Run(t.Context(), []string{"verify", restored}, now) == nil {
		t.Fatal("accepted corrupt copy")
	}
	if transfer(t.Context(), dest, day(now), bytes.NewReader(data[:20]), [32]byte{}) == nil {
		t.Fatal("accepted damaged transfer")
	}
	// Simulate a clock regression. Rotation must fail without losing the
	// previous daily file, even after the new transfer has been published.
	future := filepath.Join(dest, "monitor-2027-01-01.tar.age")
	must(t, os.WriteFile(future, data, 0600))
	if run(dest) == nil {
		t.Fatal("rotated past a future archive")
	}
	must(t, os.Remove(future))
	if run(filepath.Join(dest, "missing")) == nil {
		t.Fatal("missing destination")
	}
	exec(t, db, "PRAGMA user_version=2")
	if run(dest) == nil {
		t.Fatal("wrong schema")
	}
	exec(t, db, "PRAGMA user_version=1")
	check(t, db, "SELECT count(*) FROM alerts WHERE peak_severity='critical' AND resolved_at IS NULL", 1)
	check(t, db, "SELECT count(*) FROM notification_logs", 1)
	if Run(t.Context(), []string{"prune", dir}, now) == nil {
		t.Fatal("pruned after failure")
	}
	after, err := os.ReadFile(file)
	must(t, err)
	if !bytes.Equal(data, after) {
		t.Fatal("lost good copy")
	}
	must(t, run(dest))
	for i := 0; i < 8; i++ {
		now = now.Add(24 * time.Hour)
		must(t, run(dest))
	}
	check(t, db, "SELECT count(*) FROM alerts WHERE resolved_at IS NULL", 0)
	check(t, db, "SELECT count(*) FROM notification_logs WHERE state='pending'", 2)
	entries, err := os.ReadDir(dest)
	must(t, err)
	if len(entries) != 7 || entries[0].Name() != "monitor-2027-01-02.tar.age" {
		t.Fatal(entries)
	}
}

func TestRetention(t *testing.T) {
	dir, dest, _, db := setup(t)
	now := time.Date(2026, 12, 31, 5, 10, 0, 0, time.UTC)
	cut := now.AddDate(0, 0, -30).Unix()
	year := now.AddDate(0, 0, -365).Unix()
	sent := now.AddDate(0, 0, -90).Unix()
	exec(t, db, `WITH RECURSIVE days(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM days WHERE n<600)
 INSERT INTO metric_snapshots SELECT 'fixture','host','/',?-n*86400,25,100,50,3,1 FROM days`, cut-600)
	exec(t, db, `INSERT INTO metric_snapshots VALUES ('fixture','host','/',?,75,100,30,1,1),('fixture','host','/',?,20,100,50,1,1)`, cut-300, cut)
	exec(t, db, `INSERT INTO alerts VALUES(1,'a','warning',1,1,NULL),(2,'b','warning',1,1,?),(3,'c','warning',1,1,?),(4,'d','warning',1,1,1)`, year, year-1)
	exec(t, db, `INSERT INTO notification_logs VALUES('a',NULL,'incident','','sent',?),('b',NULL,'incident','','sent',?),('c',4,'incident','','pending',NULL)`, sent, sent-1)
	exec(t, db, `INSERT INTO security_reports VALUES(1,?,'a'),(2,?,'b')`, year, year-1)
	pruneNow := func() error { return Run(t.Context(), []string{"prune", dir}, now) }
	if pruneNow() == nil {
		t.Fatal("no backup")
	}
	must(t, Run(t.Context(), []string{"backup", dir, dest}, now))
	exec(t, db, "CREATE TRIGGER skip BEFORE INSERT ON metric_hourly BEGIN SELECT RAISE(IGNORE); END")
	if pruneNow() == nil {
		t.Fatal("missed aggregation failure")
	}
	check(t, db, "SELECT count(*) FROM metric_snapshots", 603)
	exec(t, db, "DROP TRIGGER skip")
	must(t, pruneNow())
	must(t, pruneNow())
	check(t, db, "SELECT count(*) FROM metric_snapshots", 1)
	check(t, db, "SELECT count(*) FROM metric_hourly", 336*3)
	check(t, db, "SELECT count(*) FROM metric_hourly WHERE samples=2 AND minimum=25 AND maximum=75 AND total=100", 1)
	check(t, db, "SELECT count(*) FROM alerts WHERE id IN(1,2,4)", 3)
	check(t, db, "SELECT count(*) FROM alerts", 3)
	check(t, db, "SELECT count(*) FROM notification_logs", 2)
	check(t, db, "SELECT count(*) FROM security_reports", 1)
	now = now.Add(time.Minute)
	must(t, pruneNow())
	check(t, db, "SELECT count(*) FROM metric_hourly WHERE samples=3 AND total=120", 1)
}

func TestCompanionStores(t *testing.T) {
	dir, dest := t.TempDir(), t.TempDir()
	for _, d := range []string{dir, dest} {
		must(t, os.Chmod(d, 0700))
	}
	now := time.Date(2026, 10, 16, 5, 0, 0, 0, time.UTC)
	key, err := age.GenerateX25519Identity()
	must(t, err)
	create := func(name, schema string) *sql.DB {
		path := filepath.Join(dir, name)
		must(t, os.WriteFile(path, nil, 0600))
		db, err := open(path, "rw")
		must(t, err)
		t.Cleanup(func() { db.Close() })
		exec(t, db, schema+"; PRAGMA user_version=1")
		return db
	}
	jobs := create(jobsFile, "CREATE TABLE maintenance_runs(source TEXT, scheduled_at INTEGER,report TEXT,PRIMARY KEY(source,scheduled_at)) WITHOUT ROWID")
	auth := create(authFile, `CREATE TABLE owner(id);INSERT INTO owner VALUES('synthetic');
 CREATE TABLE passkeys(credential);CREATE TABLE sessions(digest);CREATE TABLE auth_challenges(registration);
 CREATE TABLE auth_invitations(expires); CREATE TABLE audit_logs(id INTEGER PRIMARY KEY,event,at)`)
	cutoff := now.AddDate(0, 0, -365).Unix()
	exec(t, jobs, "INSERT INTO maintenance_runs VALUES('fixture',?,'{}'),('fixture',?,'{}')", cutoff-1, cutoff)
	exec(t, auth, "INSERT INTO audit_logs VALUES(1,'fixture',?),(2,'fixture',?)", cutoff-1, cutoff)
	run := func(action string, extra ...string) error {
		return Run(t.Context(), append([]string{action, dir}, extra...), now)
	}
	must(t, run("init", key.Recipient().String()))
	if run("init", key.Recipient().String()) == nil {
		t.Fatal("reinitialized existing database")
	}
	must(t, run("backup", dest))
	must(t, run("prune"))
	check(t, jobs, "SELECT count(*) FROM maintenance_runs", 1)
	check(t, auth, "SELECT count(*) FROM audit_logs", 1)
	exec(t, auth, "DROP TABLE sessions")
	if run("backup", dest) == nil {
		t.Fatal("accepted missing table")
	}
}

func TestLateEnrollment(t *testing.T) {
	dir, dest, key, db := setup(t)
	now := time.Date(2026, 12, 1, 1, 30, 0, 0, time.UTC)
	run := func(action string, extra ...string) error {
		return Run(t.Context(), append([]string{action, dir}, extra...), now)
	}
	must(t, run("backup", dest))
	path := filepath.Join(dir, jobsFile)
	must(t, os.WriteFile(path, nil, 0600))
	jobs, err := open(path, "rw")
	must(t, err)
	exec(t, jobs, "CREATE TABLE maintenance_runs(source TEXT,scheduled_at INTEGER,report TEXT);INSERT INTO maintenance_runs VALUES('fixture',123,'known');PRAGMA user_version=1")
	must(t, jobs.Close())
	if run("backup", dest) == nil || run("prune") == nil {
		t.Fatal("silently omitted new store")
	}
	must(t, run("enroll", key.Recipient().String()))
	check(t, db, "SELECT verified_day IS NULL FROM settings", 1)
	must(t, run("backup", dest))
	f, err := os.Open(filepath.Join(dest, "monitor-"+day(now)+".tar.age"))
	must(t, err)
	defer f.Close()
	r, err := age.Decrypt(f, key)
	must(t, err)
	tr := tar.NewReader(r)
	_, err = tr.Next()
	must(t, err)
	h, err := tr.Next()
	must(t, err)
	if h.Name != jobsFile {
		t.Fatal("missing jobs")
	}
	b, err := io.ReadAll(tr)
	must(t, err)
	restored := filepath.Join(t.TempDir(), jobsFile)
	must(t, os.WriteFile(restored, b, 0600))
	copy, err := open(restored, "ro")
	must(t, err)
	defer copy.Close()
	check(t, copy, "SELECT count(*) FROM maintenance_runs WHERE report='known'", 1)
	must(t, os.Remove(path))
	if run("enroll", key.Recipient().String()) == nil || run("backup", dest) == nil {
		t.Fatal("lost required store")
	}
}
