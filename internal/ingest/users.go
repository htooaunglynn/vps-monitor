package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/user"
	"regexp"
	"slices"
	"strconv"
	"time"

	"vps-monitor/internal/history"
	"vps-monitor/internal/monitor"
)

type Selection struct {
	Services   []string `toml:"services"`
	Containers []string `toml:"containers"`
}

func ServeUsers(ctx context.Context, c Config, log *slog.Logger) error {
	account, err := user.Lookup("agent")
	if err != nil {
		return badConfig
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil || uid == 0 || int(uid) == os.Geteuid() || os.Geteuid() == 0 {
		return badConfig
	}
	b, err := readFile("/etc/vps-monitor/users.token", 44, true)
	b = bytes.TrimSuffix(b, []byte("\n"))
	if err != nil || !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).Match(b) {
		return badConfig
	}
	for _, names := range [][]string{c.Users.Services, c.Users.Containers} {
		if len(names) > 8 {
			return badConfig
		}
		for i, name := range names {
			if !alias.MatchString(name) || slices.Contains(names[:i], name) {
				return badConfig
			}
		}
	}
	l, err := listen(System{Socket: "/run/vps-monitor-users/ingest.sock", Mode: "0660"})
	if err != nil {
		return err
	}
	defer l.Close()
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	store, err := history.OpenSystem(start, c.Database, c.Server, c.Disk, time.Now().UTC())
	if err != nil {
		return badConfig
	}
	defer store.Close()
	h := receiver{store: store, token: append([]byte("Bearer "), b...), limit: 16384, now: time.Now, log: log, users: &c.Users}
	return serve(ctx, l, uint32(uid), h)
}

// Require each field exactly once, including explicitly unavailable counters.
func object(data []byte, keys ...string) (map[string]json.RawMessage, bool) {
	d := json.NewDecoder(bytes.NewReader(data))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, false
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		name, ok := t.(string)
		if err != nil || !ok || !slices.Contains(keys, name) || out[name] != nil {
			return nil, false
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil {
			return nil, false
		}
		out[name] = raw
	}
	_, err = d.Token()
	return out, err == nil && len(out) == len(keys) && d.Decode(new(any)) == io.EOF
}

func states(data []byte, names, allowed []string) ([]monitor.WorkloadState, bool) {
	var rows []json.RawMessage
	if json.Unmarshal(data, &rows) != nil || rows == nil || len(rows) != len(names) {
		return nil, false
	}
	seen := map[string]bool{}
	result := []monitor.WorkloadState{}
	for _, raw := range rows {
		var w monitor.WorkloadState
		if _, ok := object(raw, "alias", "state", "restarts"); !ok || json.Unmarshal(raw, &w) != nil || seen[w.Alias] || !slices.Contains(names, w.Alias) || !slices.Contains(allowed, w.State) || w.Restarts != nil && (*w.Restarts < 0 || *w.Restarts > 9999999999) {
			return nil, false
		}
		seen[w.Alias] = true
		result = append(result, w)
	}
	return result, true
}

func pressure(raw []byte) (*float64, bool) {
	if string(raw) == "null" {
		return nil, true
	}
	p, ok := object(raw, "avg10", "avg60", "avg300", "total_us")
	if !ok {
		return nil, false
	}
	var avg float64
	for _, name := range []string{"avg300", "avg60", "avg10"} {
		if string(p[name]) == "null" || json.Unmarshal(p[name], &avg) != nil || avg < 0 || avg > 100 {
			return nil, false
		}
	}
	var total uint64
	return &avg, string(p["total_us"]) != "null" && json.Unmarshal(p["total_us"], &total) == nil && total <= 1<<53-1
}

func memory(raw []byte) (*monitor.AgentMemory, bool) {
	if string(raw) == "null" {
		return nil, true
	}
	m, ok := object(raw, "current_bytes", "high_bytes", "max_bytes", "swap_current_bytes", "swap_max_bytes", "pressure", "oom", "oom_kill", "oom_delta", "oom_kill_delta")
	if !ok {
		return nil, false
	}
	var v monitor.AgentMemory
	for _, name := range []string{"current_bytes", "swap_current_bytes", "oom", "oom_kill", "oom_delta", "oom_kill_delta"} {
		var n *int64
		if json.Unmarshal(m[name], &n) != nil || n != nil && (*n < 0 || *n > 1<<53-1) {
			return nil, false
		}
		switch name {
		case "current_bytes":
			v.Current = n
		case "swap_current_bytes":
			v.Swap = n
		case "oom_kill_delta":
			v.Kills = n
		}
	}
	for _, name := range []string{"high_bytes", "max_bytes", "swap_max_bytes"} {
		var n *monitor.Limit
		if json.Unmarshal(m[name], &n) != nil {
			return nil, false
		}
		switch name {
		case "high_bytes":
			v.High = n
		case "max_bytes":
			v.Max = n
		}
	}
	p, ok := object(m["pressure"], "some", "full")
	if !ok {
		return nil, false
	}
	v.Some, ok = pressure(p["some"])
	if !ok {
		return nil, false
	}
	v.Full, ok = pressure(p["full"])
	return &v, ok
}

func decodeAgent(data []byte, sel Selection) (monitor.Agent, string, error) {
	var a monitor.Agent
	var server string
	fields, ok := object(data, "schema_version", "server_id", "source", "observed_at", "memory", "services", "docker")
	if !ok || string(fields["schema_version"]) != "1" || !utcTimestamp.Match(fields["observed_at"]) || json.Unmarshal(fields["observed_at"], &a.ObservedAt) != nil || json.Unmarshal(fields["server_id"], &server) != nil || json.Unmarshal(fields["source"], &a.Source) != nil {
		return a, server, history.ErrSample
	}
	if a.Source != "users" {
		return a, server, history.ErrScope
	}
	docker, ok := object(fields["docker"], "state", "containers")
	if !ok || json.Unmarshal(docker["state"], &a.Docker) != nil || a.Docker != "active" && a.Docker != "unknown" {
		return a, server, history.ErrSample
	}
	a.Memory, ok = memory(fields["memory"])
	if !ok {
		return a, server, history.ErrSample
	}
	a.Services, ok = states(fields["services"], sel.Services, []string{"active", "inactive", "failed", "activating", "deactivating", "reloading", "maintenance", "refreshing", "unknown"})
	if !ok {
		return a, server, history.ErrSample
	}
	a.Containers, ok = states(docker["containers"], sel.Containers, []string{"created", "running", "paused", "restarting", "removing", "exited", "dead", "unknown"})
	if !ok {
		return a, server, history.ErrSample
	}
	if a.Docker == "unknown" {
		for _, w := range a.Containers {
			if w.State != "unknown" || w.Restarts != nil {
				return a, server, history.ErrSample
			}
		}
	}
	return a, server, nil
}
