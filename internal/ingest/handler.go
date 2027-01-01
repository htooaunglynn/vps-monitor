package ingest

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"time"

	"vps-monitor/internal/history"
)

type authorizedPeer struct{}

type receiver struct {
	store *history.SystemStore
	token []byte
	limit int64
	now   func() time.Time
	log   *slog.Logger
	users *Selection
	iface string
}

func (h receiver) source() string {
	if h.users != nil {
		return "users"
	}
	return "system"
}

func (h receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	code := h.receive(w, r)
	level := slog.LevelInfo
	if code >= 400 {
		level = slog.LevelWarn
	}
	if code >= 500 {
		level = slog.LevelError
	}
	h.log.Log(r.Context(), level, "local ingestion", "source", h.source(), "event", "ingest", "duration", time.Since(start), "code", code)
	w.WriteHeader(code)
}

func (h receiver) receive(w http.ResponseWriter, r *http.Request) int {
	if r.Method != "POST" || r.URL.EscapedPath() != "/api/v1/ingest/"+h.source() || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return 404
	}
	auth := r.Header.Values("Authorization")
	if r.Context().Value(authorizedPeer{}) != true || len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), h.token) != 1 {
		return 403
	}
	kind, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || kind != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
		return 415
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, h.limit))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return 413
		}
		return 400
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if h.users != nil {
		a, server, e := decodeAgent(data, *h.users)
		err = e
		if err == nil {
			err = h.store.AcceptAgent(ctx, server, a, h.now().UTC())
		}
	} else {
		m, e := decode(data)
		if e != nil {
			return 400
		}
		now := h.now().UTC()
		err = h.store.AcceptWithTrends(ctx, m, now, trends(h.iface, m.Observed, now))
	}
	switch {
	case err == nil:
		return 204
	case errors.Is(err, history.ErrSample):
		return 400
	case errors.Is(err, history.ErrScope):
		return 403
	case errors.Is(err, history.ErrConflict):
		return 409
	default:
		return 503
	}
}

var utcTimestamp = regexp.MustCompile(`^"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z"$`)

// Match keys exactly once. Ordinary struct decoding accepts case aliases,
// missing fields, duplicate keys and null numeric values.
func decode(data []byte) (history.Sample, error) {
	var m history.Sample
	fields := map[string]any{
		"schema_version": &m.Version, "server_id": &m.Server, "source": &m.Source, "mount": &m.Mount,
		"observed_at": &m.Observed, "cpu_percent": &m.CPU, "memory_total_bytes": &m.Total,
		"memory_available_bytes": &m.Available, "disk_used_bytes": &m.Used, "disk_available_bytes": &m.Free,
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return m, history.ErrSample
	}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || fields[k] == nil {
			return m, history.ErrSample
		}
		var raw json.RawMessage
		if d.Decode(&raw) != nil || string(raw) == "null" || json.Unmarshal(raw, fields[k]) != nil {
			return m, history.ErrSample
		}
		if k == "observed_at" && !utcTimestamp.Match(raw) {
			return m, history.ErrSample
		}
		delete(fields, k)
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') || len(fields) != 0 || d.Decode(new(any)) != io.EOF {
		return m, history.ErrSample
	}
	return m, nil
}
