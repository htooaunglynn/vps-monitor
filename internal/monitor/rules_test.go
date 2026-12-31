package monitor

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"vps-monitor/internal/maintenance"
)

var base = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)

func at(i int) time.Time { return base.Add(time.Duration(i) * 5 * time.Minute) }
func TestLoad(t *testing.T) {
	var f Feed
	for i, p := range []int64{99, 90, 91, 92, 0, 91, 92, 93, 97, 85, 86, 85, 85} {
		if i == 4 {
			continue
		}
		f.Metrics = append(f.Metrics, Metric{ObservedAt: at(i), CPU: float64(p), MemoryTotal: 100, MemoryAvailable: 100 - p})
	}
	a := f.View(at(13)).Alerts
	if len(a) != 2 {
		t.Fatal(a)
	}
	for _, v := range a {
		if !v.OpenedAt.Equal(at(7)) || v.ResolvedAt == nil || !v.ResolvedAt.Equal(at(12)) {
			t.Fatal(v)
		}
	}
}

func TestProtected(t *testing.T) {
	f := Feed{Checks: []Check{
		{at(0), "services", "inactive", "Status: inactive", "failed"},
		{at(1), "agent", "active", "Status: active", "active"},
		{at(2), "services", "", "permission denied", "unknown"},
	}}
	v := f.View(at(2))
	if len(v.Alerts) != 3 || v.Health != "critical" {
		t.Fatal(v)
	}
	for _, s := range v.Services {
		if s.State != "unknown" {
			t.Fatal(s)
		}
	}
	f.Checks = append(f.Checks, Check{at(3), "services", "active", "Status: active", "active"})
	for _, a := range f.View(at(3)).Alerts {
		if a.ResolvedAt == nil || !a.ResolvedAt.Equal(at(3)) {
			t.Fatal(a)
		}
	}
	if f.View(at(6)).Services[0].State != "unknown" {
		t.Fatal("stale")
	}
}

func TestScanner(t *testing.T) {
	var f Feed
	for i := 0; i < 5; i++ {
		r := &maintenance.Run{Scheduled: at(i), Started: at(i), Finished: at(i), Complete: true, Error: "none"}
		state := "completed"
		if i == 0 {
			r.Findings = 1
		}
		if i == 1 {
			r.Complete = false
			r.Error = "decoder"
			state = "warning"
		}
		f.Jobs = append(f.Jobs, maintenance.Status{Source: "vps-malware-scan", Latest: r, State: state, Scheduled: at(i), Observed: at(i)})
	}
	f.Reviewed = at(3)
	a := f.View(at(5)).Alerts
	if len(a) != 2 || a[0].ResolvedAt == nil || !a[0].ResolvedAt.Equal(at(4)) || a[1].ResolvedAt == nil || !a[1].ResolvedAt.Equal(at(2)) {
		t.Fatal(a)
	}
}

func TestRatesAndGaps(t *testing.T) {
	var f Feed
	for i, x := range []uint64{100, 400, 12, 612, 912, 1212} {
		if i == 4 {
			continue
		}
		swap := int64(i)
		f.Metrics = append(f.Metrics, Metric{ObservedAt: at(i), MemoryTotal: 1, RX: &x, TX: &x, SwapUsed: &swap})
	}
	rows := f.View(at(6)).Samples
	for i, r := range rows {
		if i == 1 || i == 3 {
			if r.RXRate == nil || r.TXRate == nil || *r.RXRate != float64((i+1)/2) || *r.TXRate != *r.RXRate {
				t.Fatal(r)
			}
		} else if r.RXRate != nil || r.TXRate != nil {
			t.Fatal("invented rate", r)
		}
		if r.SwapUsed == nil {
			t.Fatal("missing swap")
		}
	}
}

