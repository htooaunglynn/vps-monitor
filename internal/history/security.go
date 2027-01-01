package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"vps-monitor/internal/maintenance"
	"vps-monitor/internal/monitor"
)

type evidence struct {
	Services maintenance.Services
	Jobs     []maintenance.Status
}

func (s *SystemStore) Reconcile(ctx context.Context, now time.Time, services maintenance.Services, jobs []maintenance.Status) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	data, err := json.Marshal(evidence{services, jobs})
	if err != nil {
		return err
	}
	current, err := s.observe(ctx, tx, "security", now, string(data))
	if err != nil {
		return err
	}
	if !current {
		return tx.Commit()
	}
	for _, item := range []struct{ name, value, severity string }{
		{"SSH", services.SSH, "critical"}, {"UFW", services.UFW, "critical"}, {"Fail2ban", services.Fail2ban, "warning"},
	} {
		bad := item.value == "inactive" || item.value == "failed" || item.value == "Status: inactive"
		good := item.value == "active" || item.value == "Status: active"
		if !bad && !good {
			continue
		}
		if err := s.signal(ctx, tx, "services", "inactive", item.name, item.severity, services.At, 0, bad, good); err != nil {
			return err
		}
	}
	for _, j := range jobs {
		if j.State == "unavailable" || j.Observed.After(now) || now.Sub(j.Observed) >= 15*time.Minute {
			continue
		}
		complete := j.State == "completed"
		if j.Overdue || complete {
			if err := s.signal(ctx, tx, "jobs", "overdue", j.Source, "warning", now, 0, j.Overdue, complete); err != nil {
				return err
			}
		}
		r := j.Latest
		if r == nil || !r.Scheduled.Equal(j.Scheduled) || (!complete && j.State != "warning" && j.State != "failed") {
			continue
		}
		if err := s.signal(ctx, tx, "jobs", "job failure", j.Source, "warning", now, 0, !complete, complete); err != nil {
			return err
		}
		if j.Source == "vps-malware-scan" && complete && r.Findings == 0 {
			var approved bool
			if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM alerts WHERE server_id=? AND rule='malware' AND resolved_at IS NULL AND reviewed_at IS NOT NULL AND reviewed_at<?)", s.server, r.Started.Unix()).Scan(&approved); err != nil {
				return err
			}
			if approved {
				if err := s.signal(ctx, tx, "jobs", "malware", j.Source, "critical", now, 0, false, true); err != nil {
					return err
				}
			}
		}
		if j.Source == "vps-malware-scan" && r.Findings > 0 {
			if _, err := tx.ExecContext(ctx, "UPDATE alerts SET reviewed_at=NULL WHERE server_id=? AND rule='malware' AND resolved_at IS NULL AND reviewed_at<=?", s.server, r.Finished.Unix()); err != nil {
				return err
			}
			if err := s.signal(ctx, tx, "jobs", "malware", j.Source, "critical", now, float64(r.Findings), true, false); err != nil {
				return err
			}
		}
		if j.Source == "vps-vulnerability-audit" {
			if err := s.signal(ctx, tx, "jobs", "security fixes", j.Source, "warning", now, float64(r.Fixes), r.Fixes > 0, complete && r.Fixes == 0); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (s *SystemStore) observe(ctx context.Context, tx *sql.Tx, source string, at time.Time, data string) (bool, error) {
	slot := at.Truncate(interval).Unix()
	res, err := tx.ExecContext(ctx, "INSERT INTO observations VALUES(?,?,?,?) ON CONFLICT DO NOTHING", s.server, source, slot, data)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 0 {
		var existing string
		if err := tx.QueryRowContext(ctx, "SELECT data FROM observations WHERE server=? AND source=? AND slot=?", s.server, source, slot).Scan(&existing); err != nil {
			return false, err
		}
		if existing != data {
			return false, ErrConflict
		}
		return false, nil
	}
	var newer bool
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM observations WHERE server=? AND source=? AND slot>?)", s.server, source, slot).Scan(&newer)
	return !newer, err
}

func (d *Dashboard) Evidence(ctx context.Context, now time.Time) (monitor.Feed, error) {
	var f monitor.Feed
	var data string
	err := d.db.QueryRowContext(ctx, "SELECT data FROM observations WHERE server=? AND source='security' AND slot<=? ORDER BY slot DESC LIMIT 1", d.server, now.Unix()).Scan(&data)
	if err == nil {
		var e evidence
		if err := json.Unmarshal([]byte(data), &e); err != nil {
			return f, err
		}
		f.Jobs = e.Jobs
		c := e.Services
		if !c.At.IsZero() {
			f.Checks = []monitor.Check{{Source: "services", At: c.At, SSH: c.SSH, UFW: c.UFW, Fail2ban: c.Fail2ban}}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return f, err
	}
	f.Metrics, err = d.Metrics(ctx, now.Add(-24*time.Hour), now, 289)
	return f, err
}

// Review records the operator decision on a particular unresolved incident.
// A malware finding still requires a clean scan started after review.
func Review(ctx context.Context, path, server string, id int64, now time.Time) error {
	db, err := open(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rule string
	if err := tx.QueryRowContext(ctx, "SELECT rule FROM alerts WHERE server_id=? AND id=? AND resolved_at IS NULL AND rule IN ('malware','memory pressure')", server, id).Scan(&rule); err != nil {
		return err
	}
	if rule == "memory pressure" {
		var data string
		if err := tx.QueryRowContext(ctx, "SELECT data FROM observations WHERE server=? AND source='users' ORDER BY slot DESC LIMIT 1", server).Scan(&data); err != nil {
			return err
		}
		var a monitor.Agent
		if json.Unmarshal([]byte(data), &a) != nil || a.Memory == nil || a.Memory.Max != nil && *a.Memory.Max > 0 || now.Before(a.ObservedAt) || now.Sub(a.ObservedAt) >= 15*time.Minute {
			return invalid
		}
		s := SystemStore{server: server}
		if err := s.signal(ctx, tx, "users", rule, "Agent", "warning", now, 0, false, true); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE alerts SET reviewed_at=? WHERE id=?", now.Unix(), id); err != nil {
		return err
	}
	return tx.Commit()
}
