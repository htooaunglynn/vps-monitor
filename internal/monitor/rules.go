// Package monitor replays accepted, source-scoped observations for one host.
package monitor

import (
	"math"
	"slices"
	"time"

	"vps-monitor/internal/maintenance"
)

type Metric struct {
	SwapUsed        *int64    `json:"swap_used_bytes,omitempty"`
	RX, TX          *uint64   `json:"-"`
	RXRate          *float64  `json:"rx_bytes_per_second,omitempty"`
	TXRate          *float64  `json:"tx_bytes_per_second,omitempty"`
	ObservedAt      time.Time `json:"observed_at"`
	CPU             float64   `json:"cpu_percent"`
	MemoryTotal     int64     `json:"memory_total_bytes"`
	MemoryAvailable int64     `json:"memory_available_bytes"`
	DiskUsed        int64     `json:"disk_used_bytes"`
	DiskAvailable   int64     `json:"disk_available_bytes"`
}
type Alert struct {
	Unit         string     `json:"unit,omitempty"`
	ID           int64      `json:"id"`
	Rule         string     `json:"rule"`
	Subject      string     `json:"subject"`
	PeakSeverity string     `json:"peak_severity"`
	LastValue    float64    `json:"last_value"`
	OpenedAt     time.Time  `json:"opened_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
}

// Check contains only the two systemd ActiveState values and the UFW status line.
type Check struct {
	At                         time.Time
	Source, SSH, UFW, Fail2ban string
}

type Service struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type Feed struct {
	AgentReviewed time.Time // trusted local review of agent memory only
	Agents        []Agent
	// Each stream is in acceptance order. Metrics are trusted system samples only.
	Metrics  []Metric
	Checks   []Check
	Jobs     []maintenance.Status
	Reviewed time.Time // trusted local owner review, never supplied by a report
}
type View struct {
	Workloads Workloads            `json:"-"`
	Services  []Service            `json:"services"`
	Checked   *time.Time           `json:"checked_at"`
	Jobs      []maintenance.Status `json:"jobs"`
	Health    string               `json:"health"`
	Complete  bool                 `json:"complete"`
	Alerts    []Alert              `json:"-"`
	Samples   []Metric             `json:"-"`
}

const step = 5 * time.Minute

type engine struct {
	View
	open map[string]int
}

func (e *engine) change(at time.Time, rule, subject, severity string, value float64, unit string, trigger, recover bool) {
	key := rule + "/" + subject
	i, exists := e.open[key]
	if !exists {
		if !trigger {
			return
		}
		i = len(e.Alerts)
		e.open[key] = i
		e.Alerts = append(e.Alerts, Alert{Rule: rule, Subject: subject, PeakSeverity: severity, OpenedAt: at, Unit: unit})
	}
	a := &e.Alerts[i]
	a.LastValue = value
	a.Unit = unit
	if recover {
		a.ResolvedAt = &at
		delete(e.open, key)
	}
}

type streak struct{ high, low int }

func (s *streak) update(e *engine, t time.Time, name string, p float64) {
	if p > 90 {
		s.high++
	} else {
		s.high = 0
	}
	if p <= 85 {
		s.low++
	} else {
		s.low = 0
	}
	e.change(t, "sustained load", name, "warning", p, "%", s.high == 3, s.low == 2)
}

func rate(prev, cur *uint64, dt float64) *float64 {
	if prev == nil || cur == nil || *cur < *prev || dt <= 0 {
		return nil
	}
	n := float64(*cur-*prev) / dt
	return &n
}

func (e *engine) host(samples []Metric, now time.Time) {
	var prev Metric
	var cpu, mem streak
	for _, m := range samples {
		t := m.ObservedAt
		delta := t.Truncate(step).Sub(prev.ObservedAt.Truncate(step))
		if t.After(now) || delta <= 0 || m.CPU < 0 || m.CPU > 100 || math.IsNaN(m.CPU) || m.MemoryTotal <= 0 || m.MemoryAvailable < 0 || m.MemoryAvailable > m.MemoryTotal {
			continue
		}
		m.RXRate, m.TXRate = nil, nil
		if delta != step {
			cpu, mem = streak{}, streak{}
		} else {
			dt := t.Sub(prev.ObservedAt).Seconds()
			m.RXRate = rate(prev.RX, m.RX, dt)
			m.TXRate = rate(prev.TX, m.TX, dt)
		}
		if m.SwapUsed != nil && *m.SwapUsed < 0 {
			m.SwapUsed = nil
		}
		cpu.update(e, t, "CPU", m.CPU)
		mem.update(e, t, "Memory", 100*float64(m.MemoryTotal-m.MemoryAvailable)/float64(m.MemoryTotal))
		e.Samples = append(e.Samples, m)
		prev = m
	}
	e.Complete = now.Sub(prev.ObservedAt) < 3*step
}

func (e *engine) services(rows []Check, now time.Time) {
	e.Services = []Service{{"SSH", "unknown"}, {"UFW", "unknown"}, {"Fail2ban", "unknown"}}
	for _, c := range rows {
		if c.Source != "services" || c.At.IsZero() || c.At.After(now) || e.Checked != nil && !c.At.After(*e.Checked) {
			continue
		}
		e.Checked = &c.At
		for i, v := range []string{c.SSH, c.UFW, c.Fail2ban} {
			s := &e.Services[i]
			active, inactive := v == "active", v == "inactive" || v == "failed"
			if i == 1 {
				active, inactive = v == "Status: active", v == "Status: inactive"
			}
			s.State = "unknown"
			if !active && !inactive {
				continue
			}
			severity := "critical"
			if i == 2 {
				severity = "warning"
			}
			s.State = "active"
			if inactive {
				s.State = "inactive"
			}
			e.change(c.At, "inactive", s.Name, severity, 0, "state", inactive, active)
		}
	}
	for i := range e.Services {
		s := &e.Services[i]
		if e.Checked == nil || now.Sub(*e.Checked) >= 3*step {
			s.State = "unknown"
		}
		if s.State == "unknown" {
			e.Complete = false
		}
	}
}

func (e *engine) jobs(rows []maintenance.Status, reviewed, now time.Time) {
	for _, expected := range maintenance.Schedule(now) {
		latest := expected
		name := latest.Source
		var slot, detected time.Time
		for _, j := range rows {
			if j.Source != name || j.Observed.After(now) || j.Observed.Before(latest.Observed) {
				continue
			}
			latest = j
			r := j.Latest
			if r == nil || !r.Scheduled.Equal(j.Scheduled) || !r.Scheduled.After(slot) || r.Finished.After(j.Observed) {
				continue
			}
			if j.State != "completed" && j.State != "warning" && j.State != "failed" {
				continue
			}
			slot = r.Scheduled
			success := j.State == "completed" && r.Complete && r.Error == "none"
			t := r.Finished
			if name == "vps-malware-scan" {
				if r.Findings > 0 {
					detected = t
				}
				e.change(t, "malware", name, "critical", float64(r.Findings), "detections", r.Findings > 0, success && r.Findings == 0 && reviewed.After(detected) && r.Started.After(reviewed))
				e.change(t, "scanner error", name, "warning", 0, "state", !success, success)
			} else {
				e.change(t, "job failure", name, "warning", 0, "state", !success, success)
				if name == "vps-vulnerability-audit" {
					e.change(t, "security fixes", name, "warning", float64(r.Fixes), "fixes", r.Fixes > 0, success && r.Fixes == 0)
				}
			}
		}
		if !latest.Scheduled.Equal(expected.Scheduled) {
			expected.Latest = latest.Latest
			latest = expected
		}
		if now.Sub(latest.Observed) >= 3*step {
			latest.State = "unavailable"
		}
		if latest.State != "completed" && latest.State != "disabled" && latest.State != "failed" {
			e.Complete = false
		}
		e.Jobs = append(e.Jobs, latest)
	}
}

func (f Feed) View(now time.Time) View {
	e := engine{open: map[string]int{}}
	e.host(f.Metrics, now)
	e.agent(f.Agents, f.AgentReviewed, now)
	e.services(f.Checks, now)
	e.jobs(f.Jobs, f.Reviewed, now)
	e.Health = "unknown"
	if e.Complete {
		e.Health = "healthy"
	}
	for _, i := range e.open {
		e.Health = e.Alerts[i].PeakSeverity
		if e.Health == "critical" {
			break
		}
	}
	slices.SortStableFunc(e.Alerts, func(a, b Alert) int { return a.OpenedAt.Compare(b.OpenedAt) })
	for i := range e.Alerts {
		e.Alerts[i].ID = int64(i + 1)
	}
	return e.View
}
