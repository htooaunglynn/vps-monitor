package history

import (
	"context"
	"database/sql"
	"path/filepath"
	"time"

	"vps-monitor/internal/httpserver"
)

// Dashboard holds a read-only connection scoped to one host.
type Dashboard struct {
	db     *sql.DB
	server string
}

func OpenDashboard(ctx context.Context, path, server string) (*Dashboard, error) {
	if !filepath.IsAbs(path) || !private(filepath.Dir(path)) || server == "" {
		return nil, invalid
	}
	db, err := open(path, "ro")
	if err != nil {
		return nil, err
	}
	var version int
	if db.QueryRowContext(ctx, "SELECT system_version FROM settings WHERE id=1 AND marker='vps-monitor-v1'").Scan(&version) != nil || version != 3 {
		db.Close()
		return nil, invalid
	}
	return &Dashboard{db, server}, nil
}

func (d *Dashboard) Close() error { return d.db.Close() }

const metricQuery = `SELECT observed_at,cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes,swap_used,rx_rate,tx_rate
 FROM metric_snapshots WHERE server_id=? AND source='system' AND mount='/' AND observed_at IS NOT NULL`

func scanMetric(row interface{ Scan(...any) error }) (httpserver.Metric, error) {
	var m httpserver.Metric
	var at string
	err := row.Scan(&at, &m.CPU, &m.MemoryTotal, &m.MemoryAvailable, &m.DiskUsed, &m.DiskAvailable, &m.SwapUsed, &m.RXRate, &m.TXRate)
	if err == nil {
		m.ObservedAt, err = time.Parse(time.RFC3339Nano, at)
	}
	return m, err
}

func (d *Dashboard) Latest(ctx context.Context) (*httpserver.Metric, error) {
	m, err := scanMetric(d.db.QueryRowContext(ctx, metricQuery+" ORDER BY slot_utc DESC LIMIT 1", d.server))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &m, nil
}

func (d *Dashboard) Metrics(ctx context.Context, from, to time.Time, limit int) ([]httpserver.Metric, error) {
	if limit < 1 || limit > 2017 || !from.Before(to) || to.Sub(from) > 7*24*time.Hour {
		return nil, invalid
	}
	// Include the two partial slots, then compare exact observation timestamps.
	rows, err := d.db.QueryContext(ctx, metricQuery+" AND slot_utc>=? AND slot_utc<=? ORDER BY slot_utc LIMIT ?", d.server, from.Truncate(5*time.Minute).Unix(), to.Unix(), limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []httpserver.Metric
	for rows.Next() {
		m, err := scanMetric(rows)
		if err != nil {
			return nil, err
		}
		if !m.ObservedAt.Before(from) && m.ObservedAt.Before(to) {
			out = append(out, m)
			if len(out) == limit {
				break
			}
		}
	}
	return out, rows.Err()
}

func (d *Dashboard) Alerts(ctx context.Context, p httpserver.Page) ([]httpserver.Alert, error) {
	if p.Limit < 1 || p.Limit > 100 {
		return nil, invalid
	}
	rows, err := d.db.QueryContext(ctx, `SELECT id,rule,coalesce(subject,''),peak_severity,coalesce(last_value,0),opened_at,resolved_at
 FROM alerts WHERE (server_id=? OR rule='backup') AND (?=0 OR id<?) ORDER BY id DESC LIMIT ?`, d.server, p.BeforeID, p.BeforeID, p.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []httpserver.Alert
	for rows.Next() {
		var a httpserver.Alert
		var at int64
		var resolved sql.NullInt64
		if err := rows.Scan(&a.ID, &a.Rule, &a.Subject, &a.PeakSeverity, &a.LastValue, &at, &resolved); err != nil {
			return nil, err
		}
		a.OpenedAt = time.Unix(at, 0).UTC()
		a.Unit = "state"
		if a.Rule == "disk" || a.Rule == "sustained load" {
			a.Unit = "%"
		}
		if resolved.Valid {
			t := time.Unix(resolved.Int64, 0).UTC()
			a.ResolvedAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (d *Dashboard) Notifications(ctx context.Context, p httpserver.Page) ([]httpserver.Notification, error) {
	if p.Limit < 1 || p.Limit > 100 {
		return nil, invalid
	}
	rows, err := d.db.QueryContext(ctx, `SELECT n.rowid,n.state,n.attempts,n.sent_at FROM notification_logs n
 LEFT JOIN alerts a ON a.id=n.alert_id
 WHERE (a.server_id=? OR a.rule='backup' OR (n.destination_alias='daily' AND instr(n.event_key,?)=1))
 AND (?=0 OR n.rowid<?) ORDER BY n.rowid DESC LIMIT ?`, d.server, d.server+"/daily/", p.BeforeID, p.BeforeID, p.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []httpserver.Notification
	for rows.Next() {
		var n httpserver.Notification
		var sent sql.NullInt64
		if err := rows.Scan(&n.ID, &n.State, &n.Attempts, &sent); err != nil {
			return nil, err
		}
		if sent.Valid {
			t := time.Unix(sent.Int64, 0).UTC()
			n.SentAt = &t
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
