// Package httpserver serves the private, read-only dashboard.
package httpserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
	"vps-monitor/internal/monitor"
)

const WebAddress = "127.0.0.1:8080"
const SessionCookie = "__Host-vps-monitor"

type Session struct {
	Owner, Approved, Revoked bool
	ExpiresAt                time.Time
}

// LookupSession must check current credential and session state on every call.
// Unknown digests return the zero session and no error.
type LookupSession func(context.Context, [32]byte) (Session, error)

// Only fields safe for the dashboard belong in these projections.
type Metric = monitor.Metric
type Alert = monitor.Alert
type Notification struct {
	ID       int64      `json:"id"`
	State    string     `json:"state"`
	Attempts int        `json:"attempts"`
	SentAt   *time.Time `json:"sent_at"`
}
type AuditEvent struct {
	ID    int64     `json:"id"`
	Event string    `json:"event"`
	At    time.Time `json:"at"`
}

type Security struct {
	monitor.View
	Daily []monitor.Section `json:"daily"`
}

type Page struct {
	Limit    int
	BeforeID int64 // exclusive, zero starts at newest
}

// Dashboard reads one configured server. Implementations must honor context,
// apply limits in storage, and return UTC times and short sanitized labels.
// Metrics are system / samples in [from,to), ascending. Lists use descending ID.
type Dashboard interface {
	Workloads(context.Context, time.Time) (monitor.Workloads, error)
	Security(context.Context, time.Time) (Security, error)
	Latest(context.Context) (*Metric, error) // nil when empty
	Metrics(ctx context.Context, from, to time.Time, limit int) ([]Metric, error)
	Alerts(context.Context, Page) ([]Alert, error)
	Notifications(context.Context, Page) ([]Notification, error)
	AuditLogs(context.Context, Page) ([]AuditEvent, error)
}

func NewWebServer(serverID string, lookup LookupSession, data Dashboard, now func() time.Time) *http.Server {
	return &http.Server{
		Addr: WebAddress, Handler: web{serverID, lookup, data, now},
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}
}

type web struct {
	serverID string
	lookup   LookupSession
	data     Dashboard
	now      func() time.Time
}

func (s web) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path := r.URL.EscapedPath()
	metricsPath := "/api/v1/servers/" + url.PathEscape(s.serverID) + "/metrics"
	switch path {
	case "/api/v1/workloads", "/api/v1/security", "/api/v1/overview", "/api/v1/alerts", "/api/v1/notifications/history", "/api/v1/audit-logs", metricsPath:
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.ContentLength != 0 || len(r.TransferEncoding) > 0 || len(r.URL.RawQuery) > 128 {
		http.Error(w, "invalid request", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	cookies := r.CookiesNamed(SessionCookie)
	if len(cookies) != 1 || cookies[0].Value == "" || len(cookies[0].Value) > 256 {
		http.Error(w, "unauthorized", 401)
		return
	}
	session, err := s.lookup(ctx, sha256.Sum256([]byte(cookies[0].Value)))
	if err != nil || ctx.Err() != nil {
		unavailable(w)
		return
	}
	now := s.now().UTC()
	if !session.Owner || !session.Approved || session.Revoked || !now.Before(session.ExpiresAt) {
		http.Error(w, "unauthorized", 401)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		http.Error(w, "invalid query", 400)
		return
	}
	switch path {
	case "/api/v1/workloads":
		if len(q) != 0 {
			http.Error(w, "invalid query", 400)
			return
		}
		data, err := s.data.Workloads(ctx, now)
		respond(ctx, w, data, err)
	case "/api/v1/security":
		if len(q) != 0 {
			http.Error(w, "invalid query", 400)
			return
		}
		data, err := s.data.Security(ctx, now)
		respond(ctx, w, data, err)
	case "/api/v1/overview":
		if len(q) != 0 {
			http.Error(w, "invalid query", 400)
			return
		}
		latest, err := s.data.Latest(ctx)
		freshness := "missing"
		if latest != nil {
			freshness = "fresh"
			if now.Sub(latest.ObservedAt) >= 15*time.Minute {
				freshness = "stale"
			}
		}
		respond(ctx, w, map[string]any{"server_id": s.serverID, "as_of": now, "latest": latest, "freshness": freshness}, err)
	case metricsPath:
		window := map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour}[q.Get("range")]
		if len(q) != 1 || len(q["range"]) != 1 || window == 0 {
			http.Error(w, "invalid range", 400)
			return
		}
		from := now.Add(-window)
		limit := int(window/(5*time.Minute)) + 1 // partial slots at both edges
		rows, err := s.data.Metrics(ctx, from, now, limit)
		if len(rows) > limit {
			unavailable(w)
			return
		}
		if rows == nil {
			rows = []Metric{}
		}
		respond(ctx, w, map[string]any{"server_id": s.serverID, "from": from, "to": now, "resolution": "5m", "items": rows}, err)
	case "/api/v1/alerts":
		list(ctx, w, q, s.data.Alerts)
	case "/api/v1/notifications/history":
		list(ctx, w, q, s.data.Notifications)
	case "/api/v1/audit-logs":
		list(ctx, w, q, s.data.AuditLogs)
	}
}

func list[T any](ctx context.Context, w http.ResponseWriter, q url.Values, read func(context.Context, Page) ([]T, error)) {
	page := Page{Limit: 50}
	for key, values := range q {
		n, err := strconv.ParseUint(values[0], 10, 63)
		if len(values) != 1 || err != nil || n == 0 {
			http.Error(w, "invalid page", 400)
			return
		}
		switch {
		case key == "limit" && n <= 100:
			page.Limit = int(n)
		case key == "before_id":
			page.BeforeID = int64(n)
		default:
			http.Error(w, "invalid page", 400)
			return
		}
	}
	rows, err := read(ctx, page)
	if len(rows) > page.Limit {
		unavailable(w)
		return
	}
	if rows == nil {
		rows = []T{}
	}
	respond(ctx, w, map[string]any{"items": rows}, err)
}

func unavailable(w http.ResponseWriter) { http.Error(w, "unavailable", 503) }

func respond(ctx context.Context, w http.ResponseWriter, v any, err error) {
	if err != nil || ctx.Err() != nil {
		unavailable(w)
		return
	}
	body, err := json.Marshal(v)
	if err != nil || len(body) > 1<<20 {
		unavailable(w)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}
