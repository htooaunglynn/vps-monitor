// Package maintenance imports sanitized summaries of existing daily jobs.
package maintenance

import (
	"bytes"
	"encoding/json"
	"regexp"
	"time"
)

type job struct {
	source       string
	hour, minute int
}

var jobs = [...]job{
	{"clamav-freshclam-once", 2, 0},
	{"vps-malware-scan", 2, 30},
	{"vps-update-check", 4, 0},
	{"vps-vulnerability-audit", 4, 15},
}

var yangon = time.FixedZone("Asia/Yangon", 6*3600+1800)

func (j job) slot(now time.Time) time.Time {
	y, m, d := now.In(yangon).Date()
	t := time.Date(y, m, d, j.hour, j.minute, 0, 0, yangon).UTC()
	if t.After(now) {
		return t.Add(-24 * time.Hour)
	}
	return t
}

type snapshot struct {
	Version  int        `json:"schema_version"`
	Source   string     `json:"source"`
	Observed time.Time  `json:"observed_at"`
	Enabled  bool       `json:"enabled"`
	Grace    int        `json:"grace_seconds"`
	Running  *time.Time `json:"running_slot"`
	Runs     []Run      `json:"runs"`
}

type Package struct {
	Name string `json:"name"`
	Fix  bool   `json:"fix_available"`
}

var packageName = regexp.MustCompile(`^[a-zA-Z0-9@_+][a-zA-Z0-9@_.+-]{0,95}$`)

type Run struct {
	Packages  []Package `json:"packages,omitempty"`
	Scheduled time.Time `json:"scheduled_at"`
	Started   time.Time `json:"started_at"`
	Finished  time.Time `json:"finished_at"`
	Exit      int       `json:"exit_status"`
	Findings  int       `json:"findings"`
	Fixes     int       `json:"fixes_available"`
	Error     string    `json:"error_category"`
	Complete  bool      `json:"complete"`
}

// Require every field exactly once, including explicit zero counts and false.
// encoding/json alone accepts duplicate keys, null scalars and case aliases.
func fields(data []byte, keys ...string) bool {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	remaining := make(map[string]bool, len(keys))
	for _, key := range keys {
		remaining[key] = true
	}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || !remaining[key] {
			return false
		}
		delete(remaining, key)
		var value json.RawMessage
		if dec.Decode(&value) != nil || string(value) == "null" && key != "running_slot" {
			return false
		}
	}
	return len(remaining) == 0
}

func (j job) parse(data []byte, now time.Time) (snapshot, bool) {
	var s snapshot
	var raw struct {
		Runs []json.RawMessage `json:"runs"`
	}
	if !fields(data, "schema_version", "source", "observed_at", "enabled", "grace_seconds", "running_slot", "runs") ||
		json.Unmarshal(data, &s) != nil || s.Version != 1 || s.Source != j.source || s.Grace < 0 || s.Grace >= 86400 ||
		s.Observed.Location() != time.UTC || s.Observed.After(now.Add(time.Minute)) || now.Sub(s.Observed) > 15*time.Minute ||
		len(s.Runs) > 365 || json.Unmarshal(data, &raw) != nil {
		return snapshot{}, false
	}
	if s.Running != nil && (s.Running.Location() != time.UTC || !s.Running.Equal(j.slot(s.Observed))) {
		return snapshot{}, false
	}
	for i, r := range s.Runs {
		keys := []string{"scheduled_at", "started_at", "finished_at", "exit_status", "findings", "fixes_available", "error_category", "complete"}
		if r.Packages != nil {
			keys = append(keys, "packages")
			if j.source != "vps-vulnerability-audit" || !validPackages(raw.Runs[i], r) {
				return snapshot{}, false
			}
		}
		if !fields(raw.Runs[i], keys...) ||
			!r.Scheduled.Equal(j.slot(r.Scheduled)) || r.Scheduled.Location() != time.UTC || r.Started.Location() != time.UTC || r.Finished.Location() != time.UTC ||
			r.Started.Before(r.Scheduled) || r.Finished.Before(r.Started) || r.Finished.After(s.Observed) ||
			s.Running != nil && r.Scheduled.Equal(*s.Running) ||
			r.Exit < 0 || r.Exit > 255 || r.Findings < 0 || r.Fixes < 0 || r.Fixes > r.Findings ||
			j.source != "vps-vulnerability-audit" && r.Fixes != 0 {
			return snapshot{}, false
		}
		switch r.Error {
		case "none":
			if !r.Complete {
				return snapshot{}, false
			}
		case "decoder":
			if j.source != "vps-malware-scan" || r.Complete {
				return snapshot{}, false
			}
		case "execution", "partial":
			if r.Complete {
				return snapshot{}, false
			}
		default:
			return snapshot{}, false
		}
	}
	return s, true
}

func validPackages(data []byte, r Run) bool {
	var raw struct {
		Packages []json.RawMessage `json:"packages"`
	}
	if len(r.Packages) > 256 || len(r.Packages) != r.Findings || json.Unmarshal(data, &raw) != nil || len(raw.Packages) != len(r.Packages) {
		return false
	}
	fixes := 0
	names := map[string]bool{}
	for i, p := range r.Packages {
		if !fields(raw.Packages[i], "name", "fix_available") || !packageName.MatchString(p.Name) || names[p.Name] {
			return false
		}
		names[p.Name] = true
		if p.Fix {
			fixes++
		}
	}
	return fixes == r.Fixes
}

type Status struct {
	Observed  time.Time `json:"observed_at"`
	Source    string    `json:"source"`
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	Scheduled time.Time `json:"scheduled_at"`
	Next      time.Time `json:"next_at"`
	Enabled   *bool     `json:"enabled,omitempty"`
	Latest    *Run      `json:"latest,omitempty"`
	Severity  string    `json:"severity,omitempty"`
	Overdue   bool      `json:"overdue"`
}

func (v *Status) evaluate(s snapshot) {
	v.Observed = s.Observed
	v.Enabled = &s.Enabled
	r := v.Latest
	switch {
	case r != nil && r.Scheduled.Equal(v.Scheduled):
		// ClamAV exit 1 with confirmed detections is a finding.
		detection := v.Source == "vps-malware-scan" && r.Exit == 1 && r.Findings > 0
		switch {
		case r.Error == "execution" || r.Exit != 0 && !detection:
			v.State = "failed"
		case !r.Complete:
			v.State = "warning"
		default:
			v.State = "completed"
		}
		switch {
		case v.Source == "vps-malware-scan" && r.Findings > 0:
			v.Severity = "critical"
		case v.State != "completed" || r.Fixes > 0:
			v.Severity = "warning"
		}
	case !s.Enabled:
		v.State = "disabled"
	default:
		v.Overdue = s.Grace > 0 && !s.Observed.Before(v.Scheduled.Add(time.Duration(s.Grace)*time.Second))
		switch {
		case s.Running != nil && s.Running.Equal(v.Scheduled):
			v.State = "running"
		case v.Overdue:
			v.State = "overdue"
		default:
			v.State = "enabled"
		}
	}
}

// Schedule returns the allowlisted daily slots for a single host.
func Schedule(now time.Time) []Status {
	var out []Status
	for _, j := range jobs {
		slot := j.slot(now)
		out = append(out, Status{Source: j.source, Scheduled: slot, Next: slot.Add(24 * time.Hour), State: "unavailable"})
	}
	return out
}
