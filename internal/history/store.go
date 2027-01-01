// Package history implements local, single-host database maintenance.
package history

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"filippo.io/age"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE settings(id INTEGER PRIMARY KEY CHECK(id=1), marker TEXT NOT NULL, recipient TEXT NOT NULL, jobs INTEGER NOT NULL, auth INTEGER NOT NULL, verified_day TEXT);
CREATE TABLE metric_snapshots(
 server_id TEXT NOT NULL, source TEXT NOT NULL, mount TEXT NOT NULL,
 slot_utc INTEGER NOT NULL CHECK(slot_utc>=0 AND slot_utc%300=0),
 cpu_percent REAL NOT NULL CHECK(cpu_percent BETWEEN 0 AND 100),
 memory_total_bytes INTEGER NOT NULL CHECK(memory_total_bytes>0),
 memory_available_bytes INTEGER NOT NULL CHECK(memory_available_bytes BETWEEN 0 AND memory_total_bytes),
 disk_used_bytes INTEGER NOT NULL CHECK(disk_used_bytes>=0),
 disk_available_bytes INTEGER NOT NULL CHECK(disk_available_bytes>=0 AND disk_used_bytes+disk_available_bytes>0),
 PRIMARY KEY(slot_utc,server_id,source,mount)) STRICT;
CREATE TABLE metric_hourly(
 hour_utc INTEGER, server_id TEXT, source TEXT, mount TEXT, metric TEXT,
 samples INTEGER NOT NULL, minimum REAL NOT NULL, maximum REAL NOT NULL, total REAL NOT NULL,
 PRIMARY KEY(hour_utc,server_id,source,mount,metric)) STRICT;
CREATE TABLE alerts(id INTEGER PRIMARY KEY AUTOINCREMENT, rule TEXT NOT NULL, peak_severity TEXT NOT NULL,
 opened_at INTEGER NOT NULL, last_seen_at INTEGER NOT NULL, resolved_at INTEGER);
CREATE UNIQUE INDEX backup_open ON alerts(rule) WHERE rule='backup' AND resolved_at IS NULL;
CREATE TABLE notification_logs(event_key TEXT PRIMARY KEY, alert_id INTEGER REFERENCES alerts ON DELETE SET NULL,
 destination_alias TEXT NOT NULL, safe_payload TEXT NOT NULL, state TEXT NOT NULL, sent_at INTEGER);
CREATE TABLE security_reports(id INTEGER PRIMARY KEY, observed_at INTEGER NOT NULL, report TEXT NOT NULL);
PRAGMA user_version=1;`

var invalid = errors.New("invalid history storage or configuration")

func private(dir string) bool {
	i, e := os.Lstat(dir)
	return e == nil && i.IsDir() && i.Mode().Perm() == 0700 && int(i.Sys().(*syscall.Stat_t).Uid) == os.Geteuid()
}

func open(path, mode string) (*sql.DB, error) {
	i, e := os.Lstat(path)
	if e != nil || !i.Mode().IsRegular() || i.Mode().Perm()&0077 != 0 || i.Sys().(*syscall.Stat_t).Nlink != 1 || int(i.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, invalid
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_pragma=foreign_keys(1)&_pragma=busy_timeout(1500)&_txlock=immediate"}
	db, e := sql.Open("sqlite", u.String())
	if e == nil {
		db.SetMaxOpenConns(1)
	}
	return db, e
}

const mainFile = "monitor.sqlite"
const jobsFile = "maintenance.sqlite"
const productionAuth = "auth.sqlite"
const authFile = "auth-test.db"

func initStore(ctx context.Context, dir, key string) error {
	if _, err := age.ParseX25519Recipient(key); err != nil {
		return invalid
	}
	path := filepath.Join(dir, mainFile)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	// Only this invocation can have created the file.
	initialized := false
	defer func() {
		if !initialized {
			os.Remove(path)
		}
	}()
	if err = f.Close(); err != nil {
		return err
	}
	db, err := open(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	c, err := inventory(dir, key)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO settings VALUES(1,'vps-monitor-v1',?,?,?,NULL)", key, c.jobs, c.auth); err != nil {
		return err
	}
	err = tx.Commit()
	initialized = err == nil
	return err
}

func day(now time.Time) string { return now.In(time.FixedZone("MMT", 23400)).Format(time.DateOnly) }

func record(ctx context.Context, db *sql.DB, now time.Time, success bool) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, "SELECT id FROM alerts WHERE rule='backup' AND resolved_at IS NULL").Scan(&id)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return err
	}
	stamp := now.Unix()
	event, msg := "critical", "Critical backup failure. Check storage, verification and transfer."
	if success {
		if _, err = tx.ExecContext(ctx, "UPDATE settings SET verified_day=?", day(now)); err != nil {
			return err
		}
		if missing {
			return tx.Commit()
		}
		event, msg = "resolved", "Backup recovered. Verified encrypted copy transferred."
		_, err = tx.ExecContext(ctx, "UPDATE alerts SET resolved_at=? WHERE id=?", stamp, id)
	} else if missing {
		err = tx.QueryRowContext(ctx, "INSERT INTO alerts(rule,peak_severity,opened_at,last_seen_at) VALUES('backup','critical',?,?) RETURNING id", stamp, stamp).Scan(&id)
	} else {
		if _, err = tx.ExecContext(ctx, "UPDATE alerts SET last_seen_at=? WHERE id=?", stamp, id); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO notification_logs(event_key,alert_id,destination_alias,safe_payload,state,sent_at) VALUES('backup/'||?||'/'||?,?,'incident',?,'pending',NULL)", id, event, id, msg)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// Inventory codes preserve the original 0 (none) and 1 (test) values.
// Production identities and test identities must never share a state directory.
func inventory(dir, key string) (config, error) {
	c := config{key: key}
	for _, name := range []string{jobsFile, authFile, productionAuth} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return config{}, invalid
		}
		switch name {
		case jobsFile:
			c.jobs = true
		case authFile:
			c.auth = 1
		case productionAuth:
			if c.auth != 0 {
				return config{}, invalid
			}
			c.auth = 2
		}
	}
	return c, nil
}

// Enrollment only adds stores. Never accept a lost store or a changed key.
func enroll(ctx context.Context, dir string, db *sql.DB, old config, key string) error {
	if _, err := age.ParseX25519Recipient(key); err != nil || old.key != "" && key != old.key {
		return invalid
	}
	next, err := inventory(dir, key)
	if err != nil || old.jobs && !next.jobs || old.auth != 0 && next.auth != old.auth {
		return invalid
	}
	if err := verify(ctx, db, mainFile, old); err != nil {
		return invalid
	}
	for _, name := range next.files()[1:] {
		if checkFile(ctx, filepath.Join(dir, name), next) != nil {
			return invalid
		}
	}
	if old == next {
		return nil
	}
	return changedOne(db.ExecContext(ctx, "UPDATE settings SET recipient=?,jobs=?,auth=?,verified_day=NULL WHERE id=1 AND recipient=? AND jobs=? AND auth=?", next.key, next.jobs, next.auth, old.key, old.jobs, old.auth))
}
