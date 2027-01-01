package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"vps-monitor/internal/history"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	*Worker
	path string
	now  time.Time
	logs bytes.Buffer
}

func newFixture(t *testing.T, handler http.HandlerFunc) *fixture {
	t.Helper()
	// The default mock exchanges HTTP messages entirely in memory.
	base := "https://fixture.invalid"
	var transport http.RoundTripper = mockTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		return response.Result(), nil
	})
	if os.Getenv("VPS_MONITOR_TEST_LOOPBACK") == "1" {
		server := httptest.NewTLSServer(handler)
		t.Cleanup(server.Close)
		base, transport = server.URL, server.Client().Transport
	}
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	f := &fixture{Worker: &Worker{
		Daily: base + "/daily", Incident: base + "/incident",
		transport: transport, Timeout: 2 * time.Second,
		Retry: [4]time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour},
	}, path: filepath.Join(dir, "monitor.sqlite"), now: time.Date(2026, 1, 1, 1, 30, 0, 0, time.UTC)}
	f.Log = slog.New(slog.NewJSONHandler(&f.logs, nil))
	f.Now = func() time.Time { return f.now }
	f.open(t)
	t.Cleanup(func() { f.Store.Close() })
	return f
}

func (f *fixture) open(t *testing.T) {
	var err error
	f.Store, err = history.OpenSystem(t.Context(), f.path, "fixture", history.DiskPolicy{Mount: "/", Warning: 85, Critical: 95, Recovery: 80}, f.now)
	must(t, err)
}

func (f *fixture) incident(t *testing.T) {
	must(t, f.Store.Accept(t.Context(), history.Sample{Server: "fixture", Version: 1, Mount: "/", Source: "system", Observed: f.now, CPU: 40, Total: 1024, Available: 512, Used: 96, Free: 4}, f.now))
}
func (f *fixture) run(t *testing.T, want bool) {
	t.Helper()
	got, err := f.dispatch(t.Context())
	must(t, err)
	if got != want {
		t.Fatalf("attempt=%v want %v at %s", got, want, f.now)
	}
}

func TestRateLimitRestartAndRouting(t *testing.T) {
	var incident, daily atomic.Int32
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
		var v struct {
			Text string `json:"text"`
		}
		if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || json.NewDecoder(r.Body).Decode(&v) != nil || !strings.Contains(v.Text, "fixture") {
			t.Error("invalid request")
		}
		switch r.URL.Path {
		case "/incident":
			if !strings.Contains(v.Text, "critical") || !strings.Contains(v.Text, "96.00%") {
				t.Error("invalid incident")
			}
			if incident.Add(1) == 1 {
				w.Header().Set("Retry-After", "180")
				http.Error(w, "sensitive provider error", 429)
				return
			}
		case "/daily":
			daily.Add(1)
			if !strings.Contains(v.Text, "08:00 MMT") {
				t.Error("wrong report")
			}
		default:
			t.Error("unexpected destination")
		}
		io.WriteString(w, "ok")
	})
	f.incident(t)
	f.run(t, true)
	must(t, f.Store.Close())
	f.open(t)
	_, err := history.QueueReport(t.Context(), f.path, "fixture", "test", f.now)
	must(t, err)
	f.run(t, true)
	f.now = f.now.Add(179 * time.Second)
	f.run(t, false)
	f.now = f.now.Add(time.Second)
	f.run(t, true)
	f.run(t, false)
	v, err := history.SlackStatus(t.Context(), f.path)
	must(t, err)
	if v.Counts["sent"] != 2 || daily.Load() != 1 || incident.Load() != 2 || strings.Contains(f.logs.String(), "sensitive") {
		t.Fatal(v)
	}
}

func TestBoundedRetries(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private text", 503) })
	f.incident(t)
	f.run(t, true)
	for _, delay := range f.Retry {
		f.now = f.now.Add(delay - time.Second)
		f.run(t, false)
		f.now = f.now.Add(time.Second)
		f.run(t, true)
	}
	f.now = f.now.Add(24 * time.Hour)
	f.run(t, false)
	v, err := history.SlackStatus(t.Context(), f.path)
	must(t, err)
	if len(v.Failed) != 1 || v.Failed[0].Attempts != 5 || v.Failed[0].Code != "http_503" {
		t.Fatal(v)
	}
}

func TestPermanentFailure(t *testing.T) {
	for _, code := range []int{400, 403, 404, 307} {
		var calls atomic.Int32
		f := newFixture(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "/secret")
			http.Error(w, "secret payload", code)
		})
		f.incident(t)
		f.run(t, true)
		f.now = f.now.Add(time.Hour)
		f.run(t, false)
		status, err := history.SlackStatus(t.Context(), f.path)
		must(t, err)
		if len(status.Failed) != 1 || calls.Load() != 1 || strings.Contains(f.logs.String(), "secret") {
			t.Fatal(status)
		}
	}
}

type mockTransport func(*http.Request) (*http.Response, error)

func (f mockTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestTimeoutAfterAcceptance(t *testing.T) {
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	f.incident(t)
	transport := f.transport
	f.transport = mockTransport(func(r *http.Request) (*http.Response, error) {
		if _, ok := r.Context().Deadline(); !ok {
			t.Error("missing timeout")
		}
		resp, err := transport.RoundTrip(r)
		if err != nil {
			return nil, err
		}
		resp.Body.Close()
		// Lose the response after the mock accepted the POST.
		return nil, errors.Join(context.DeadlineExceeded, errors.New("secret URL"))
	})
	f.run(t, true)
	f.run(t, false)
	if !strings.Contains(f.logs.String(), "timeout") || strings.Contains(f.logs.String(), "secret") {
		t.Fatal("missing or unsafe timeout log")
	}
	f.transport = transport
	f.now = f.now.Add(time.Minute)
	f.run(t, true)
	status, err := history.SlackStatus(t.Context(), f.path)
	must(t, err)
	if status.Counts["sent"] != 1 {
		t.Fatal(status)
	}
}

func TestWorkerLeavesStoreAvailable(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := newFixture(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	f.incident(t)
	original := f.transport
	f.transport = mockTransport(func(r *http.Request) (*http.Response, error) {
		// The database has a single connection. A transaction spanning HTTP
		// would prevent this second committed measurement.
		write, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		at := f.now.Add(5 * time.Minute)
		err := f.Store.Accept(write, history.Sample{Server: "fixture", Version: 1, Mount: "/", Source: "system", Observed: at, CPU: 20, Total: 1024, Available: 512, Used: 80, Free: 20}, at)
		if err != nil {
			t.Error(err)
		}
		response, err := original.RoundTrip(r)
		if err != nil {
			cancel()
			return nil, err
		}
		// Stop on body close, after the client has read the acceptance.
		response.Body = cancelOnClose{response.Body, cancel}
		return response, nil
	})
	done := make(chan struct{})
	go func() { defer close(done); f.Run(ctx) }()
	select {
	case <-done:
	case <-time.After(6 * time.Second):
		t.Fatal("worker shutdown timed out")
	}
	v, err := history.SlackStatus(t.Context(), f.path)
	must(t, err)
	if v.Counts["sent"] != 1 || v.Counts["pending"] != 1 {
		t.Fatal(v)
	}
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelOnClose) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}
