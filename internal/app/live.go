package app

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"vps-monitor/internal/auth"
	"vps-monitor/internal/history"
	"vps-monitor/internal/httpserver"
	"vps-monitor/internal/ingest"
	"vps-monitor/internal/maintenance"
	"vps-monitor/internal/monitor"
)

type liveDashboard struct {
	*auth.Service
	*history.Dashboard
	dbPath              string
	host                string
	server, environment string
}

func serveProduction(ctx context.Context, c ingest.Config) error {
	if os.Geteuid() == 0 || filepath.Base(c.Database) != "monitor.sqlite" {
		return errors.New("invalid dashboard account or storage")
	}
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := history.OpenDashboard(start, c.Database, c.Server)
	if err != nil {
		return err
	}
	defer data.Close()
	dir := filepath.Dir(c.Database)
	file := filepath.Join(dir, "auth.sqlite")
	if c.Web.Origin == "" || c.Web.RPID == "" {
		return errors.New("missing dashboard identity")
	}
	if err := privateAuthFile(file); err != nil {
		return err
	}
	s, err := auth.OpenProduction(start, file, c.Web.RPID, c.Web.Origin, time.Now)
	if err != nil {
		return err
	}
	defer s.Close()
	live := &liveDashboard{s, data, c.Database, c.Web.RPID, c.Server, c.Report.Environment}
	return runWeb(ctx, s, c.Server, live, "/run/vps-monitor-dashboard/control.sock", 0, nil)
}

func exactOrigin(host string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origins := r.Header.Values("Origin")
		if r.Host != host || len(origins) > 1 || len(origins) == 1 && origins[0] != "https://"+host {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "forbidden", 403)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (d *liveDashboard) Security(ctx context.Context, now time.Time) (httpserver.Security, error) {
	f, err := d.Evidence(ctx, now)
	if err != nil {
		return httpserver.Security{}, err
	}
	view := f.View(now)
	status, err := history.SystemStatus(ctx, d.dbPath, d.server, now)
	if err != nil {
		return httpserver.Security{}, err
	}
	for _, incident := range status.Active {
		if incident.Peak == "critical" || view.Health != "critical" {
			view.Health = incident.Peak
		}
	}
	end := monitor.Cutoff(now)
	previous, err := d.Evidence(ctx, end.Add(-time.Nanosecond))
	if err != nil {
		return httpserver.Security{}, err
	}
	return httpserver.Security{View: view, Daily: previous.Daily(now, d.environment)}, ctx.Err()
}

func reconcile(ctx context.Context, c ingest.Config, now time.Time) error {
	if c.Database != "/var/lib/vps-monitor/monitor.sqlite" || os.Geteuid() == 0 {
		return errors.New("invalid reconciliation target")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	jobs, err := maintenance.Import(ctx, now)
	if err != nil {
		return err
	}
	s, err := history.OpenSystem(ctx, c.Database, c.Server, c.Disk, now)
	if err != nil {
		return err
	}
	defer s.Close()
	return s.Reconcile(ctx, now, maintenance.ReadServices(now), jobs)
}

// Mounted only behind the administrator UID check on the control socket.
func (d *liveDashboard) review(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	raw, ok := strings.CutPrefix(r.URL.EscapedPath(), "/review/")
	id, err := strconv.ParseInt(raw, 10, 64)
	if !ok || err != nil || id <= 0 || r.Method != "POST" || r.ContentLength != 0 || r.URL.RawQuery != "" || len(r.Header.Values("Origin")) != 0 {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if history.Review(ctx, d.dbPath, d.server, id, time.Now().UTC()) != nil {
		http.Error(w, "review unavailable", 409)
		return
	}
	w.WriteHeader(204)
}
