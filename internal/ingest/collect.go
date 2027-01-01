package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func checkCollector(path string) error {
	i, err := os.Lstat(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || err != nil || !i.Mode().IsRegular() || i.Mode().Perm()&0022 != 0 || i.Mode().Perm()&0111 == 0 || !trustedOwner(i) {
		return errors.New("invalid collector executable")
	}
	return nil
}

func sample(ctx context.Context, path, server string, limit int64, now func() time.Time) ([]byte, time.Time, error) {
	if err := checkCollector(path); err != nil {
		return nil, time.Time{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "SERVER_ID=" + server}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, time.Time{}, errors.New("cannot capture collector output")
	}
	defer stdout.Close()
	if cmd.Start() != nil {
		return nil, time.Time{}, errors.New("cannot start collector")
	}
	// Bound reads even if a descendant retains the pipe after cancellation.
	stopClose := context.AfterFunc(ctx, func() { stdout.Close() })
	defer stopClose()
	data, err := io.ReadAll(io.LimitReader(stdout, limit+1))
	if err != nil || int64(len(data)) > limit {
		cancel()
	}
	if cmd.Wait() != nil || err != nil || ctx.Err() != nil {
		return nil, time.Time{}, errors.New("collector failed or exceeded limit")
	}
	m, err := decode(data)
	if err != nil || m.Validate(server, "/", now()) != nil {
		return nil, time.Time{}, errors.New("invalid collector sample")
	}
	return data, m.Observed, nil
}

func Collect(ctx context.Context, c Config, path string) error {
	s := c.Ingestion.System
	uid, token, err := credentials(s)
	if err != nil || int(uid) != os.Geteuid() {
		return badConfig
	}
	data, observed, err := sample(ctx, path, c.Server, s.Body, time.Now)
	if err != nil {
		return err
	}
	transport := &http.Transport{DisableKeepAlives: true, MaxResponseHeaderBytes: 4096,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, "unix", s.Socket)
			if err != nil {
				return nil, err
			}
			if !PeerMatches(conn, uid) {
				conn.Close()
				return nil, badConfig
			}
			return conn, nil
		}}
	return submit(ctx, transport, token, data, observed, time.Now)
}

// RoundTrip never follows redirects. An ambiguous failure reuses the exact sample.
func submit(ctx context.Context, rt http.RoundTripper, token, data []byte, observed time.Time, now func() time.Time) error {
	for attempt := 0; attempt < 2 && ctx.Err() == nil; attempt++ {
		if attempt > 0 && !now().Truncate(5*time.Minute).Equal(observed.Truncate(5*time.Minute)) {
			break
		}
		attemptCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		req, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, "http://local/api/v1/ingest/system", bytes.NewReader(data))
		if err != nil {
			cancel()
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", string(token))
		res, err := rt.RoundTrip(req)
		if err == nil {
			res.Body.Close()
		}
		cancel()
		if err != nil {
			continue
		}
		code := res.StatusCode
		if code == 204 {
			return nil
		}
		if code != 408 && code != 429 && code < 500 {
			return errors.New("ingestion rejected sample")
		}
	}
	return errors.New("ingestion unavailable")
}
