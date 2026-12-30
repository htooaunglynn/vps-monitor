package metrics

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"time"
)

type Sample struct {
	ServerID, Source, Mount                               string
	ObservedAt                                            time.Time
	CPU                                                   float64
	MemoryTotal, MemoryAvailable, DiskUsed, DiskAvailable int64
}

func (s Sample) DiskPercent() float64 {
	return 100 * float64(s.DiskUsed) / (float64(s.DiskUsed) + float64(s.DiskAvailable))
}

func (s Sample) MemoryPercent() float64 {
	return 100 * float64(s.MemoryTotal-s.MemoryAvailable) / float64(s.MemoryTotal)
}

var invalid = errors.New("invalid system sample")

// Decode requires every field exactly once, including fields where zero is valid.
func Decode(body []byte, now time.Time) (Sample, error) {
	var s Sample
	var version int
	var observed string
	fields := map[string]any{
		"schema_version": &version, "server_id": &s.ServerID, "source": &s.Source,
		"observed_at": &observed, "cpu_percent": &s.CPU, "mount": &s.Mount,
		"memory_total_bytes": &s.MemoryTotal, "memory_available_bytes": &s.MemoryAvailable,
		"disk_used_bytes": &s.DiskUsed, "disk_available_bytes": &s.DiskAvailable,
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return Sample{}, invalid
	}
	for d.More() {
		key, err := d.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil {
			return Sample{}, invalid
		}
		var value json.RawMessage
		if d.Decode(&value) != nil || bytes.Equal(value, []byte("null")) || json.Unmarshal(value, fields[name]) != nil {
			return Sample{}, invalid
		}
		delete(fields, name)
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || len(fields) != 0 || d.Decode(new(any)) != io.EOF {
		return Sample{}, invalid
	}
	at, err := time.Parse(time.RFC3339, observed)
	if err != nil || observed != at.UTC().Format(time.RFC3339Nano) ||
		at.After(now.Add(time.Minute)) || at.Before(now.Add(-15*time.Minute)) ||
		version != 1 || s.ServerID == "" || s.Source != "system" || s.Mount != "/" ||
		s.CPU < 0 || s.CPU > 100 || s.MemoryTotal <= 0 || s.MemoryAvailable < 0 ||
		s.MemoryAvailable > s.MemoryTotal || s.DiskUsed < 0 || s.DiskAvailable < 0 ||
		(s.DiskUsed == 0 && s.DiskAvailable == 0) {
		return Sample{}, invalid
	}
	s.ObservedAt = at
	return s, nil
}

var ErrConflict = errors.New("occupied sample slot")
