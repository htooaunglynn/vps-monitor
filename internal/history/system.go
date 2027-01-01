package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

type DiskPolicy struct {
	Mount    string `toml:"mount"`
	Warning  int64  `toml:"warning_above_percent"`
	Critical int64  `toml:"critical_above_percent"`
	Recovery int64  `toml:"recover_at_or_below_percent"`
}

func (p DiskPolicy) Valid() bool {
	return p.Mount == "/" && 0 <= p.Recovery && p.Recovery < p.Warning && p.Warning < p.Critical && p.Critical <= 100
}

// Compare bytes against floor(capacity * percent / 100) without overflow.
// Only a new observation drives a transition. Missing samples do nothing.
func (p DiskPolicy) transition(peak string, used, capacity int64) (string, string) {
	above := func(percent int64) bool { return used > capacity/100*percent+capacity%100*percent/100 }
	switch {
	case peak != "" && !above(p.Recovery):
		return "", "resolved"
	case peak != "critical" && above(p.Critical):
		return "critical", "critical"
	case peak == "" && above(p.Warning):
		return "warning", "warning"
	default:
		return peak, ""
	}
}

type Sample struct {
	Version                      int
	Server, Source, Mount        string
	Observed                     time.Time
	CPU                          float64
	Total, Available, Used, Free int64
}

var (
	ErrConflict = errors.New("occupied system slot")
	ErrSample   = errors.New("invalid system measurement")
	ErrScope    = errors.New("unauthorized measurement scope")
)

type SystemStore struct {
	db     *sql.DB
	server string
	policy DiskPolicy
}

func (s *SystemStore) Close() error { return s.db.Close() }

func (m Sample) Validate(server, mount string, now time.Time) error {
	if m.Server != server || m.Source != "system" || m.Mount != mount {
		return ErrScope
	}
	age := now.Sub(m.Observed)
	if m.Version != 1 || m.Observed.Location() != time.UTC || age < -time.Minute || age > 15*time.Minute ||
		math.IsNaN(m.CPU) || m.CPU < 0 || m.CPU > 100 || m.Total <= 0 || m.Available < 0 || m.Available > m.Total ||
		m.Used < 0 || m.Free < 0 || m.Used > math.MaxInt64-m.Free || m.Used+m.Free == 0 {
		return ErrSample
	}
	return nil
}

func (s *SystemStore) Accept(ctx context.Context, m Sample, now time.Time) error {
	return s.AcceptWithTrends(ctx, m, now, Trends{})
}

