// Package notifications drains the SQLite outbox. Only the daemon sends.
package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vps-monitor/internal/history"
)

type Worker struct {
	Store           *history.SystemStore
	Daily, Incident string
	Timeout         time.Duration
	Retry           [history.MaxAttempts - 1]time.Duration
	Now             func() time.Time
	Log             *slog.Logger
	transport       http.RoundTripper
}

func (w *Worker) Run(ctx context.Context) {
	if w.transport == nil {
		transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true}
		defer transport.CloseIdleConnections()
		w.transport = transport
	}
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			sent, err := w.dispatch(ctx)
			if err != nil && ctx.Err() == nil {
				w.Log.Error("Slack queue unavailable", "source", "slack", "event", "dispatch", "code", "storage")
			}
			wait := 5 * time.Second
			if sent {
				wait = time.Second
			}
			timer.Reset(wait)
		}
	}
}

func (w *Worker) dispatch(ctx context.Context) (bool, error) {
	claim, cancel := context.WithTimeout(ctx, 3*time.Second)
	d, err := w.Store.Claim(claim, w.Now())
	cancel()
	if err != nil || d == nil {
		return false, err
	}
	start := time.Now()
	result := w.post(ctx, d)
	now := w.Now().UTC()
	var next time.Time
	if result.retry && d.Attempt < history.MaxAttempts {
		next = now.Add(w.Retry[d.Attempt-1])
		if result.pause.After(next) {
			next = result.pause
		}
	}
	// Cancellation may happen after provider acceptance. Record the outcome
	// under a separate short deadline before the database is closed.
	finish, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer stop()
	err = w.Store.Finish(finish, *d, now, result.code, next, result.pause)
	level := slog.LevelInfo
	if result.code != "" {
		level = slog.LevelWarn
	}
	w.Log.Log(finish, level, "Slack delivery", "source", "slack", "event", d.Key, "duration", time.Since(start), "attempt", d.Attempt, "code", result.code)
	return true, err
}

type outcome struct {
	code  string
	retry bool
	pause time.Time
}

func (w *Worker) post(ctx context.Context, d *history.Delivery) outcome {
	var endpoint string
	switch d.Destination {
	case "daily":
		endpoint = w.Daily
	case "incident":
		endpoint = w.Incident
	default:
		return outcome{code: "destination"}
	}
	if len(d.Text) == 0 || len(d.Text) > 3000 {
		return outcome{code: "invalid_message"}
	}
	text := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(d.Text)
	body, err := json.Marshal(map[string]any{"text": text, "mrkdwn": false, "unfurl_links": false, "unfurl_media": false})
	if err != nil {
		return outcome{code: "invalid_message"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return outcome{code: "destination"}
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: w.Timeout, Transport: w.transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return transportFailure(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
		if err != nil {
			return transportFailure(err)
		}
		if len(b) > 1024 || strings.TrimSpace(string(b)) != "ok" {
			return outcome{code: "unexpected_response"}
		}
		return outcome{}
	}
	result := outcome{code: fmt.Sprintf("http_%d", resp.StatusCode)}
	if resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500 {
		result.retry = true
		result.pause = retryAfter(resp.Header.Get("Retry-After"), w.Now())
	}
	return result
}

func transportFailure(err error) outcome {
	code := "transport"
	if errors.Is(err, context.DeadlineExceeded) {
		code = "timeout"
	}
	return outcome{code: code, retry: true}
}

func retryAfter(value string, now time.Time) time.Time {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return now.Add(time.Duration(seconds) * time.Second)
	}
	at, _ := http.ParseTime(value)
	return at
}
