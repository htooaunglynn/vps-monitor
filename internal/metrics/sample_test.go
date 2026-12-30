package metrics

import (
	"strings"
	"testing"
	"time"
)

func TestDecode(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 15, 0, 0, time.UTC)
	const body = `{"schema_version":1,"server_id":"dev","source":"system","observed_at":"2026-01-01T00:00:00Z","cpu_percent":0,"mount":"/","memory_total_bytes":8,"memory_available_bytes":3,"disk_used_bytes":87,"disk_available_bytes":13}`
	s, err := Decode([]byte(body), now)
	if err != nil || s.DiskPercent() != 87 || s.MemoryPercent() != 62.5 {
		t.Fatal("valid sample rejected or miscalculated", err)
	}
	for _, change := range [][2]string{
		{"{", `{"extra":0,`}, {"{", `{"mount":"/",`}, {"}", "}{}"},
		{"schema_version", "Schema_version"}, {"version\":1", "version\":2"},
		{`"cpu_percent":0,`, ""}, {`"cpu_percent":0`, `"cpu_percent":null`},
		{":0,", ":101,"}, {":0,", ":1e400,"}, {"system", "users"}, {"/", "/other"},
		{":3,", ":9,"}, {":87,", ":-1,"}, {":87,", ":1.2,"}, {"87,\"disk_available_bytes\":13", "0,\"disk_available_bytes\":0"},
		{"00:00:00Z", "00:16:01Z"}, {"00:00:00Z", "00:00:00+01:00"},
	} {
		if _, err := Decode([]byte(strings.Replace(body, change[0], change[1], 1)), now); err == nil {
			t.Errorf("accepted change %q", change)
		}
	}
	if _, err := Decode([]byte(body), now.Add(time.Nanosecond)); err == nil {
		t.Fatal("accepted old sample")
	}
}
