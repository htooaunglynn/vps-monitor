package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"vps-monitor/internal/alerts"
)

func format(j job) (string, bool, error) {
	var p struct {
		Server  string           `json:"server_id"`
		Event   alerts.DiskEvent `json:"event"`
		At      time.Time        `json:"observed_at"`
		Disk    float64          `json:"disk_percent"`
		Summary string           `json:"summary"`
	}
	invalid := errors.New("invalid message")
	if json.Unmarshal([]byte(j.payload), &p) != nil {
		return "", false, invalid
	}
	if j.destination == Daily {
		if p.Summary == "" || len(p.Summary) > 2800 {
			return "", false, invalid
		}
		return p.Summary, false, nil
	}
	level := map[alerts.DiskEvent]string{alerts.OpenWarning: "Warning", alerts.OpenCritical: "Critical", alerts.Escalate: "Critical", alerts.Recover: "Recovered"}[p.Event]
	if level == "" || p.At.IsZero() || p.Server == "" || len(p.Server) > 64 {
		return "", false, invalid
	}
	loc, err := time.LoadLocation("Asia/Yangon")
	if err != nil {
		return "", false, err
	}
	text := fmt.Sprintf("[mock] %s | %s | Disk / %.2f%% | %s MMT\nCheck root filesystem usage.", p.Server, level, p.Disk, p.At.In(loc).Format("2006-01-02 15:04"))
	return text, p.Event == alerts.OpenCritical || p.Event == alerts.Escalate, nil
}

func (d *Dispatcher) post(ctx context.Context, destination, text string) result {
	bad := result{code: "bad_destination", permanent: true}
	u, err := url.Parse(d.endpoint)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return bad
	}
	u.Path = "/" + destination
	body, err := json.Marshal(map[string]any{"text": text, "mrkdwn": false, "blocks": []any{
		map[string]any{"type": "section", "text": map[string]string{"type": "plain_text", "text": text}},
	}})
	if err != nil {
		return result{code: "invalid_payload", permanent: true}
	}
	req, err := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if err != nil {
		return bad
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return result{code: "uncertain"}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil {
		return result{code: "uncertain"}
	}
	retry := time.Duration(0)
	if seconds, err := strconv.ParseUint(resp.Header.Get("Retry-After"), 10, 32); err == nil {
		retry = time.Duration(seconds) * time.Second
	}
	switch {
	case resp.StatusCode == 200 && len(data) <= 1024 && strings.TrimSpace(string(data)) == "ok":
		return result{}
	case resp.StatusCode == 429:
		return result{code: "rate_limited", wait: retry}
	case resp.StatusCode >= 500:
		return result{code: "server_error", wait: retry}
	case resp.StatusCode == 408 || resp.StatusCode == 200:
		return result{code: "uncertain", wait: retry}
	default:
		return bad
	}
}
