package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"
)

// Fold only expiring slots. A UTC hour split by the cutoff can receive its
// remaining slots on the next run, without averaging two partial averages.
const fold = `
WITH readings AS (
 SELECT slot_utc-slot_utc%3600 AS hour,server_id,source,mount,
 cpu_percent AS cpu,100.0*(memory_total_bytes-memory_available_bytes)/memory_total_bytes AS memory,
 100.0*disk_used_bytes/(disk_used_bytes+disk_available_bytes) AS disk
 FROM metric_snapshots WHERE rowid IN (SELECT id FROM batch)
), values_by_metric AS (
 SELECT hour,server_id,source,mount,'cpu_percent' AS metric,cpu AS value FROM readings
 UNION ALL SELECT hour,server_id,source,mount,'memory_percent',memory FROM readings
 UNION ALL SELECT hour,server_id,source,mount,'disk_percent',disk FROM readings
)
INSERT INTO metric_hourly
 SELECT hour,server_id,source,mount,metric,count(*),min(value),max(value),sum(value)
 FROM values_by_metric GROUP BY hour,server_id,source,mount,metric
 ON CONFLICT(hour_utc,server_id,source,mount,metric) DO UPDATE SET
 samples=samples+excluded.samples,minimum=min(minimum,excluded.minimum),
 maximum=max(maximum,excluded.maximum),total=total+excluded.total`

func aggregate(ctx context.Context, db *sql.DB, cut int64) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "CREATE TEMP TABLE IF NOT EXISTS batch(id INTEGER PRIMARY KEY); DELETE FROM batch"); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO batch SELECT rowid FROM metric_snapshots WHERE slot_utc<? ORDER BY slot_utc LIMIT 500", cut)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, `CREATE TEMP TABLE IF NOT EXISTS expected AS SELECT * FROM metric_hourly WHERE 0;
 DELETE FROM expected;
 INSERT INTO expected
 SELECT s.slot_utc-s.slot_utc%3600 AS bucket,s.server_id,s.source,s.mount,m.column1,
 count(*)+coalesce(h.samples,0),0,0,0
 FROM metric_snapshots s CROSS JOIN (VALUES('cpu_percent'),('memory_percent'),('disk_percent')) m
 LEFT JOIN metric_hourly h ON h.hour_utc=s.slot_utc-s.slot_utc%3600 AND h.server_id=s.server_id
 AND h.source=s.source AND h.mount=s.mount AND h.metric=m.column1
 WHERE s.rowid IN (SELECT id FROM batch) GROUP BY bucket,s.server_id,s.source,s.mount,m.column1`); err != nil {
		return false, err
	}
	if _, err = tx.ExecContext(ctx, fold); err != nil {
		return false, err
	}
	var mismatch bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM expected e LEFT JOIN metric_hourly h
 USING(hour_utc,server_id,source,mount,metric) WHERE h.samples IS NOT e.samples)`).Scan(&mismatch); err != nil || mismatch {
		return false, invalid
	}
	res, err = tx.ExecContext(ctx, "DELETE FROM metric_snapshots WHERE rowid IN (SELECT id FROM batch)")
	if err != nil {
		return false, err
	}
	if deleted, err := res.RowsAffected(); err != nil || deleted != n {
		return false, invalid
	}
	return true, tx.Commit()
}

func expire(ctx context.Context, db *sql.DB, stmt string, cut int64) error {
	for {
		res, err := db.ExecContext(ctx, stmt, cut)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil || n < 500 {
			return err
		}
	}
}

const expireObservations = "DELETE FROM observations WHERE rowid IN (SELECT rowid FROM observations WHERE slot<? LIMIT 500)"

func prune(ctx context.Context, dir string, db *sql.DB, c config, now time.Time) error {
	var allowed bool
	if err := db.QueryRowContext(ctx, `SELECT verified_day IS ? AND NOT EXISTS(SELECT 1 FROM alerts WHERE rule='backup' AND resolved_at IS NULL) FROM settings`, day(now)).Scan(&allowed); err != nil || !allowed {
		return invalid
	}
	for _, name := range c.files() {
		if err := checkFile(ctx, filepath.Join(dir, name), c); err != nil {
			return err
		}
	}
	for {
		more, err := aggregate(ctx, db, now.AddDate(0, 0, -30).Unix())
		if err != nil {
			return err
		}
		if !more {
			break
		}
	}
	year := now.AddDate(0, 0, -365).Unix()
	if cVersion(ctx, db) == 3 {
		if err := expire(ctx, db, expireObservations, now.AddDate(0, 0, -30).Unix()); err != nil {
			return err
		}
	}
	if err := expire(ctx, db, "DELETE FROM notification_logs WHERE rowid IN (SELECT rowid FROM notification_logs WHERE state='sent' AND sent_at<? LIMIT 500)", now.AddDate(0, 0, -90).Unix()); err != nil {
		return err
	}
	for _, stmt := range []string{
		"DELETE FROM metric_hourly WHERE rowid IN (SELECT rowid FROM metric_hourly WHERE hour_utc+3600<=? LIMIT 500)",
		"DELETE FROM security_reports WHERE id IN (SELECT id FROM security_reports WHERE observed_at<? LIMIT 500)",
		"DELETE FROM alerts WHERE id IN (SELECT id FROM alerts a WHERE resolved_at<? AND NOT EXISTS(SELECT 1 FROM notification_logs WHERE alert_id=a.id AND state!='sent') LIMIT 500)",
	} {
		if err := expire(ctx, db, stmt, year); err != nil {
			return err
		}
	}
	for _, name := range c.files()[1:] {
		other, err := open(filepath.Join(dir, name), "rw")
		if err != nil {
			return err
		}
		stmt := "DELETE FROM maintenance_runs WHERE (source,scheduled_at) IN (SELECT source,scheduled_at FROM maintenance_runs WHERE scheduled_at<? LIMIT 500)"
		if name == authFile || name == productionAuth {
			stmt = "DELETE FROM audit_logs WHERE id IN (SELECT id FROM audit_logs WHERE at<? LIMIT 500)"
		}
		err = expire(ctx, other, stmt, year)
		other.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
