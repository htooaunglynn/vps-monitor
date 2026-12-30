package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"vps-monitor/internal/metrics"
)

// QueueDaily catches up today's trigger without shifting the report window.
func (d *Dispatcher) QueueDaily(ctx context.Context, server string, now time.Time) error {
	loc, err := time.LoadLocation("Asia/Yangon")
	if err != nil {
		return err
	}
	local := now.In(loc)
	end := time.Date(local.Year(), local.Month(), local.Day(), 8, 0, 0, 0, loc)
	if now.Before(end) {
		return nil
	}
	key := server + "/daily/" + end.Format("2006-01-02")
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM notification_logs WHERE event_key=? AND destination_alias=?)", key, Daily).Scan(&exists); err != nil || exists {
		return err
	}
	text, err := summary(ctx, tx, server, end)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]string{"summary": text})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE notification_logs SET state='skipped',completed_at=?,next_attempt_at=NULL,lease_until=NULL
 WHERE destination_alias=? AND state IN ('pending','retry','leased') AND event_key>=? AND event_key<?`, now.UnixNano(), Daily, server+"/daily/", key)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state,next_attempt_at)
 VALUES(?,?,?,'pending',?)`, key, Daily, string(data), now.UnixNano())
	if err != nil {
		return err
	}
	return tx.Commit()
}

func summary(ctx context.Context, tx *sql.Tx, server string, end time.Time) (string, error) {
	start := end.Add(-24 * time.Hour)
	rows, err := tx.QueryContext(ctx, `SELECT observed_at,cpu_percent,memory_total_bytes,memory_available_bytes,disk_used_bytes,disk_available_bytes
 FROM metric_snapshots WHERE server_id=? AND source='system' AND mount='/' AND observed_at>=? AND observed_at<? ORDER BY observed_at`,
		server, start.UnixNano(), end.UnixNano())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var n int
	var observed int64
	var m metrics.Sample
	var cpu, memory, disk float64
	for rows.Next() {
		if err := rows.Scan(&observed, &m.CPU, &m.MemoryTotal, &m.MemoryAvailable, &m.DiskUsed, &m.DiskAvailable); err != nil {
			return "", err
		}
		n++
		cpu = max(cpu, m.CPU)
		memory = max(memory, m.MemoryPercent())
		disk = max(disk, m.DiskPercent())
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	const layout = "2006-01-02 15:04"
	text := fmt.Sprintf("[mock] %s | %s to %s MMT\n%d/288 samples, %d gaps", server, start.Format(layout), end.Format(layout), n, 288-n)
	if n == 0 {
		text += "\nNo data"
	} else {
		text += fmt.Sprintf("\nAge at cutoff %s | Latest / peak\nCPU %.2f%% / %.2f%% | Memory %.2f%% / %.2f%% | Disk %.2f%% / %.2f%%",
			end.Sub(time.Unix(0, observed)).Truncate(time.Second), m.CPU, cpu, m.MemoryPercent(), memory, m.DiskPercent(), disk)
	}
	var severity string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(max(peak_severity),'none') FROM alerts
 WHERE server_id=? AND source='system' AND rule='disk' AND subject='/' AND resolved_at IS NULL`, server).Scan(&severity)
	if err != nil {
		return "", err
	}
	return text + "\nOpen disk incident now: " + severity, nil
}
