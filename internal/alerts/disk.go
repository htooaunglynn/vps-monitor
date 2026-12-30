package alerts

import (
	"errors"
	"time"
)

type Severity string

const (
	Clear    Severity = ""
	Warning  Severity = "warning"
	Critical Severity = "critical"
)

type DiskEvent string

const (
	NoEvent      DiskEvent = ""
	OpenWarning  DiskEvent = "open_warning"
	OpenCritical DiskEvent = "open_critical"
	Escalate     DiskEvent = "escalate"
	Recover      DiskEvent = "recover"
)

type DiskThresholds struct {
	Recovery, Warning, Critical int
}

type DiskReading struct {
	ObservedAt time.Time
	Percent    float64
}

type DiskState struct {
	Last DiskReading
	Peak Severity
}

const staleAfter = 15 * time.Minute

// A zero observation time means the source is still awaiting its first reading.
func (s DiskState) Stale(now time.Time) bool {
	return !s.Last.ObservedAt.IsZero() && now.Sub(s.Last.ObservedAt) >= staleAfter
}

// Evaluate applies one unrounded root disk reading. A nil sample represents a gap.
func (r DiskThresholds) Evaluate(now time.Time, state DiskState, sample *DiskReading) (DiskState, DiskEvent, error) {
	if r.Recovery < 0 || r.Recovery >= r.Warning || r.Warning >= r.Critical || r.Critical > 100 {
		return state, NoEvent, errors.New("invalid disk thresholds")
	}
	if sample == nil {
		return state, NoEvent, nil
	}
	p := sample.Percent
	if !(p >= 0 && p <= 100) || sample.ObservedAt.IsZero() || sample.ObservedAt.After(now.Add(time.Minute)) {
		return state, NoEvent, errors.New("invalid disk reading")
	}
	if !sample.ObservedAt.After(state.Last.ObservedAt) || now.Sub(sample.ObservedAt) >= staleAfter {
		return state, NoEvent, nil
	}

	state.Last = *sample
	switch {
	case state.Peak != Clear && p <= float64(r.Recovery):
		state.Peak = Clear
		return state, Recover, nil
	case state.Peak != Critical && p > float64(r.Critical):
		event := OpenCritical
		if state.Peak == Warning {
			event = Escalate
		}
		state.Peak = Critical
		return state, event, nil
	case state.Peak == Clear && p > float64(r.Warning):
		state.Peak = Warning
		return state, OpenWarning, nil
	}
	return state, NoEvent, nil
}