func (s *SystemStore) AcceptWithTrends(ctx context.Context, m Sample, now time.Time, trends Trends) error {
	if err := m.Validate(s.server, s.policy.Mount, now); err != nil {
		return err
	}
	slot := m.Observed.Truncate(5 * time.Minute).Unix()
	observed := m.Observed.Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO metric_snapshots(server_id,source,mount,slot_utc,observed_at,received_at,
 cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes)
 VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(slot_utc,server_id,source,mount) DO NOTHING`,
		m.Server, m.Source, m.Mount, slot, observed, now.Unix(), m.CPU, m.Total, m.Available, m.Used, m.Free)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT observed_at IS ? AND cpu_percent=? AND memory_total_bytes=? AND
 memory_available_bytes=? AND disk_used_bytes=? AND disk_available_bytes=? FROM metric_snapshots
 WHERE slot_utc=? AND server_id=? AND source=? AND mount=?`, observed, m.CPU, m.Total, m.Available, m.Used, m.Free, slot, m.Server, m.Source, m.Mount).Scan(&same)
		if err != nil {
			return err
		}
		if !same {
			return ErrConflict
		}
		return nil
	}
	if err := trends.save(ctx, tx, m, slot); err != nil {
		return err
	}
	var newer bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM metric_snapshots WHERE
 server_id=? AND source=? AND mount=? AND slot_utc>?)`, m.Server, m.Source, m.Mount, slot).Scan(&newer)
	if err != nil {
		return err
	}
	if !newer && now.Sub(m.Observed) < 15*time.Minute {
		if err = s.streak(ctx, tx, "system", "CPU", m.Observed, m.CPU, m.CPU > 90, m.CPU <= 85, false); err != nil {
			return err
		}
		mem := 100 * float64(m.Total-m.Available) / float64(m.Total)
		// Available <10% or >=15%, without multiplying large byte counts.
		high := m.Available <= (m.Total-1)/10
		low := m.Available >= m.Total/20*3+(m.Total%20*3+19)/20
		if err = s.streak(ctx, tx, "system", "Memory", m.Observed, mem, high, low, false); err != nil {
			return err
		}
		if err = s.disk(ctx, tx, m); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SystemStore) disk(ctx context.Context, tx *sql.Tx, m Sample) error {
	var id int64
	var peak string
	err := tx.QueryRowContext(ctx, `SELECT id,peak_severity FROM alerts WHERE server_id=? AND source='system'
 AND rule='disk' AND subject='/' AND resolved_at IS NULL`, s.server).Scan(&id, &peak)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	capacity := m.Used + m.Free
	next, event := s.policy.transition(peak, m.Used, capacity)
	value := 100 * float64(m.Used) / float64(capacity)
	stamp := m.Observed.Unix()
	if peak == "" {
		if event == "" {
			return nil
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO alerts(server_id,source,rule,subject,peak_severity,opened_at,last_seen_at,last_value)
 VALUES(?,'system','disk','/',?,?,?,?) RETURNING id`, s.server, next, stamp, stamp, value).Scan(&id)
	} else {
		var resolved any
		if event == "resolved" {
			resolved = stamp
			next = peak
		}
		_, err = tx.ExecContext(ctx, "UPDATE alerts SET peak_severity=?,last_seen_at=?,last_value=?,resolved_at=? WHERE id=?", next, stamp, value, resolved, id)
	}
	if err == nil && event == "critical" {
		_, err = tx.ExecContext(ctx, "UPDATE alerts SET critical_at=? WHERE id=?", stamp, id)
	}
	if err != nil || event == "" {
		return err
	}
	key := fmt.Sprintf("%s/disk/%d/%s", s.server, id, event)
	message := fmt.Sprintf("%s disk / %s at %s, %.2f%% used. Check root filesystem usage.", s.server, event, m.Observed.In(yangon).Format("2006-01-02 15:04:05 MMT"), value)
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_logs(event_key,alert_id,destination_alias,safe_payload,state)
 VALUES(?,?,'incident',?,'pending')`, key, id, message)
	return err
}

// Keep the shared v1 maintenance format. Track additive system-writer
// migrations in the singleton settings row. Legacy observation times are unknown.
const systemV1 = `
ALTER TABLE metric_snapshots ADD COLUMN observed_at TEXT;
ALTER TABLE metric_snapshots ADD COLUMN received_at INTEGER;
CREATE INDEX system_history ON metric_snapshots(server_id,source,mount,slot_utc);
ALTER TABLE alerts ADD COLUMN server_id TEXT;
ALTER TABLE alerts ADD COLUMN source TEXT;
ALTER TABLE alerts ADD COLUMN subject TEXT;
ALTER TABLE alerts ADD COLUMN last_value REAL;
CREATE UNIQUE INDEX disk_open ON alerts(server_id,source,rule,subject) WHERE rule='disk' AND resolved_at IS NULL;
ALTER TABLE settings ADD COLUMN system_version INTEGER NOT NULL DEFAULT 1;
ALTER TABLE settings ADD COLUMN system_started INTEGER;`

func OpenSystem(ctx context.Context, path, server string, p DiskPolicy, now time.Time) (*SystemStore, error) {
	if !filepath.IsAbs(path) || !private(filepath.Dir(path)) || server == "" || !p.Valid() {
		return nil, invalid
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		if err = f.Close(); err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	db, err := open(path, "rw")
	if err != nil {
		return nil, err
	}
	if err = migrateSystem(ctx, db, now); err != nil {
		db.Close()
		return nil, err
	}
	return &SystemStore{db, server, p}, nil
}

func migrateSystem(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	switch version {
	case 0:
		var objects int
		if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema").Scan(&objects); err != nil || objects != 0 {
			return invalid
		}
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO settings VALUES(1,'vps-monitor-v1','',0,0,NULL)"); err != nil {
			return err
		}
	case 1:
	default:
		return invalid
	}
	var migrated bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM pragma_table_info('settings') WHERE name='system_version')").Scan(&migrated); err != nil {
		return err
	}
	if !migrated {
		if _, err = tx.ExecContext(ctx, systemV1); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE settings SET system_started=?", now.Unix()); err != nil {
			return err
		}
	}
	if err = tx.QueryRowContext(ctx, "SELECT system_version FROM settings WHERE id=1 AND marker='vps-monitor-v1'").Scan(&version); err != nil {
		return invalid
	}
	switch version {
	case 1:
		if _, err = tx.ExecContext(ctx, deliveryMigration); err != nil {
			return err
		}
		fallthrough
	case 2:
		if _, err = tx.ExecContext(ctx, signalsMigration); err != nil {
			return err
		}
	case 3:
	default:
		return invalid
	}
	return tx.Commit()
}

// Cleanup processes at most one batch per category. Stores enrolled in
// verified backup remain exclusively under the existing guarded prune job.
func (s *SystemStore) Cleanup(ctx context.Context, now time.Time) error {
	var enrolled bool
	if err := s.db.QueryRowContext(ctx, "SELECT recipient!='' FROM settings WHERE id=1").Scan(&enrolled); err != nil || enrolled {
		return err
	}
	if _, err := aggregate(ctx, s.db, now.UTC().AddDate(0, 0, -30).Unix()); err != nil {
		return err
	}
	for _, q := range []struct {
		days int
		sql  string
	}{
		{30, expireObservations},
		{90, "DELETE FROM notification_logs WHERE rowid IN (SELECT rowid FROM notification_logs WHERE state='sent' AND sent_at<? LIMIT 500)"},
		{365, "DELETE FROM metric_hourly WHERE rowid IN (SELECT rowid FROM metric_hourly WHERE hour_utc+3600<=? LIMIT 500)"},
	} {
		if _, err := s.db.ExecContext(ctx, q.sql, now.UTC().AddDate(0, 0, -q.days).Unix()); err != nil {
			return err
		}
	}
	return nil
}
