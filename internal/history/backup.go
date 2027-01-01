package history

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"filippo.io/age"
)

type config struct {
	key  string
	jobs bool
	auth int
}

func configuration(ctx context.Context, db *sql.DB) (config, error) {
	var c config
	err := db.QueryRowContext(ctx, "SELECT recipient,jobs,auth FROM settings WHERE id=1 AND marker='vps-monitor-v1'").Scan(&c.key, &c.jobs, &c.auth)
	return c, err
}

func (c config) files() []string {
	files := []string{mainFile}
	if c.jobs {
		files = append(files, jobsFile)
	}
	if c.auth == 2 {
		files = append(files, productionAuth)
	} else if c.auth == 1 {
		files = append(files, authFile)
	}
	return files
}

func cVersion(ctx context.Context, db *sql.DB) int {
	var n int
	if db.QueryRowContext(ctx, "SELECT count(*) FROM pragma_table_info('settings') WHERE name='system_version'").Scan(&n) != nil {
		return -1
	}
	if n == 0 {
		return 0
	}
	if db.QueryRowContext(ctx, "SELECT system_version FROM settings WHERE id=1").Scan(&n) != nil || n < 1 || n > 3 {
		return -1
	}
	return n
}

func verify(ctx context.Context, db *sql.DB, name string, c config) error {
	var ok bool
	if err := db.QueryRowContext(ctx, `SELECT (SELECT user_version FROM pragma_user_version)=1
 AND (SELECT integrity_check FROM pragma_integrity_check)='ok'
 AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check)`).Scan(&ok); err != nil || !ok {
		return invalid
	}
	var query string
	switch name {
	case mainFile:
		switch cVersion(ctx, db) {
		case -1:
			return invalid
		case 3:
			if err := db.QueryRowContext(ctx, "SELECT count(*)=2 FROM sqlite_schema WHERE type='table' AND name IN ('observations','signal_state')").Scan(&ok); err != nil || !ok {
				return invalid
			}
		}
		got, err := configuration(ctx, db)
		if err != nil || got != c {
			return invalid
		}
		query = `SELECT cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes,
 s.slot_utc,s.server_id,s.source,s.mount,h.hour_utc,h.server_id,h.source,h.mount,h.metric,h.samples,h.minimum,h.maximum,h.total,
 a.id,a.rule,a.peak_severity,a.opened_at,a.last_seen_at,a.resolved_at,n.event_key,n.alert_id,n.destination_alias,n.safe_payload,n.state,n.sent_at,
 r.id,r.observed_at,r.report,verified_day
 FROM metric_snapshots s,metric_hourly h,alerts a,notification_logs n,security_reports r,settings LIMIT 0`
	case jobsFile:
		query = "SELECT source,scheduled_at,report FROM maintenance_runs LIMIT 0"
	case authFile, productionAuth:
		if name == productionAuth {
			if err := db.QueryRowContext(ctx, "SELECT count(*)=1 FROM web_identity WHERE id=1 AND origin LIKE 'https://%'").Scan(&ok); err != nil || !ok {
				return invalid
			}
		}
		if err := db.QueryRowContext(ctx, "SELECT count(*)=1 AND length(id)>0 FROM owner").Scan(&ok); err != nil || !ok {
			return invalid
		}
		query = "SELECT owner.id,credential,sessions.digest,event,at,registration,auth_invitations.expires FROM owner,passkeys,sessions,audit_logs,auth_invitations,auth_challenges LIMIT 0"
	default:
		return invalid
	}
	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return err
	}
	defer rows.Close()
	rows.Next()
	return rows.Err()
}

func checkFile(ctx context.Context, path string, c config) error {
	db, err := open(path, "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	return verify(ctx, db, filepath.Base(path), c)
}

// VACUUM INTO takes a consistent SQLite read snapshot including committed WAL pages.
func snapshot(ctx context.Context, dir, tmp, name string, c config, w *tar.Writer) error {
	db, err := open(filepath.Join(dir, name), "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	path := filepath.Join(tmp, name)
	if _, err = db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return err
	}
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	if err = checkFile(ctx, path, c); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if err = w.WriteHeader(&tar.Header{Name: name, Size: info.Size(), Mode: 0600}); err != nil {
		return err
	}
	_, err = io.Copy(w, f)
	return err
}

func archive(ctx context.Context, dir, tmp string, c config, out io.Writer) error {
	recipient, err := age.ParseX25519Recipient(c.key)
	if err != nil {
		return err
	}
	enc, err := age.Encrypt(out, recipient)
	if err != nil {
		return err
	}
	tw := tar.NewWriter(enc)
	for _, name := range c.files() {
		if err = snapshot(ctx, dir, tmp, name, c, tw); err != nil {
			return err
		}
	}
	if err = tw.Close(); err != nil {
		return err
	}
	return enc.Close()
}

var daily = regexp.MustCompile(`^monitor-[0-9]{4}-[0-9]{2}-[0-9]{2}\.tar\.age$`)

func rotate(dest, published string) error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	kept := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if !daily.MatchString(e.Name()) || !e.Type().IsRegular() {
			continue
		}
		if e.Name() > published {
			return errors.New("unexpected future archive")
		}
		kept++
		if kept > 7 {
			if err = os.Remove(filepath.Join(dest, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func transfer(ctx context.Context, dest, date string, src io.Reader, digest [32]byte) error {
	f, err := os.CreateTemp(dest, ".incoming-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	r, err := os.Open(f.Name())
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(h, r)
	if err = errors.Join(err, r.Close(), ctx.Err()); err != nil {
		return err
	}
	if [32]byte(h.Sum(nil)) != digest {
		return errors.New("transfer mismatch")
	}
	d, err := os.Open(dest)
	if err != nil {
		return err
	}
	defer d.Close()
	name := "monitor-" + date + ".tar.age"
	target := filepath.Join(dest, name)
	// Preserve today's previous inode until publication and rotation succeed.
	previous := f.Name() + ".previous"
	err = os.Link(target, previous)
	replacing := err == nil
	if !replacing && !os.IsNotExist(err) {
		return err
	}
	if err = os.Rename(f.Name(), target); err != nil {
		if replacing {
			os.Remove(previous)
		}
		return err
	}
	if err = d.Sync(); err == nil {
		err = rotate(dest, name)
	}
	if replacing {
		if err != nil {
			return errors.Join(err, os.Rename(previous, target))
		}
		return os.Remove(previous)
	}
	return err
}

func backup(ctx context.Context, dir, dest string, c config, now time.Time) error {
	a, _ := os.Stat(dir)
	b, err := os.Stat(dest)
	if err != nil || !private(dest) || os.SameFile(a, b) {
		return invalid
	}
	tmp, err := os.MkdirTemp(dir, ".snapshot-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	f, err := os.CreateTemp(tmp, "encrypted-")
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if err = archive(ctx, dir, tmp, c, io.MultiWriter(f, h)); err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	return transfer(ctx, dest, day(now), f, [32]byte(h.Sum(nil)))
}
