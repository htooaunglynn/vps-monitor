package ingest

import (
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"vps-monitor/internal/history"
)

// These optional local counters never come from request fields. Never attach
// a current counter to a historical retry.
func trends(iface string, observed, now time.Time) history.Trends {
	if age := now.Sub(observed); age < 0 || age > 10*time.Second {
		return history.Trends{}
	}
	read := func(path string) string {
		f, err := os.Open(path)
		if err != nil {
			return ""
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 65537))
		if err != nil || len(b) > 65536 {
			return ""
		}
		return string(b)
	}
	mem := read("/proc/meminfo")
	var net string
	if iface != "" {
		net = read("/proc/net/dev")
	}
	return parseTrends(iface, mem, net)
}

func parseTrends(iface, mem, net string) history.Trends {
	var v history.Trends
	counters := map[string]int64{}
	for _, line := range strings.Split(mem, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != "SwapTotal:" && fields[0] != "SwapFree:" {
			continue
		}
		if len(fields) != 3 || fields[2] != "kB" {
			break
		}
		n, err := strconv.ParseUint(fields[1], 10, 53)
		if _, dup := counters[fields[0]]; err != nil || dup {
			counters = nil
			break
		}
		counters[fields[0]] = int64(n) * 1024
	}
	if used := counters["SwapTotal:"] - counters["SwapFree:"]; len(counters) == 2 && used >= 0 {
		v.Swap = &used
	}
	for _, line := range strings.Split(net, "\n") {
		name, values, ok := strings.Cut(line, ":")
		if !ok || iface == "" || strings.TrimSpace(name) != iface {
			continue
		}
		fields := strings.Fields(values)
		if len(fields) != 16 {
			break
		}
		rx, e1 := strconv.ParseUint(fields[0], 10, 63)
		tx, e2 := strconv.ParseUint(fields[8], 10, 63)
		if e1 == nil && e2 == nil {
			v.Interface = iface
			v.RX = int64(rx)
			v.TX = int64(tx)
		}
		break
	}
	return v
}
