package history

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"

	"vps-monitor/internal/monitor"
)

type Incident struct {
	Rule  string   `json:"rule"`
	Peak  string   `json:"peak_severity"`
	Value *float64 `json:"last_value_percent,omitempty"`
}
type Status struct {
	Server       string     `json:"server_id"`
	LastObserved *time.Time `json:"last_observed_at"`
	LastReceived *time.Time `json:"last_received_at"`
	Freshness    string     `json:"system_freshness"`
	CPU          *float64   `json:"cpu_percent"`
	Memory       *float64   `json:"memory_percent"`
	Disk         *float64   `json:"disk_percent"`
	Active       []Incident `json:"active_incidents"`
	Pending      int        `json:"pending_deliveries"`
	ReportEnd    time.Time  `json:"last_report_end"`
	ReportState  string     `json:"last_report_state"`
	ReportSent   *time.Time `json:"last_report_sent_at"`
	Slots        int        `json:"last_report_slots"`
}

func SystemStatus(ctx context.Context, path, server string, now time.Time) (Status, error) {
	v := Status{Server: server, Active: []Incident{}, Freshness: "waiting"}
	if !filepath.IsAbs(path) || !private(filepath.Dir(path)) {
		return v, invalid
	}
	db, err := open(path, "ro")
	if err != nil {
		return v, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return v, err
	}
	defer tx.Rollback()
	var started int64
	if err = tx.QueryRowContext(ctx, "SELECT system_started FROM settings WHERE id=1 AND system_version IN (1,2,3)").Scan(&started); err != nil {
		return v, err
	}
	if now.Sub(time.Unix(started, 0)) >= 15*time.Minute {
		v.Freshness = "no_data"
	}
	var observed string
	var received int64
	err = tx.QueryRowContext(ctx, `SELECT observed_at,received_at,cpu_percent,100.0*(memory_total_bytes-memory_available_bytes)/memory_total_bytes,
 100.0*disk_used_bytes/(disk_used_bytes+disk_available_bytes) FROM metric_snapshots
 WHERE server_id=? AND source='system' AND mount='/' AND observed_at IS NOT NULL ORDER BY slot_utc DESC LIMIT 1`, server).Scan(&observed, &received, &v.CPU, &v.Memory, &v.Disk)
	if err == nil {
		t, err := time.Parse(time.RFC3339Nano, observed)
		if err != nil {
			return v, err
		}
		receipt := time.Unix(received, 0).UTC()
		v.LastObserved = &t
		v.LastReceived = &receipt
		v.Freshness = "fresh"
		if now.Sub(t) >= 15*time.Minute {
			v.Freshness = "stale"
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return v, err
	}
	end := monitor.Cutoff(now)
	v.ReportEnd = end.UTC()
	var sent sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT state,sent_at FROM notification_logs WHERE event_key=? AND destination_alias='daily'", server+"/daily/"+day(end)).Scan(&v.ReportState, &sent)
	if errors.Is(err, sql.ErrNoRows) {
		v.ReportState = "missing"
	} else if err != nil {
		return v, err
	} else if sent.Valid {
		at := time.Unix(sent.Int64, 0).UTC()
		v.ReportSent = &at
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*),(SELECT count(*) FROM notification_logs WHERE state='pending') FROM metric_snapshots
 WHERE server_id=? AND source='system' AND mount='/' AND observed_at IS NOT NULL AND slot_utc>=? AND slot_utc<?`, server, end.Add(-24*time.Hour).Unix(), end.Unix()).Scan(&v.Slots, &v.Pending)
	if err != nil {
		return v, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT rule,peak_severity,CASE WHEN rule IN ('disk','sustained load') THEN last_value END FROM alerts WHERE resolved_at IS NULL AND (server_id=? OR rule='backup') ORDER BY id", server)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var i Incident
		if err = rows.Scan(&i.Rule, &i.Peak, &i.Value); err != nil {
			return v, err
		}
		v.Active = append(v.Active, i)
	}
	return v, rows.Err()
}
