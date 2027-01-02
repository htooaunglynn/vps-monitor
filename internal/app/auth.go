// Package app dispatches local commands and wires the isolated passkey test server.
package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"vps-monitor/internal/auth"
	"vps-monitor/internal/history"
	"vps-monitor/internal/httpserver"
	"vps-monitor/internal/ingest"
	"vps-monitor/internal/maintenance"
	dashboard "vps-monitor/web"
)

var usage = errors.New("usage: vps-monitor uninstall [--preview] OR vps-monitor setup [--preview]|settings|status|doctor OR vps-monitor serve|status|report|doctor|users|dashboard|reconcile --config PATH OR vps-monitor collect --config PATH --collector PATH OR vps-monitor slack status|retry-failed EVENT_KEY --config PATH OR vps-monitor heartbeat HISTORY_DIR SERVER_ID CHANNEL_DIR OR vps-monitor db ACTION ... OR vps-monitor import-jobs OR vps-monitor auth-test PRIVATE_DIR serve|serve-fixtures|invite|pending|list|approve|reject|revoke|logout-all|recover [ID]")

func Run(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && (args[0] == "setup" || args[0] == "uninstall" || args[0] == "settings" || len(args) == 1 && (args[0] == "status" || args[0] == "doctor")) {
		return setupCommand(ctx, args, out)
	}

	if len(args) > 0 && (args[0] == "slack" || args[0] == "report") {
		return deliveryCommand(ctx, args, out, time.Now().UTC())
	}
	if len(args) == 5 && args[0] == "collect" && args[1] == "--config" && args[3] == "--collector" {
		c, err := ingest.Load(args[2])
		if err != nil {
			return err
		}
		return ingest.Collect(ctx, c, args[4])
	}
	if len(args) == 3 && (args[0] == "serve" || args[0] == "status" || args[0] == "users" || args[0] == "reconcile" || args[0] == "dashboard" || args[0] == "doctor") && args[1] == "--config" {
		c, err := ingest.Load(args[2])
		if err != nil {
			return err
		}
		if args[0] == "users" {
			return ingest.ServeUsers(ctx, c, slog.New(slog.NewJSONHandler(os.Stderr, nil)))
		}
		if args[0] == "reconcile" {
			if err := reconcile(ctx, c, time.Now().UTC()); err != nil {
				return errors.New("security reconciliation failed")
			}
			return nil
		}
		if args[0] == "dashboard" {
			if err := serveProduction(ctx, c); err != nil {
				return errors.New("dashboard unavailable, check identity, storage and listeners")
			}
			return nil
		}
		if args[0] == "doctor" {
			if err := ingest.Doctor(c); err != nil {
				return err
			}
			_, err = io.WriteString(out, "offline checks passed\n")
			return err
		}
		if args[0] == "serve" {
			return ingest.Serve(ctx, c, slog.New(slog.NewJSONHandler(os.Stderr, nil)), time.Now)
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		status, err := history.SystemStatus(ctx, c.Database, c.Server, time.Now().UTC())
		if err != nil {
			return errors.New("system status unavailable")
		}
		return json.NewEncoder(out).Encode(status)
	}
	if len(args) > 0 && args[0] == "heartbeat" {
		return history.Heartbeat(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "db" {
		return history.Run(ctx, args[1:], time.Now())
	}
	if len(args) == 1 && args[0] == "import-jobs" {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		results, err := maintenance.Import(ctx, time.Now().UTC())
		if err != nil {
			return errors.New("maintenance import failed, check private storage and schema")
		}
		return json.NewEncoder(out).Encode(results)
	}
	if len(args) < 3 || args[0] != "auth-test" {
		return usage
	}
	cmd := auth.Command{Action: args[2]}
	switch cmd.Action {
	case "approve", "reject", "revoke":
		if len(args) != 4 || len(args[3]) != 43 {
			return usage
		}
		cmd.ID = args[3]
	case "serve", "serve-fixtures", "invite", "pending", "list", "logout-all", "recover":
		if len(args) != 3 {
			return usage
		}
	default:
		return usage
	}
	dir, err := filepath.Abs(args[1])
	if err != nil {
		return usage
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("use a private directory owned by this account with mode 0700")
	}
	socket := filepath.Join(dir, "admin.sock")
	if cmd.Action == "serve" || cmd.Action == "serve-fixtures" {
		if err := serve(ctx, dir, socket, nil, cmd.Action == "serve-fixtures"); err != nil {
			return errors.New("test server failed, check private directory and loopback port")
		}
		return nil
	}
	result, err := control(ctx, socket, cmd)
	if err != nil {
		return errors.New("local authentication command failed")
	}
	return json.NewEncoder(out).Encode(result)
}

func control(ctx context.Context, socket string, cmd auth.Command) (auth.Result, error) {
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	data, err := json.Marshal(cmd)
	if err != nil {
		return auth.Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://local/", bytes.NewReader(data))
	if err != nil {
		return auth.Result{}, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return auth.Result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return auth.Result{}, errors.New("control denied")
	}
	var result auth.Result
	err = json.NewDecoder(io.LimitReader(resp.Body, 32<<10)).Decode(&result)
	return result, err
}

func serve(ctx context.Context, dir, socket string, ready chan<- struct{}, fixtures bool) error {
	dbPath := filepath.Join(dir, "auth-test.db")
	if err := privateAuthFile(dbPath); err != nil {
		return err
	}
	s, err := auth.Open(ctx, dbPath, time.Now)
	if err != nil {
		return err
	}
	defer s.Close()
	data := testDashboard{Service: s}
	alias := "test-host"
	if fixtures {
		alias = "fixture-host"
		data.feed = synthetic(time.Now().UTC())
	}
	return runWeb(ctx, s, alias, data, socket, uint32(os.Geteuid()), ready)
}

func privateAuthFile(dbPath string) error {
	file, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	file.Close()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 1 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return errors.New("unsafe identity database")
	}
	return nil
}

type adminPeer struct{}

func runWeb(ctx context.Context, s *auth.Service, alias string, data httpserver.Dashboard, socket string, uid uint32, ready chan<- struct{}) error {
	local, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer local.Close()
	if err := os.Chmod(socket, 0600); err != nil {
		return err
	}
	admin := &http.Server{ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, adminPeer{}, ingest.PeerMatches(c, uid))
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Context().Value(adminPeer{}) != true {
				http.Error(w, "forbidden", 403)
				return
			}
			if live, ok := data.(*liveDashboard); ok && r.URL.Path != "/" {
				live.review(w, r)
				return
			}
			s.Control(w, r)
		})}
	web := httpserver.NewWebServer(alias, s.Lookup, data, time.Now)
	web.Handler = dashboard.Pages(s.Web(web.Handler))
	if live, ok := data.(*liveDashboard); ok {
		web.Handler = exactOrigin(live.host, web.Handler)
	}
	tcp, err := net.Listen("tcp4", web.Addr)
	if err != nil {
		return err
	}
	defer tcp.Close()
	done := make(chan error, 2)
	go func() { done <- admin.Serve(local) }()
	go func() { done <- web.Serve(tcp) }()
	if ready != nil {
		close(ready)
	}
	select {
	case err = <-done:
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if e := web.Shutdown(stop); e != nil {
		web.Close()
		err = e
	}
	if e := admin.Shutdown(stop); e != nil {
		admin.Close()
		err = e
	}
	return err
}

func (testDashboard) Notifications(context.Context, httpserver.Page) ([]httpserver.Notification, error) {
	return nil, nil
}
