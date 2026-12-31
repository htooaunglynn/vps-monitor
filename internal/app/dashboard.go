package app

import (
	"context"
	"time"

	"vps-monitor/internal/auth"
	"vps-monitor/internal/httpserver"
	"vps-monitor/internal/maintenance"
	"vps-monitor/internal/monitor"
)

type testDashboard struct {
	*auth.Service
	feed monitor.Feed
}

func (d testDashboard) Workloads(ctx context.Context, now time.Time) (monitor.Workloads, error) {
	return d.feed.View(now).Workloads, ctx.Err()
}
func (d testDashboard) Security(ctx context.Context, now time.Time) (httpserver.Security, error) {
	return httpserver.Security{View: d.feed.View(now), Daily: d.feed.Daily(now, "test")}, ctx.Err()
}
func (d testDashboard) Latest(ctx context.Context) (*httpserver.Metric, error) {
	rows := d.feed.View(time.Now()).Samples
	if len(rows) == 0 {
		return nil, ctx.Err()
	}
	return &rows[len(rows)-1], ctx.Err()
}
func (d testDashboard) Metrics(ctx context.Context, from, to time.Time, limit int) ([]httpserver.Metric, error) {
	var rows []httpserver.Metric
	for _, m := range d.feed.View(to).Samples {
		if !m.ObservedAt.Before(from) && m.ObservedAt.Before(to) && len(rows) < limit {
			rows = append(rows, m)
		}
	}
	return rows, ctx.Err()
}
func (d testDashboard) Alerts(ctx context.Context, p httpserver.Page) ([]httpserver.Alert, error) {
	a := d.feed.View(time.Now()).Alerts
	var out []httpserver.Alert
	for i := len(a) - 1; i >= 0 && len(out) < p.Limit; i-- {
		if p.BeforeID == 0 || a[i].ID < p.BeforeID {
			out = append(out, a[i])
		}
	}
	return out, ctx.Err()
}

// Synthetic data is available only through the explicit test-server mode.
func synthetic(now time.Time) monitor.Feed {
	var f monitor.Feed
	for i := 576; i >= 0; i-- {
		t := now.Add(-time.Duration(i) * 5 * time.Minute)
		if i%47 != 15 {
			used := int64(850+i%30*28) << 20
			if i < 4 {
				used = 1900 << 20
			}
			f.Agents = append(f.Agents, monitor.Agent{
				Source: "users", ObservedAt: t,
				Memory:   &monitor.AgentMemory{Current: &used, Max: new(monitor.Limit(2 << 30)), High: new(monitor.Limit(1800 << 20)), Swap: new(int64(32 << 20)), Some: new(1.25), Full: new(0.12), Kills: new(int64)},
				Services: []monitor.WorkloadState{{Alias: "engine", State: "active", Restarts: new(int64)}},
				Docker:   "active", Containers: []monitor.WorkloadState{{Alias: "worker", State: "running", Restarts: new(int64(2))}},
			})
		}
		if i == 8 {
			continue
		}
		rx, tx := uint64(577-i)*310000, uint64(577-i)*110000
		swap := int64(12+i%30) << 20
		cpu := float64(20 + i%40)
		if i < 4 {
			cpu = 94
		}
		f.Metrics = append(f.Metrics, monitor.Metric{ObservedAt: t, CPU: cpu, MemoryTotal: 8 << 30, MemoryAvailable: 3 << 30, DiskUsed: 30 << 30, DiskAvailable: 40 << 30, SwapUsed: &swap, RX: &rx, TX: &tx})
		f.Checks = append(f.Checks, monitor.Check{At: t, Source: "services", SSH: "active", UFW: "Status: active", Fail2ban: "inactive"})
	}
	for _, t := range []time.Time{monitor.Cutoff(now).Add(-time.Minute), now} {
		for _, j := range maintenance.Schedule(t) {
			enabled := true
			j.Enabled = &enabled
			j.Observed = t
			j.State = "completed"
			r := &maintenance.Run{Scheduled: j.Scheduled, Started: j.Scheduled, Finished: j.Scheduled, Error: "none", Complete: true}
			switch j.Source {
			case "vps-malware-scan":
				r.Error = "decoder"
				r.Complete = false
				j.State = "warning"
			case "vps-vulnerability-audit":
				r.Findings = 2
				r.Fixes = 1
				r.Packages = []maintenance.Package{{Name: "sample-lib", Fix: true}, {Name: "sample-tool"}}
			}
			j.Latest = r
			f.Jobs = append(f.Jobs, j)
		}
	}
	return f
}