func TestAuditRecovery(t *testing.T) {
	var f Feed
	for i, state := range []string{"completed", "failed", "unavailable", "overdue", "completed"} {
		r := &maintenance.Run{Scheduled: at(i), Started: at(i), Finished: at(i), Error: "none", Complete: true, Findings: 1}
		if i == 0 {
			r.Fixes = 1
		}
		if i == 1 {
			r.Complete = false
			r.Error = "execution"
			r.Exit = 2
		}
		j := maintenance.Status{Source: "vps-vulnerability-audit", Observed: at(i), Scheduled: at(i), State: state, Latest: r}
		f.Jobs = append(f.Jobs, j, j)
	}
	v := f.View(at(3))
	if len(v.Alerts) != 2 || v.Alerts[0].Rule != "security fixes" || v.Alerts[1].Rule != "job failure" {
		t.Fatal(v.Alerts)
	}
	for _, a := range v.Alerts {
		if a.ResolvedAt != nil {
			t.Fatal(a)
		}
	}
	v = f.View(at(5))
	for _, a := range v.Alerts {
		if a.ResolvedAt == nil || !a.ResolvedAt.Equal(at(4)) {
			t.Fatal(a)
		}
	}
}

func TestDaily(t *testing.T) {
	end := Cutoff(base.Add(2 * time.Hour))
	if !end.Equal(base.Add(90 * time.Minute)) {
		t.Fatal(end)
	}
	f := Feed{}
	for _, dt := range []time.Duration{-24 * time.Hour, -step, 0} {
		f.Metrics = append(f.Metrics, Metric{ObservedAt: end.Add(dt), CPU: 20, MemoryTotal: 100})
	}
	f.Metrics[2].CPU = 99
	r := &maintenance.Run{Scheduled: end.Add(-time.Hour), Started: end.Add(-time.Hour), Finished: end.Add(-step), Complete: true, Error: "none", Findings: 1, Packages: []maintenance.Package{{Name: "private-example"}}}
	f.Jobs = []maintenance.Status{{Observed: r.Finished, Source: "vps-vulnerability-audit", Scheduled: r.Scheduled, State: "completed", Latest: r}}
	b, err := json.Marshal(f.Daily(end, "fixture"))
	if err != nil || strings.Contains(string(b), "private-example") || strings.Contains(string(b), "99.0%") || !strings.Contains(string(b), "2 samples · 286 gaps") || !strings.Contains(string(b), "1 affected") {
		t.Fatal(string(b), err)
	}
}

func TestDuplicateAndRecoveryGap(t *testing.T) {
	var f Feed
	for i, p := range []float64{91, 92, 93, 85, 0, 85, 85} {
		if i == 4 {
			continue
		}
		m := Metric{ObservedAt: at(i), CPU: p, MemoryTotal: 1, MemoryAvailable: 1}
		f.Metrics = append(f.Metrics, m, m)
	}
	v := f.View(at(7))
	if len(v.Alerts) != 1 || v.Alerts[0].ResolvedAt == nil || !v.Alerts[0].ResolvedAt.Equal(at(6)) {
		t.Fatal(v.Alerts)
	}
}

func TestMissingEvidenceAndFreshness(t *testing.T) {
	f := Feed{Checks: []Check{{base, "services", "active", "Status: active", "active"}}, Metrics: []Metric{{ObservedAt: base, MemoryTotal: 1, MemoryAvailable: 1}}}
	if v := f.View(base); v.Health != "unknown" || v.Complete {
		t.Fatal(v)
	}
	for _, j := range maintenance.Schedule(base) {
		j.Observed = base
		j.State = "completed"
		j.Latest = &maintenance.Run{Scheduled: j.Scheduled, Started: j.Scheduled, Finished: j.Scheduled, Complete: true, Error: "none"}
		f.Jobs = append(f.Jobs, j)
	}
	if v := f.View(base); v.Health != "healthy" || !v.Complete {
		t.Fatal(v)
	}
	if v := f.View(at(3)); v.Health != "unknown" || v.Complete || v.Jobs[0].State != "unavailable" {
		t.Fatal(v)
	}
}

func TestServiceSeverities(t *testing.T) {
	for i, c := range []Check{{base, "services", "failed", "", ""}, {base, "services", "", "Status: inactive", ""}, {base, "services", "", "", "inactive"}} {
		v := (Feed{Checks: []Check{c, c}}).View(base)
		want := "critical"
		if i == 2 {
			want = "warning"
		}
		if len(v.Alerts) != 1 || v.Health != want || v.Complete {
			t.Fatal(v)
		}
	}
}
