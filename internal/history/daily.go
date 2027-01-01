package history

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"vps-monitor/internal/monitor"
)

var yangon = time.FixedZone("Asia/Yangon", 6*3600+1800)

// QueueReport freezes the latest due window on the first timer invocation.
// A persistent timer can fire well after the scheduled cutoff.
func QueueReport(ctx context.Context, path, server, environment string, now time.Time) (string, error) {
	db, err := queueDB(path, "rw")
	if err != nil {
		return "", err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	end := monitor.Cutoff(now)
	key := server + "/daily/" + day(end)
	if err = skipOld(ctx, tx, end, now); err != nil {
		return "", err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM notification_logs WHERE event_key=?)", key).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		text, err := dailyText(ctx, tx, server, environment, end)
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO notification_logs(event_key,destination_alias,safe_payload,state,report_end)
 VALUES(?,'daily',?,'pending',?)`, key, text, end.Unix())
		if err != nil {
			return "", err
		}
	}
	return key, tx.Commit()
}

func dailyText(ctx context.Context, tx *sql.Tx, server, environment string, end time.Time) (string, error) {
	start := end.Add(-24 * time.Hour)
	rows, err := tx.QueryContext(ctx, `SELECT observed_at,cpu_percent,100.0*(memory_total_bytes-memory_available_bytes)/memory_total_bytes,
 100.0*disk_used_bytes/(disk_used_bytes+disk_available_bytes)
 FROM metric_snapshots WHERE server_id=? AND source='system' AND mount='/' AND observed_at IS NOT NULL
 AND slot_utc>=? AND slot_utc<? ORDER BY slot_utc`, server, start.Unix(), end.Unix())
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var latest time.Time
	var count int
	var cpu, mem, disk, pc, pm, pd float64
	for rows.Next() {
		var stamp string
		if err = rows.Scan(&stamp, &cpu, &mem, &disk); err != nil {
			return "", err
		}
		latest, err = time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return "", err
		}
		count++
		pc, pm, pd = max(pc, cpu), max(pm, mem), max(pd, disk)
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	// Include carried incidents and exclude changes at or after the cutoff.
	var open string
	err = tx.QueryRowContext(ctx, `SELECT coalesce(group_concat(label, ', '),'none') FROM (
 SELECT (CASE rule WHEN 'disk' THEN 'Disk /' WHEN 'backup' THEN 'Backup' ELSE subject || ' ' || rule END) || ' ' ||
 (CASE WHEN peak_severity='critical' AND (critical_at IS NULL OR critical_at<?) THEN 'critical' ELSE 'warning' END) AS label
 FROM alerts WHERE (server_id=? OR rule='backup') AND opened_at<? AND (resolved_at IS NULL OR resolved_at>=?)
 ORDER BY id LIMIT 20)`, end.Unix(), server, end.Unix(), end.Unix()).Scan(&open)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	const format = "2006-01-02 15:04"
	label := server
	if environment != "" && environment != server {
		label += " [" + environment + "]"
	}
	fmt.Fprintf(&b, "%s daily report\n%s – %s MMT\n%d/288 samples, %d gaps\n", label, start.In(yangon).Format(format), end.In(yangon).Format(format), count, 288-count)
	if count == 0 {
		b.WriteString("No samples in this window. Check host collection.\n")
	} else {
		age := end.Sub(latest)
		freshness := "fresh"
		if age >= 15*time.Minute {
			freshness = "stale"
		}
		fmt.Fprintf(&b, "Latest %s MMT, age %s at cutoff (%s)\n", latest.In(yangon).Format("15:04:05"), age.Round(time.Second), freshness)
		fmt.Fprintf(&b, "CPU %.1f%% (peak %.1f%%), Memory %.1f%% (peak %.1f%%), Disk %.1f%% (peak %.1f%%)\n", cpu, pc, mem, pm, disk, pd)
	}
	fmt.Fprintf(&b, "Unresolved at cutoff: %s", open)
	return b.String(), nil
}
