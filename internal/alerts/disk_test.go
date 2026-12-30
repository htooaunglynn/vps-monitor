package alerts

import (
	"math"
	"testing"
	"time"
)

func TestDiskSequence(t *testing.T) {
	rule := DiskThresholds{Recovery: 80, Warning: 85, Critical: 95}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var state DiskState
	for _, step := range []struct {
		value float64
		event DiskEvent
		peak  Severity
	}{
		{85, NoEvent, Clear},
		{87, OpenWarning, Warning},
		{95, NoEvent, Warning},
		{96, Escalate, Critical},
		{-1, NoEvent, Critical}, // missing
		{89, NoEvent, Critical},
		{80, Recover, Clear},
		{80, NoEvent, Clear},
		{85.001, OpenWarning, Warning},
		{80.001, NoEvent, Warning},
		{95.001, Escalate, Critical},
	} {
		var sample *DiskReading
		if step.value >= 0 {
			sample = &DiskReading{ObservedAt: now, Percent: step.value}
		}
		next, event, err := rule.Evaluate(now, state, sample)
		if err != nil || event != step.event || next.Peak != step.peak {
			t.Fatalf("at %v: state=%+v event=%q err=%v", step.value, next, event, err)
		}
		if sample == nil && next != state || sample != nil && next.Last != *sample {
			t.Fatalf("at %v: unexpected last reading %+v", step.value, next.Last)
		}
		state = next
		now = now.Add(5 * time.Minute)
	}
}

func TestDiskCriticalAndStale(t *testing.T) {
	rule := DiskThresholds{Recovery: 80, Warning: 85, Critical: 95}
	at := time.Unix(1000, 0).UTC()
	first := DiskReading{ObservedAt: at, Percent: 96}
	state, event, err := rule.Evaluate(at.Add(time.Minute), DiskState{}, &first)
	if err != nil || event != OpenCritical || state.Peak != Critical {
		t.Fatalf("first critical: %+v %q %v", state, event, err)
	}
	deadline := at.Add(15 * time.Minute)
	if state.Stale(deadline.Add(-time.Nanosecond)) || !state.Stale(deadline) {
		t.Fatal("staleness must begin exactly 15 minutes after observation")
	}
	for _, sample := range []*DiskReading{nil, &first, {at.Add(-time.Minute), 40}, {at.Add(time.Minute), 40}} {
		next, event, err := rule.Evaluate(deadline.Add(time.Minute), state, sample)
		if err != nil || event != NoEvent || next != state {
			t.Fatalf("missing or historical sample changed incident: %+v %q %v", next, event, err)
		}
	}
	// Restore only the recorded state, with no in-process incident history.
	restored := DiskState{Last: first, Peak: Critical}
	next, event, err := rule.Evaluate(deadline, restored, &DiskReading{deadline, 99})
	if err != nil || event != NoEvent || next.Peak != Critical || next.Stale(deadline) {
		t.Fatalf("fresh sample after restart: %+v %q %v", next, event, err)
	}
}

func TestDiskRejectsInvalidReadings(t *testing.T) {
	rule := DiskThresholds{Recovery: 80, Warning: 85, Critical: 95}
	at := time.Unix(1000, 0).UTC()
	state := DiskState{Last: DiskReading{at, 90}, Peak: Warning}
	now := at.Add(time.Minute)
	for _, sample := range []DiskReading{{now, -1}, {now, 101}, {now, math.NaN()}, {now, math.Inf(1)}, {time.Time{}, 0}, {now.Add(61 * time.Second), 0}} {
		next, event, err := rule.Evaluate(now, state, &sample)
		if err == nil || next != state || event != NoEvent {
			t.Fatalf("invalid sample accepted: %+v", sample)
		}
	}
}

func TestDiskThresholdsAndObservationOrder(t *testing.T) {
	at := time.Unix(1000, 0).UTC()
	rule := DiskThresholds{Recovery: 70, Warning: 75, Critical: 80}
	state, event, err := rule.Evaluate(at, DiskState{}, &DiskReading{at, 76})
	if err != nil || event != OpenWarning || state.Peak != Warning {
		t.Fatalf("custom warning: %+v %q %v", state, event, err)
	}
	for _, observed := range []time.Time{at, at.Add(-time.Second)} {
		next, event, err := rule.Evaluate(at, state, &DiskReading{observed, 60})
		if err != nil || event != NoEvent || next != state {
			t.Fatal("duplicate or older reading closed warning")
		}
	}
	rule.Critical = rule.Warning
	if _, _, err := rule.Evaluate(at, state, nil); err == nil {
		t.Fatal("accepted unordered thresholds")
	}
}
