package history

import (
	"context"
	"encoding/json"
	"time"

	"vps-monitor/internal/monitor"
)

func (s *SystemStore) AcceptAgent(ctx context.Context, server string, a monitor.Agent, now time.Time) error {
	if server != s.server || a.Source != "users" {
		return ErrScope
	}
	age := now.Sub(a.ObservedAt)
	if age < 0 || age > 15*time.Minute {
		return ErrSample
	}
	data, err := json.Marshal(a)
	if err != nil {
		return ErrSample
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	current, err := s.observe(ctx, tx, "users", a.ObservedAt, string(data))
	if err != nil {
		return err
	}
	if current && age < 15*time.Minute {
		// "engine" is reserved for the selected docker.service unit. A failed
		// Docker query alone is never evidence that the unit stopped.
		for _, w := range a.Services {
			if w.Alias == "engine" && (w.State == "active" || w.State == "failed" || w.State == "inactive") {
				if err := s.signal(ctx, tx, "users", "inactive", "Rootless Docker", "warning", a.ObservedAt, 0, w.State != "active", w.State == "active"); err != nil {
					return err
				}
			}
		}
		var high, low, killed bool
		var value float64
		if m := a.Memory; m != nil {
			killed = m.Kills != nil && *m.Kills > 0
			if m.Max != nil && *m.Max > 0 && m.Current != nil {
				value = 100 * float64(*m.Current) / float64(*m.Max)
				high = *m.Current >= monitor.Threshold(*m.Max, 90)
				low = *m.Current < monitor.Threshold(*m.Max, 85) && m.Kills != nil && *m.Kills == 0
			}
		}
		if err := s.streak(ctx, tx, "users", "Agent", a.ObservedAt, value, high, low, killed); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *Dashboard) Workloads(ctx context.Context, now time.Time) (monitor.Workloads, error) {
	var f monitor.Feed
	rows, err := d.db.QueryContext(ctx, `SELECT data FROM observations WHERE server=? AND source='users' AND slot<=? ORDER BY slot DESC LIMIT 290`, d.server, now.Unix())
	if err != nil {
		return monitor.Workloads{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return monitor.Workloads{}, err
		}
		var a monitor.Agent
		if err := json.Unmarshal([]byte(data), &a); err != nil {
			return monitor.Workloads{}, err
		}
		a.Source = "users"
		f.Agents = append(f.Agents, a)
	}
	if err := rows.Err(); err != nil {
		return monitor.Workloads{}, err
	}
	for i, j := 0, len(f.Agents)-1; i < j; i, j = i+1, j-1 {
		f.Agents[i], f.Agents[j] = f.Agents[j], f.Agents[i]
	}
	w := f.View(now).Workloads
	err = d.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM alerts WHERE server_id=? AND source='users' AND rule='memory pressure' AND resolved_at IS NULL)", d.server).Scan(&w.Warning)
	return w, err
}
