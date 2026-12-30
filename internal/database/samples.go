package database

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"vps-monitor/internal/alerts"
	"vps-monitor/internal/metrics"
)

type Store struct {
	DB          *sql.DB
	Thresholds  alerts.DiskThresholds
	Destination string
}

func (s Store) Save(ctx context.Context, m metrics.Sample, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	slot := m.ObservedAt.UTC().Truncate(5 * time.Minute).UnixNano()
	var latest sql.NullInt64
	err = tx.QueryRowContext(ctx, `SELECT max(slot_utc) FROM metric_snapshots
 WHERE server_id=? AND source=? AND mount=?`, m.ServerID, m.Source, m.Mount).Scan(&latest)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO metric_snapshots
 (server_id,source,slot_utc,observed_at,received_at,cpu_percent,memory_total_bytes,memory_available_bytes,mount,disk_used_bytes,disk_available_bytes)
 VALUES(?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(server_id,source,slot_utc,mount) DO NOTHING`,
		m.ServerID, m.Source, slot, m.ObservedAt.UnixNano(), now.UnixNano(), m.CPU, m.MemoryTotal, m.MemoryAvailable, m.Mount, m.DiskUsed, m.DiskAvailable)
	if err != nil {
		return err
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		var same bool
		err = tx.QueryRowContext(ctx, `SELECT observed_at=? AND cpu_percent=? AND memory_total_bytes=? AND memory_available_bytes=? AND disk_used_bytes=? AND disk_available_bytes=?
 FROM metric_snapshots WHERE server_id=? AND source=? AND slot_utc=? AND mount=?`,
			m.ObservedAt.UnixNano(), m.CPU, m.MemoryTotal, m.MemoryAvailable, m.DiskUsed, m.DiskAvailable, m.ServerID, m.Source, slot, m.Mount).Scan(&same)
		if err != nil {
			return err
		}
		if !same {
			return metrics.ErrConflict
		}
		return nil
	}
	if (!latest.Valid || slot > latest.Int64) && now.Sub(m.ObservedAt) < 15*time.Minute {
		if err := s.updateIncident(ctx, tx, m, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s Store) updateIncident(ctx context.Context, tx *sql.Tx, m metrics.Sample, now time.Time) error {
	var id int64
	var state alerts.DiskState
	err := tx.QueryRowContext(ctx, `SELECT id,peak_severity FROM alerts
 WHERE server_id=? AND source=? AND rule='disk' AND subject=? AND resolved_at IS NULL`, m.ServerID, m.Source, m.Mount).Scan(&id, &state.Peak)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	reading := alerts.DiskReading{ObservedAt: m.ObservedAt, Percent: m.DiskPercent()}
	next, event, err := s.Thresholds.Evaluate(now, state, &reading)
	if err != nil {
		return err
	}
	at := m.ObservedAt.UnixNano()
	if id == 0 && next.Peak != alerts.Clear {
		err = tx.QueryRowContext(ctx, `INSERT INTO alerts(server_id,source,rule,subject,peak_severity,opened_at,last_seen_at,last_value)
 VALUES(?,?,'disk',?,?,?,?,?) RETURNING id`, m.ServerID, m.Source, m.Mount, next.Peak, at, at, reading.Percent).Scan(&id)
	} else if id != 0 {
		peak := next.Peak
		var resolved any
		if event == alerts.Recover {
			resolved = at
			peak = state.Peak
		}
		_, err = tx.ExecContext(ctx, `UPDATE alerts SET peak_severity=?,last_seen_at=?,last_value=?,resolved_at=? WHERE id=?`, peak, at, reading.Percent, resolved, id)
	}
	if err != nil || event == alerts.NoEvent {
		return err
	}
	prefix := fmt.Sprintf("%s/disk/%d/", m.ServerID, id)
	if event == alerts.Recover {
		// The hourly extension ends immediately on resolution, unblocking recovery.
		_, err = tx.ExecContext(ctx, `UPDATE notification_logs SET state='failed',next_attempt_at=NULL
 WHERE alert_id=? AND attempts>=5 AND state='retry'`, id)
		if err != nil {
			return err
		}
	}
	if event == alerts.Escalate {
		_, err = tx.ExecContext(ctx, `UPDATE notification_logs SET state='skipped',completed_at=?,lease_until=NULL,next_attempt_at=NULL
 WHERE alert_id=? AND event_key=? AND sent_at IS NULL AND state!='skipped'`, now.UnixNano(), id, prefix+string(alerts.OpenWarning))
		if err != nil {
			return err
		}
	}
	payload, err := json.Marshal(map[string]any{"server_id": m.ServerID, "event": event, "observed_at": m.ObservedAt, "mount": m.Mount, "disk_percent": reading.Percent})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_logs(event_key,alert_id,destination_alias,safe_payload,state,next_attempt_at)
 VALUES(?,?,?,?,'pending',?)`, prefix+string(event), id, s.Destination, string(payload), now.UnixNano())
	return err
}
