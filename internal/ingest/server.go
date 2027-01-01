package ingest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"
	"time"

	"vps-monitor/internal/history"
	"vps-monitor/internal/notifications"
)

func credentials(s System) (uint32, []byte, error) {
	account, err := user.Lookup(s.Peer)
	if err != nil {
		return 0, nil, badConfig
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil {
		return 0, nil, badConfig
	}
	b, err := readFile(s.TokenFile, 65, true)
	b = bytes.TrimSuffix(b, []byte("\n"))
	if err != nil || !regexp.MustCompile(`^[0-9a-fA-F]{64}$`).Match(b) {
		return 0, nil, badConfig
	}
	return uint32(uid), append([]byte("Bearer "), b...), nil
}

func socketMode(s System) os.FileMode {
	if s.Mode == "0660" {
		return 0660
	}
	return 0600
}

func listen(s System) (*net.UnixListener, error) {
	i, err := os.Lstat(filepath.Dir(s.Socket))
	if err != nil || !i.IsDir() || i.Mode().Perm()&0027 != 0 || int(i.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return nil, badConfig
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: s.Socket, Net: "unix"})
	if err != nil {
		return nil, errors.New("cannot bind private ingestion socket")
	}
	if err = os.Chmod(s.Socket, socketMode(s)); err != nil {
		l.Close()
		return nil, badConfig
	}
	return l, nil
}

func PeerMatches(c net.Conn, uid uint32) bool {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return false
	}
	ok = false
	return raw.Control(func(fd uintptr) { ok = peerMatches(int(fd), uid) }) == nil && ok
}

func serve(ctx context.Context, l *net.UnixListener, uid uint32, h receiver) error {
	srv := http.Server{Handler: h, ReadTimeout: 4 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096,
		ErrorLog:    slog.NewLogLogger(slog.DiscardHandler, slog.LevelError),
		BaseContext: func(net.Listener) context.Context { return ctx },
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			if !PeerMatches(c, uid) {
				return ctx
			}
			return context.WithValue(ctx, authorizedPeer{}, true)
		}}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l) }()
	defer srv.Close()
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return srv.Shutdown(stop)
		case <-done:
			return errors.New("ingestion listener stopped")
		case <-ticker.C:
			if h.users == nil {
				cleanup(ctx, h)
			}
		}
	}
}

func cleanup(ctx context.Context, h receiver) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	if h.store.Cleanup(ctx, h.now()) != nil {
		h.log.Error("history cleanup", "source", "system", "event", "cleanup", "duration", time.Since(start), "code", "storage")
	}
}

var slackURL = regexp.MustCompile(`^https://hooks[.]slack[.]com/services/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+/[A-Za-z0-9_-]+$`)

func webhook(path string) (string, error) {
	b, err := readFile(path, 2048, true)
	b = bytes.TrimSuffix(b, []byte("\n"))
	if err != nil || !slackURL.Match(b) {
		return "", errors.New("invalid Slack webhook file")
	}
	return string(b), nil
}

func destinations(c Config) (string, string, error) {
	if !c.Slack.Enabled {
		return "", "", nil
	}
	daily, err := webhook(c.Slack.Daily)
	if err != nil {
		return "", "", err
	}
	incident, err := webhook(c.Slack.Incident)
	if err != nil {
		return "", "", err
	}
	if daily == incident {
		return "", "", errors.New("Slack destinations must be distinct")
	}
	return daily, incident, nil
}

func notifyReady(ctx context.Context, address string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if address == "" {
		return nil
	}
	failed := errors.New("systemd readiness notification failed")
	if len(address) < 2 || address[0] != '/' && address[0] != '@' {
		return failed
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "unixgram", address)
	if err != nil {
		return failed
	}
	defer conn.Close()
	if conn.SetWriteDeadline(time.Now().Add(time.Second)) != nil {
		return failed
	}
	if _, err = conn.Write([]byte("READY=1")); err != nil {
		return failed
	}
	return nil
}

func Serve(ctx context.Context, c Config, log *slog.Logger, now func() time.Time) error {
	s := c.Ingestion.System
	uid, token, err := credentials(s)
	if err != nil {
		return errors.New("invalid ingestion peer or token file")
	}
	worker := notifications.Worker{Log: log, Now: now, Timeout: time.Duration(c.Slack.Timeout) * time.Second}
	if c.Slack.Enabled {
		worker.Daily, worker.Incident, err = destinations(c)
		if err != nil {
			return err
		}
		for i, m := range c.Slack.Retry {
			worker.Retry[i] = time.Duration(m) * time.Minute
		}
	}
	l, err := listen(s)
	if err != nil {
		return err
	}
	defer l.Close()
	start, cancel := context.WithTimeout(ctx, 5*time.Second)
	store, err := history.OpenSystem(start, c.Database, c.Server, c.Disk, now().UTC())
	cancel()
	if err != nil {
		return errors.New("system storage initialization failed")
	}
	defer store.Close()
	h := receiver{store, token, s.Body, now, log, nil, c.Interface}
	cleanup(ctx, h)
	if err := notifyReady(ctx, os.Getenv("NOTIFY_SOCKET")); err != nil {
		return err
	}
	if c.Slack.Enabled {
		worker.Store = store
		run, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); worker.Run(run) }()
		defer func() { stop(); <-done }()
	}
	return serve(ctx, l, uid, h)
}
