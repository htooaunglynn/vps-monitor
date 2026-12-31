package monitor

import (
	"testing"
)

func agentSample(i int, used, kills int64) Agent {
	return Agent{Source: "users", ObservedAt: at(i), Memory: &AgentMemory{Current: &used, Max: new(Limit(100)), Kills: &kills}, Docker: "active"}
}

func TestAgentThresholds(t *testing.T) {
	var f Feed
	for i, p := range []int64{90, 90, 89, 90, 90, 90, 91, 84, 85, 84, 84} {
		f.Agents = append(f.Agents, agentSample(i, p, 0))
	}
	a := f.View(at(10)).Alerts
	if len(a) != 1 || !a[0].OpenedAt.Equal(at(5)) || a[0].ResolvedAt == nil || !a[0].ResolvedAt.Equal(at(10)) {
		t.Fatal(a)
	}
	unlimited := agentSample(0, 100, 1)
	unlimited.Memory.Max = new(Unlimited)
	missing := agentSample(2, 10, 0)
	missing.Memory.Kills = nil
	f.Agents = []Agent{unlimited, agentSample(1, 10, 0), missing, agentSample(3, 12, 0), agentSample(4, 10, 1), agentSample(5, 10, 0)}
	a = f.View(at(5)).Alerts
	if len(a) != 1 || !a[0].OpenedAt.Equal(at(0)) || a[0].ResolvedAt != nil {
		t.Fatal(a)
	}
}

func TestStalledAgentAndForgedRecovery(t *testing.T) {
	f := Feed{Checks: []Check{{at(0), "services", "failed", "Status: active", "active"}}}
	for i := 0; i <= 6; i++ {
		f.Metrics = append(f.Metrics, Metric{ObservedAt: at(i), MemoryTotal: 100, MemoryAvailable: 80})
		if i <= 2 {
			f.Agents = append(f.Agents, agentSample(i, 90, 0))
		}
	}
	v := f.View(at(5))
	if len(v.Samples) != 6 || len(v.Workloads.Items) != 3 || v.Workloads.Freshness != "stale" || v.Workloads.Latest.Docker != "unknown" || !v.Workloads.Warning {
		t.Fatal(v)
	}
	forged := agentSample(5, 10, 0)
	forged.Services = []WorkloadState{{Alias: "SSH", State: "active"}}
	f.Checks = append(f.Checks, Check{at(5), "users", "active", "Status: active", "active"})
	f.Agents = append(f.Agents, forged, agentSample(5, 1, 0), agentSample(4, 1, 0), agentSample(6, 10, 0))
	if !f.View(at(5)).Workloads.Warning {
		t.Fatal("duplicate or late recovery")
	}
	v = f.View(at(6))
	if v.Workloads.Freshness != "fresh" || v.Workloads.Warning || len(v.Workloads.Items) != 5 || len(v.Samples) != 7 || v.Health != "critical" || len(v.Alerts) != 2 || v.Alerts[0].Subject != "SSH" || v.Alerts[0].ResolvedAt != nil || !v.Checked.Equal(at(0)) {
		t.Fatal(v)
	}
}

func TestAgentGaps(t *testing.T) {
	f := Feed{Agents: []Agent{agentSample(0, 95, 0), agentSample(1, 95, 0), agentSample(3, 95, 0), agentSample(4, 95, 0)}}
	f.Agents = append(f.Agents, Agent{Source: "users", ObservedAt: at(7)})
	v := f.View(at(7))
	if len(v.Alerts) != 0 || v.Workloads.MemoryAt == nil || !v.Workloads.MemoryAt.Equal(at(4)) || v.Workloads.Freshness != "fresh" {
		t.Fatal(v)
	}
	if (Feed{}).View(at(7)).Workloads.Freshness != "missing" {
		t.Fatal("empty feed")
	}
}

func TestAgentReviewScope(t *testing.T) {
	row := agentSample(0, 100, 1)
	row.Memory.Max = nil
	f := Feed{Agents: []Agent{row}, Reviewed: at(1), AgentReviewed: at(2)}
	if !f.View(at(1)).Workloads.Warning || f.View(at(2)).Workloads.Warning {
		t.Fatal("review scope or timing")
	}
	row = agentSample(3, 100, 1)
	f.Agents = append(f.Agents, row)
	if v := f.View(at(3)); len(v.Alerts) != 2 || !v.Workloads.Warning {
		t.Fatal(v.Alerts)
	}
}
