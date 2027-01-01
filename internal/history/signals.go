package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

const signalsMigration = `
ALTER TABLE metric_snapshots ADD COLUMN swap_used INTEGER;
ALTER TABLE metric_snapshots ADD COLUMN interface TEXT;
ALTER TABLE metric_snapshots ADD COLUMN rx_bytes INTEGER;
ALTER TABLE metric_snapshots ADD COLUMN tx_bytes INTEGER;
ALTER TABLE metric_snapshots ADD COLUMN rx_rate REAL;
ALTER TABLE metric_snapshots ADD COLUMN tx_rate REAL;
ALTER TABLE alerts ADD COLUMN reviewed_at INTEGER;
CREATE TABLE signal_state(server TEXT, source TEXT, subject TEXT, slot INTEGER NOT NULL, high INTEGER NOT NULL, low INTEGER NOT NULL, PRIMARY KEY(server,source,subject)) STRICT;
CREATE UNIQUE INDEX signal_open ON alerts(server_id,source,rule,subject) WHERE resolved_at IS NULL;
CREATE TABLE observations(server TEXT, source TEXT, slot INTEGER, data TEXT NOT NULL, PRIMARY KEY(server,source,slot)) STRICT;
UPDATE settings SET system_version=3;`

// Only advancing, fresh slots are passed here. Backfills cannot repair a streak.
func (s *SystemStore) streak(ctx context.Context, tx *sql.Tx, source, subject string, at time.Time, value float64, high, low, immediate bool) error {
	slot := at.Truncate(interval).Unix()
	var highs, lows int
	err := tx.QueryRowContext(ctx, `INSERT INTO signal_state(server,source,subject,slot,high,low) VALUES(?,?,?,?,?,?)
 ON CONFLICT(server,source,subject) DO UPDATE SET
 high=CASE WHEN excluded.high AND slot=excluded.slot-300 THEN min(3,high+1) ELSE excluded.high END,
 low=CASE WHEN excluded.low AND slot=excluded.slot-300 THEN min(2,low+1) ELSE excluded.low END,
 slot=excluded.slot RETURNING high,low`, s.server, source, subject, slot, high, low).Scan(&highs, &lows)
	if err != nil {
		return err
	}
	rule := "sustained load"
	if source == "users" {
		rule = "memory pressure"
	}
	return s.signal(ctx, tx, source, rule, subject, "warning", at, value, immediate || highs >= 3, lows >= 2)
}

// Only fixed internal rule names and subjects may enter the delivery payload.
func (s *SystemStore) signal(ctx context.Context, tx *sql.Tx, source, rule, subject, severity string, at time.Time, value float64, trigger, recovering bool) error {
	var id int64
	stamp := at.Unix()
	err := tx.QueryRowContext(ctx, "SELECT id FROM alerts WHERE server_id=? AND source=? AND rule=? AND subject=? AND resolved_at IS NULL", s.server, source, rule, subject).Scan(&id)
	event := severity
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if !trigger {
			return nil
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO alerts(server_id,source,rule,subject,peak_severity,opened_at,last_seen_at,last_value)
 VALUES(?,?,?,?,?,?,?,?) RETURNING id`, s.server, source, rule, subject, severity, stamp, stamp, value).Scan(&id)
	case err != nil:
		return err
	default:
		var resolved any
		if recovering {
			resolved = stamp
			event = "resolved"
		}
		_, err = tx.ExecContext(ctx, "UPDATE alerts SET last_seen_at=?,last_value=?,resolved_at=? WHERE id=?", stamp, value, resolved, id)
		if !recovering {
			return err
		}
	}
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%s/%s/%d/%s", s.server, source, id, event)
	text := fmt.Sprintf("%s %s %s %s at %s. Check the private dashboard.", s.server, subject, rule, event, at.In(yangon).Format("2006-01-02 15:04:05 MMT"))
	_, err = tx.ExecContext(ctx, "INSERT INTO notification_logs(event_key,alert_id,destination_alias,safe_payload,state) VALUES(?,?,'incident',?,'pending')", key, id, text)
	return err
}
