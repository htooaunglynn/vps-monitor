package monitor

import (
	"errors"
	"strconv"
	"time"
)

// Limit is a normalized cgroup byte limit. Nil means unavailable.
type Limit int64

const Unlimited Limit = -1

func (l Limit) MarshalJSON() ([]byte, error) {
	if l == Unlimited {
		return []byte(`"max"`), nil
	}
	return []byte(strconv.FormatInt(int64(l), 10)), nil
}

func (l *Limit) UnmarshalJSON(data []byte) error {
	if string(data) == `"max"` {
		*l = Unlimited
		return nil
	}
	n, err := strconv.ParseUint(string(data), 10, 53)
	if err != nil {
		return errors.New("invalid limit")
	}
	*l = Limit(n)
	return nil
}

type AgentMemory struct {
	Current *int64   `json:"current_bytes"`
	Max     *Limit   `json:"max_bytes"`
	High    *Limit   `json:"high_bytes"`
	Swap    *int64   `json:"swap_current_bytes"`
	Some    *float64 `json:"some_avg10"`
	Full    *float64 `json:"full_avg10"`
	Kills   *int64   `json:"oom_kill_delta"`
}

type WorkloadState struct {
	Alias    string `json:"alias"`
	State    string `json:"state"`
	Restarts *int64 `json:"restarts"`
}

// Agent is the advisory projection of a validated users observation.
type Agent struct {
	Source     string          `json:"-"`
	ObservedAt time.Time       `json:"observed_at"`
	Memory     *AgentMemory    `json:"memory"`
	Services   []WorkloadState `json:"services"`
	Docker     string          `json:"docker"`
	Containers []WorkloadState `json:"containers"`
}

type AgentPoint struct {
	ObservedAt time.Time `json:"observed_at"`
	Current    int64     `json:"current_bytes"`
	Max        *Limit    `json:"max_bytes"`
}

type Workloads struct {
	Latest    *Agent       `json:"latest"`
	MemoryAt  *time.Time   `json:"memory_at"`
	Freshness string       `json:"freshness"`
	Warning   bool         `json:"warning"`
	Items     []AgentPoint `json:"items"`
}

// Threshold rounds the threshold up to the first qualifying byte without multiplying
// the full limit by a percentage or rounding a floating-point ratio.
func Threshold(limit Limit, percent int64) int64 {
	n := int64(limit)
	return n/100*percent + (n%100*percent+99)/100
}

func (e *engine) agent(rows []Agent, reviewed, now time.Time) {
	w := &e.Workloads
	w.Freshness = "missing"
	w.Items = []AgentPoint{}
	var prev time.Time
	var s streak
	// A review belongs to the latest observation preceding it. Never use a
	// malware review or a timestamp from the advisory stream.
	applyReview := func(until time.Time) {
		if w.Latest == nil || !reviewed.After(w.Latest.ObservedAt) || reviewed.After(until) {
			return
		}
		m := w.Latest.Memory
		if m != nil && (m.Max == nil || *m.Max <= 0) {
			e.change(reviewed, "memory pressure", "Agent", "warning", 0, "state", false, true)
		}
	}
	for _, row := range rows {
		t := row.ObservedAt
		slot := t.Truncate(step)
		if row.Source != "users" || t.After(now) || !slot.After(prev) {
			continue
		}
		if slot.Sub(prev) != step {
			s = streak{}
		}
		applyReview(t)
		prev = slot
		w.Latest = &row
		m := row.Memory
		if m == nil {
			s = streak{}
			continue
		}
		measured := m.Current != nil && *m.Current >= 0
		if measured {
			w.MemoryAt = &row.ObservedAt
			if !t.Before(now.Add(-24 * time.Hour)) {
				w.Items = append(w.Items, AgentPoint{t, *m.Current, m.Max})
			}
		}
		killed := m.Kills != nil && *m.Kills > 0
		value, unit := 0.0, "state"
		if measured && m.Max != nil && *m.Max > 0 {
			value = 100 * float64(*m.Current) / float64(*m.Max)
			unit = "%"
			if *m.Current >= Threshold(*m.Max, 90) {
				s.high++
			} else {
				s.high = 0
			}
			if *m.Current < Threshold(*m.Max, 85) && m.Kills != nil && *m.Kills == 0 {
				s.low++
			} else {
				s.low = 0
			}
		} else {
			s = streak{}
		}
		if killed {
			value, unit = float64(*m.Kills), "OOM kills"
		}
		// A fixed rule and subject keep all user aliases outside trusted incident keys.
		e.change(t, "memory pressure", "Agent", "warning", value, unit, killed || s.high == 3, s.low == 2)
	}
	applyReview(now)
	_, w.Warning = e.open["memory pressure/Agent"]
	if w.Latest == nil {
		return
	}
	w.Freshness = "fresh"
	if now.Sub(w.Latest.ObservedAt) >= 3*step {
		w.Freshness = "stale"
		w.Latest.Docker = "unknown"
		w.Latest.Services = nil
		w.Latest.Containers = nil
	}
}
