package maintenance

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"syscall"
	"time"

	_ "modernc.org/sqlite"
)

const maxBytes = 128 << 10

// Import is a local, single-host pull. No caller chooses a path or job.
func Import(ctx context.Context, now time.Time) ([]Status, error) {
	return reconcile(ctx, "/var/lib/vps-monitor-reports", "/var/lib/vps-monitor", 0, now)
}

func owned(info os.FileInfo, uid int) bool {
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == uid && info.Mode().Perm()&0022 == 0
}

func read(root *os.Root, j job, uid int, now time.Time) (snapshot, bool) {
	data, ok := readOwned(root, j.source+".json", uid)
	if !ok {
		return snapshot{}, false
	}
	return j.parse(data, now)
}

func readOwned(root *os.Root, name string, uid int) ([]byte, bool) {
	if root == nil {
		return nil, false
	}

	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !owned(info, uid) || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, false
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !owned(actual, uid) {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || len(data) > maxBytes {
		return nil, false
	}
	return data, true
}

func reconcile(ctx context.Context, src, dir string, uid int, now time.Time) ([]Status, error) {
	db, err := openStore(ctx, dir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	var root *os.Root
	if info, err := os.Lstat(src); err == nil && info.IsDir() && owned(info, uid) {
		root, _ = os.OpenRoot(src)
		if root != nil {
			defer root.Close()
		}
	}
	results := Schedule(now)
	for i, j := range jobs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		v := &results[i]
		v.Observed = now.UTC()
		s, ok := read(root, j, uid, now)
		if !ok {
			v.Reason = "invalid_or_missing"
		} else {
			err := save(ctx, db, j.source, s.Runs)
			if errors.Is(err, conflict) {
				v.Reason = "conflict"
			} else if err != nil {
				return nil, err
			}
		}
		var data []byte
		err := db.QueryRowContext(ctx, "SELECT report FROM maintenance_runs WHERE source=? AND scheduled_at<=? ORDER BY scheduled_at DESC LIMIT 1", j.source, v.Scheduled.Unix()).Scan(&data)
		if err == nil {
			if err := json.Unmarshal(data, &v.Latest); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if v.Reason == "" {
			v.evaluate(s)
		}
	}
	return results, nil
}

var conflict = errors.New("conflicting scheduled run")

func save(ctx context.Context, db *sql.DB, source string, runs []Run) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range runs {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `INSERT INTO maintenance_runs VALUES(?,?,?)
 ON CONFLICT(source,scheduled_at) DO NOTHING`, source, r.Scheduled.Unix(), string(b))
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			var same bool
			if err := tx.QueryRowContext(ctx, "SELECT report=? FROM maintenance_runs WHERE source=? AND scheduled_at=?", string(b), source, r.Scheduled.Unix()).Scan(&same); err != nil {
				return err
			}
			if !same {
				return conflict
			}
		}
	}
	return tx.Commit()
}

func openStore(ctx context.Context, dir string) (*sql.DB, error) {
	uid := os.Geteuid()
	unsafe := errors.New("unsafe maintenance storage")
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !owned(info, uid) || info.Mode().Perm() != 0700 {
		return nil, unsafe
	}
	path := filepath.Join(dir, "maintenance.sqlite")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err = f.Stat()
	f.Close()
	if err != nil || !info.Mode().IsRegular() || !owned(info, uid) || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return nil, unsafe
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=busy_timeout(1000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		if _, err := tx.ExecContext(ctx, `CREATE TABLE maintenance_runs(
 source TEXT NOT NULL, scheduled_at INTEGER NOT NULL, report TEXT NOT NULL,
 PRIMARY KEY(source,scheduled_at)) WITHOUT ROWID;
 PRAGMA user_version=1;`); err != nil {
			return err
		}
	case 1:
	default:
		return errors.New("unsupported maintenance schema")
	}
	return tx.Commit()
}

// Services reads only the administrator's bounded status summary.
type Services struct {
	At       time.Time `json:"observed_at"`
	SSH      string    `json:"ssh"`
	UFW      string    `json:"ufw"`
	Fail2ban string    `json:"fail2ban"`
}

func ReadServices(now time.Time) Services {
	const dir = "/var/lib/vps-monitor-reports"
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !owned(info, 0) {
		return Services{}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return Services{}
	}
	defer root.Close()
	data, ok := readOwned(root, "services.json", 0)
	if !ok {
		return Services{}
	}
	return parseServices(data, now)
}

func parseServices(data []byte, now time.Time) Services {
	var s Services
	if !fields(data, "observed_at", "ssh", "ufw", "fail2ban") || json.Unmarshal(data, &s) != nil || s.At.Location() != time.UTC || s.At.After(now) || now.Sub(s.At) >= 15*time.Minute {
		return Services{}
	}
	for _, v := range []string{s.SSH, s.Fail2ban} {
		switch v {
		case "active", "inactive", "failed", "unknown":
		default:
			return Services{}
		}
	}
	switch s.UFW {
	case "Status: active", "Status: inactive", "unknown":
	default:
		return Services{}
	}
	return s
}
