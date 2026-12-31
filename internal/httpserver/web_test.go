package httpserver

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/monitor"
)

const metrics = "/api/v1/servers/test-host/metrics"
const overview = "/api/v1/overview"

type fixture struct {
	now            time.Time
	session        Session
	latest         *Metric
	err            error
	authErr        error
	lookups, reads int
	page           Page
	from, to       time.Time
	limit          int
	server         *http.Server
}

func setup() *fixture {
	f := &fixture{now: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)}
	f.session = Session{Owner: true, Approved: true, ExpiresAt: f.now.Add(time.Hour)}
	f.server = NewWebServer("test-host", func(ctx context.Context, digest [32]byte) (Session, error) {
		f.lookups++
		if _, ok := ctx.Deadline(); !ok {
			panic("unbounded session lookup")
		}
		if digest != sha256.Sum256([]byte("browser")) {
			return Session{}, nil
		}
		return f.session, f.authErr
	}, f, func() time.Time { return f.now })
	return f
}
func (f *fixture) Workloads(context.Context, time.Time) (monitor.Workloads, error) {
	f.reads++
	return monitor.Workloads{}, f.err
}
func (f *fixture) Security(context.Context, time.Time) (Security, error) {
	f.reads++
	return Security{}, f.err
}
func (f *fixture) Latest(context.Context) (*Metric, error) { f.reads++; return f.latest, f.err }
func (f *fixture) Metrics(_ context.Context, from, to time.Time, limit int) ([]Metric, error) {
	f.reads++
	f.from, f.to, f.limit = from, to, limit
	return []Metric{{ObservedAt: from, CPU: 17}}, nil
}
func (f *fixture) Alerts(_ context.Context, p Page) ([]Alert, error) {
	f.reads++
	f.page = p
	return nil, nil
}
func (f *fixture) Notifications(_ context.Context, p Page) ([]Notification, error) {
	f.reads++
	f.page = p
	return []Notification{{ID: 3, State: "sent"}}, nil
}
func (f *fixture) AuditLogs(_ context.Context, p Page) ([]AuditEvent, error) {
	f.reads++
	f.page = p
	return []AuditEvent{{ID: 2, Event: "login"}}, nil
}

func (f *fixture) check(t *testing.T, method, path, cookie string, status int) string {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	req.Header.Set("Authorization", "Bearer test-local-token")
	req.Header.Set("X-Forwarded-User", "owner")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: cookie})
	}
	w := httptest.NewRecorder()
	f.server.Handler.ServeHTTP(w, req)
	if w.Code != status || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || strings.Contains(w.Body.String(), "private detail") {
		t.Fatalf("%s %s: status %d, headers %v", method, path, w.Code, w.Header())
	}
	return w.Body.String()
}

func TestWebIsolation(t *testing.T) {
	f := setup()
	if f.server.Addr != "127.0.0.1:8080" {
		t.Fatal(f.server.Addr)
	}
	for _, path := range []string{
		"/api/v1/ingest/system", "/api/v1/ingest/services", "/api/v1/ingest/security",
		"/api/v1/ingest/maintenance", "/api/v1/ingest/users", "/api/v1/ingest/docker",
		"/api/v1/control", "/api/v1/control/auth/approve", "/api/v1/admin/revoke",
		"/api/v1/auth/invite", "/api/v1/auth/logout-all", "/api/v1/slack/retry-failed",
		"/api/v1/ingest%2fsystem", "/api/v1/overview/../control", "/healthz",
		"/api/v1/servers/other/metrics", "/api/v1/servers/test-host/docker",
	} {
		for _, method := range []string{"GET", "POST", "PUT", "DELETE", "OPTIONS", "HEAD"} {
			f.check(t, method, path, "browser", 404)
		}
	}
	if f.lookups != 0 || f.reads != 0 {
		t.Fatal("private backend reached")
	}
}

