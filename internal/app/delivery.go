package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"time"

	"vps-monitor/internal/history"
	"vps-monitor/internal/ingest"
)

// Timer and operator commands only touch SQLite. Only serve reads webhooks.
func deliveryCommand(ctx context.Context, args []string, out io.Writer, now time.Time) error {
	if len(args) < 3 || args[len(args)-2] != "--config" {
		return usage
	}
	path := args[len(args)-1]
	args = args[:len(args)-2]
	cfg, err := ingest.Load(path)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	switch {
	case len(args) == 1 && args[0] == "report":
		key, err := history.QueueReport(ctx, cfg.Database, cfg.Server, cfg.Report.Environment, now)
		if err != nil {
			return errors.New("daily report unavailable, check system storage")
		}
		return json.NewEncoder(out).Encode(map[string]string{"event_key": key})
	case len(args) == 2 && args[0] == "slack" && args[1] == "status":
		status, err := history.SlackStatus(ctx, cfg.Database)
		if err != nil {
			return errors.New("delivery status unavailable")
		}
		return json.NewEncoder(out).Encode(struct {
			Enabled bool `json:"enabled"`
			history.QueueStatus
		}{cfg.Slack.Enabled, status})
	case len(args) == 3 && args[0] == "slack" && args[1] == "retry-failed":
		if history.RetryFailed(ctx, cfg.Database, args[2]) != nil {
			return errors.New("failed event could not be requeued")
		}
		return nil
	default:
		return usage
	}
}
