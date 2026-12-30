package database

import (
	"context"
	"database/sql"
	"time"

	"vps-monitor/internal/metrics"
)

type Failure struct {
	ID       int64  `json:"id"`
	Attempts int    `json:"attempts"`
	Code     string `json:"error_code"`
}

type Status struct {
	Failed        []Failure  `json:"failed_deliveries"`
	DiskPercent   *float64   `json:"disk_percent"`
	MemoryPercent *float64   `json:"memory_percent"`
	ServerID      string     `json:"server_id"`
	LastObserved  *time.Time `json:"last_observed_at"`
	LastAccepted  *time.Time `json:"last_accepted_at"`
	System        string     `json:"system"`
	Active        []Incident `json:"active_incidents"`
	Pending       int        `json:"pending_deliveries"`
}

type Incident struct {
	Rule    string  `json:"rule"`
	Subject string  `json:"subject"`
	Peak    string  `json:"peak_severity"`
	Value   float64 `json:"last_value"`
}

func LocalStatus(ctx context.Context, db *sql.DB, server string, now time.Time) (Status, error) {
	st := Status{ServerID: server, System: "no_data", Active: []Incident{}, Failed: []Failure{}}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return st, err
	}
	defer tx.Rollback()
	var observed int64
	var received sql.NullInt64
	var m metrics.Sample
	err = tx.QueryRowContext(ctx, `SELECT max(received_at),
 (SELECT count(*) FROM notification_logs WHERE state IN ('pending','leased','retry'))
 FROM metric_snapshots WHERE server_id=? AND source='system'`, server).Scan(&received, &st.Pending)
	if err != nil {
		return st, err
	}
	if received.Valid {
		err = tx.QueryRowContext(ctx, `SELECT observed_at,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes
 FROM metric_snapshots WHERE server_id=? AND source='system' AND mount='/' ORDER BY slot_utc DESC LIMIT 1`, server).
			Scan(&observed, &m.MemoryTotal, &m.MemoryAvailable, &m.DiskUsed, &m.DiskAvailable)
		if err != nil {
			return st, err
		}
		memory, disk := m.MemoryPercent(), m.DiskPercent()
		st.MemoryPercent, st.DiskPercent = &memory, &disk
		at, accepted := time.Unix(0, observed).UTC(), time.Unix(0, received.Int64).UTC()
		st.LastObserved, st.LastAccepted = &at, &accepted
		st.System = "fresh"
		if now.Sub(at) >= 15*time.Minute {
			st.System = "stale"
		}
	}
	rows, err := tx.QueryContext(ctx, "SELECT rule,subject,peak_severity,last_value FROM alerts WHERE server_id=? AND resolved_at IS NULL ORDER BY id", server)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var i Incident
		if err := rows.Scan(&i.Rule, &i.Subject, &i.Peak, &i.Value); err != nil {
			return st, err
		}
		st.Active = append(st.Active, i)
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	failures, err := tx.QueryContext(ctx, "SELECT id,attempts,coalesce(last_error_code,'unknown') FROM notification_logs WHERE state='failed' ORDER BY id DESC LIMIT 20")
	if err != nil {
		return st, err
	}
	defer failures.Close()
	for failures.Next() {
		var f Failure
		if err := failures.Scan(&f.ID, &f.Attempts, &f.Code); err != nil {
			return st, err
		}
		st.Failed = append(st.Failed, f)
	}
	return st, failures.Err()
}

// Cleanup expires at most one batch per table. Pending work and incidents are never eligible.
func Cleanup(ctx context.Context, db *sql.DB, now time.Time) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `DELETE FROM metric_snapshots WHERE id IN
 (SELECT id FROM metric_snapshots WHERE observed_at < ? ORDER BY observed_at LIMIT 100)`, now.Add(-30*24*time.Hour).UnixNano())
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notification_logs WHERE id IN
 (SELECT id FROM notification_logs WHERE state IN ('sent','skipped') AND COALESCE(completed_at,sent_at) < ?
 ORDER BY COALESCE(completed_at,sent_at) LIMIT 100)`, now.Add(-90*24*time.Hour).UnixNano())
	if err != nil {
		return err
	}
	return tx.Commit()
}