func TestWebOwnerOnly(t *testing.T) {
	f := setup()
	for _, path := range []string{overview, "/api/v1/workloads", "/api/v1/security", metrics + "?range=1h", "/api/v1/alerts", "/api/v1/notifications/history", "/api/v1/audit-logs"} {
		f.check(t, "POST", path, "browser", 405)
		f.check(t, "GET", path, "", 401)
		f.check(t, "GET", path, "test-local-token", 401)
		f.session.Owner = false
		f.check(t, "GET", path, "browser", 401)
		f.session.Owner = true
		f.session.Approved = false
		f.check(t, "GET", path, "browser", 401)
		f.session.Approved = true
	}
	f.session.Revoked = true
	f.check(t, "GET", overview, "browser", 401)
	f.session.Revoked = false
	f.now = f.session.ExpiresAt
	f.check(t, "GET", overview, "browser", 401)
	f.authErr = errors.New("private detail")
	f.check(t, "GET", overview, "browser", 503)
	if f.reads != 0 {
		t.Fatal("unauthorized read")
	}
}

func TestWebReads(t *testing.T) {
	f := setup()
	for path, want := range map[string]string{
		"/api/v1/workloads":             `"freshness"`,
		"/api/v1/security":              `"services"`,
		overview:                        `"latest":null`,
		"/api/v1/alerts":                `"items":[]`,
		"/api/v1/notifications/history": `"state":"sent"`,
		"/api/v1/audit-logs":            `"event":"login"`,
	} {
		if got := f.check(t, "GET", path, "browser", 200); !strings.Contains(got, want) {
			t.Fatal(got)
		}
	}
	if f.page != (Page{Limit: 50}) {
		t.Fatal(f.page)
	}
	f.check(t, "GET", "/api/v1/alerts?limit=100&before_id=19", "browser", 200)
	if f.page != (Page{Limit: 100, BeforeID: 19}) {
		t.Fatal(f.page)
	}
	for key, d := range map[string]time.Duration{"1h": time.Hour, "24h": 24 * time.Hour, "7d": 168 * time.Hour} {
		got := f.check(t, "GET", metrics+"?range="+key, "browser", 200)
		if f.from != f.now.Add(-d) || f.to != f.now || f.limit != int(d/(5*time.Minute))+1 || !strings.Contains(got, `"cpu_percent":17`) {
			t.Fatal(got)
		}
	}
	f.latest = &Metric{ObservedAt: f.now.Add(-15 * time.Minute)}
	if got := f.check(t, "GET", overview, "browser", 200); !strings.Contains(got, `"freshness":"stale"`) {
		t.Fatal(got)
	}
	f.err = errors.New("private detail")
	f.check(t, "GET", overview, "browser", 503)
}

func TestWebBounds(t *testing.T) {
	f := setup()
	for _, query := range []string{"", "?range=8d", "?range=1h&range=7d", "?range=7d&resolution=1s", "?range=%zz"} {
		f.check(t, "GET", metrics+query, "browser", 400)
	}
	for _, query := range []string{"limit=0", "limit=101", "limit=1&limit=2", "before_id=-1", "before_id=9223372036854775808", "offset=1"} {
		f.check(t, "GET", "/api/v1/alerts?"+query, "browser", 400)
	}
	f.check(t, "GET", "/api/v1/workloads?source=services", "browser", 400)
	f.check(t, "GET", overview+"?token=browser", "browser", 400)
	if f.reads != 0 {
		t.Fatal("invalid query reached storage")
	}
}

// Opt in because port 8080 may already belong to another application.
func TestWebLoopback(t *testing.T) {
	if os.Getenv("VPS_MONITOR_TEST_LOOPBACK") != "1" {
		t.Skip("requires free loopback port 8080")
	}
	f := setup()
	if f.server.Addr != "127.0.0.1:8080" {
		t.Fatal(f.server.Addr)
	}
	ln, err := net.Listen("tcp4", f.server.Addr)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- f.server.Serve(ln) }()
	defer func() {
		f.server.Close()
		if err := <-done; err != http.ErrServerClosed {
			t.Error(err)
		}
	}()
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 3 * time.Second}
	for _, tc := range []struct {
		method, path string
		status       int
	}{
		{"GET", overview, 200},
		{"POST", "/api/v1/ingest/system", 404},
		{"POST", "/api/v1/control/auth/approve", 404},
		{"GET", "/api/v1/admin", 404},
	} {
		req, err := http.NewRequest(tc.method, "http://"+ln.Addr().String()+tc.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: "browser"})
		req.Header.Set("Authorization", "Bearer test-local-token")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != tc.status {
			t.Errorf("%s got %d", tc.path, resp.StatusCode)
		}
	}
}
