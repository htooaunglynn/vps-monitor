package setup

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// State is private to the administrator. Never store either bearer token here.
type State struct {
	Host, Marker, Zone, Tunnel, DNS string
	TunnelName                      string `json:",omitempty"`
	Routed, Verified, Publishing    bool
}

func Atomic(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func tunnelLabel(host, marker string) string {
	// Keep a unique suffix so a retry after an interrupted create cannot adopt
	// another installation's tunnel just because it has the same hostname.
	if len(host) > 64 {
		host = host[:64]
	}
	return "vps-monitor-" + host + "-" + marker[len(marker)-12:]
}

func load(file, host string) (State, error) {
	var s State
	raw, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		var id [12]byte
		rand.Read(id[:])
		marker := "vps_monitor_" + hex.EncodeToString(id[:])
		return State{Host: host, Marker: marker, TunnelName: tunnelLabel(host, marker)}, nil
	}
	if err != nil || json.Unmarshal(raw, &s) != nil || s.Host != host || !regexp.MustCompile("^vps_monitor_[a-f0-9]{24}$").MatchString(s.Marker) || s.Tunnel != "" && !tunnelPattern.MatchString(s.Tunnel) || s.TunnelName != "" && s.TunnelName != tunnelLabel(host, s.Marker) {
		return State{}, errors.New("setup identity conflict, check the existing hostname and state")
	}
	return s, nil
}

type publisher struct {
	api
	save    func() error
	connect func(context.Context, string) error
	verify  func(context.Context, string) error
	out     io.Writer
}

func Publish(ctx context.Context, host, token, file string, connect func(context.Context, string) error, out io.Writer) error {
	if !ValidHost(host) {
		return errors.New("invalid hostname")
	}
	if err := validateToken(token); err != nil {
		return err
	}
	s, err := load(file, host)
	if err != nil {
		return err
	}
	save := func() error { raw, _ := json.Marshal(s); return Atomic(file, raw, 0600) }
	p := publisher{api{"https://api.cloudflare.com/client/v4", token, client()}, save, connect, Verify, out}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Minute)
	defer cancel()
	return p.run(ctx, &s)
}
func (p publisher) run(ctx context.Context, s *State) error {
	z, err := p.zone(ctx, s.Host)
	if err != nil {
		return err
	}
	if s.Zone != "" && s.Zone != z.ID {
		return conflict
	}
	s.Zone = z.ID
	base := "/zones/" + z.ID
	dns := base + "/dns_records"
	id, err := p.record(ctx, base, s)
	if err != nil {
		return err
	}
	rules := policies(s.Host, s.Marker)
	for phase, r := range rules {
		if err = p.ensureRule(ctx, base, phase, r, false); err != nil {
			return err
		}
	}
	fmt.Fprintln(p.out, "Active zone confirmed. Checking dedicated tunnel and dashboard rules.")
	s.Verified = false
	if err = p.save(); err != nil {
		return err
	}
	path, err := p.route(ctx, "/accounts/"+z.Account.ID+"/cfd_tunnel", s, p.save)
	if err != nil {
		return err
	}
	var token string
	if err = p.call(ctx, "GET", path+"/token", nil, &token); err != nil {
		return err
	}
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return uncertain
	}
	if err = p.connect(ctx, token); err != nil {
		return err
	}
	err = wait(ctx, 45*time.Second, func() (bool, error) {
		var t tunnel
		err := p.call(ctx, "GET", path, nil, &t)
		return t.Status == "healthy", err
	})
	if err != nil {
		return fmt.Errorf("tunnel not healthy, check vps-monitor-tunnel.service and outbound port 7844: %w", err)
	}
	for phase, r := range rules {
		if err = p.ensureRule(ctx, base, phase, r, true); err != nil {
			return err
		}
	}
	fmt.Fprintln(p.out, "Tunnel connected. Dashboard rules verified.")
	if id == "" {
		// Journal intent first. A crash after the provider accepts the POST must
		// not turn an unverified record into a pre-existing one on resume.
		s.Publishing = true
		s.DNS = ""
		if err := p.save(); err != nil {
			return err
		}
		// Recheck immediately before publication. Do not adopt a concurrent write.
		if current, e := p.record(ctx, base, s); e != nil || current != "" {
			return conflict
		}
		fmt.Fprintf(p.out, "Creating the proxied DNS record for %s...\n", s.Host)
		var result record
		err = p.call(ctx, "POST", dns, object{"type": "CNAME", "name": s.Host, "content": s.Tunnel + ".cfargotunnel.com", "proxied": true, "ttl": 1, "comment": s.Marker}, &result)
		if err != nil && err != uncertain {
			return err
		}
		s.DNS = ""
		id, err = p.record(ctx, base, s)
		if err != nil || id == "" || result.ID != "" && result.ID != id {
			return errors.New("DNS creation unconfirmed, check the monitor hostname and rerun setup")
		}
	}
	s.DNS = id
	err = p.save()
	if err == nil {
		fmt.Fprintln(p.out, "DNS record confirmed. Checking public access for up to 3 minutes...")
		err = p.verify(ctx, s.Host)
	}
	if err != nil {
		if s.Publishing {
			cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			current, e := p.record(cleanup, base, s)
			if e != nil || current != id || p.call(cleanup, "DELETE", dns+"/"+id, nil, nil) != nil {
				return errors.New("publication failed and DNS rollback unconfirmed, review the monitor record immediately")
			}
			s.DNS = ""
			s.Publishing = false
			_ = p.save()
			return fmt.Errorf("%w. Removed the new DNS record for safety. The tunnel and rules remain available for retry", err)
		}
		return err
	}
	s.Publishing = false
	s.Verified = true
	return p.save()
}

func wait(ctx context.Context, limit time.Duration, check func() (bool, error)) error {
	timer := time.NewTimer(limit)
	defer timer.Stop()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		if ok, err := check(); err != nil || ok {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errTimeout
		case <-tick.C:
		}
	}
}

func Verify(ctx context.Context, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	return verifyPublic(ctx, client(), host, 3*time.Minute)
}

type transient struct{ reason string }

func (e transient) Error() string { return e.reason }

func verifyPublic(ctx context.Context, c *http.Client, host string, limit time.Duration) error {
	var last transient
	err := wait(ctx, limit, func() (bool, error) {
		ok, err := probe(ctx, c, host)
		if errors.As(err, &last) {
			return false, nil
		}
		return ok, err
	})
	if last.reason != "" && (errors.Is(err, errTimeout) || errors.Is(err, context.DeadlineExceeded)) {
		return fmt.Errorf("public verification timed out. Last check: %s", last.reason)
	}
	return err
}

var errTimeout = errors.New("verification timed out")

func networkFailure(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var network net.Error
	switch {
	case errors.As(err, &dns):
		return "DNS lookup failed on the VPS"
	case errors.As(err, &cert):
		return "TLS certificate verification failed"
	case errors.As(err, &network) && network.Timeout():
		return "request timed out"
	default:
		return "connection failed"
	}
}
func probe(ctx context.Context, c *http.Client, host string) (bool, error) {
	for _, test := range []struct {
		method, scheme, path string
		status               int
	}{
		{"GET", "http", "/login/", 301}, {"GET", "https", "/login/", 200},
		{"GET", "https", "/api/v1/overview", 401}, {"GET", "https", "/api/v1/overview", 401},
		{"POST", "https", "/api/v1/ingest/system", 404}, {"POST", "https", "/api/v1/control/auth/approve", 404},
		{"POST", "https", "/api/v1/auth/invite", 404}, {"GET", "https", "/healthz", 404},
	} {
		req, err := http.NewRequestWithContext(ctx, test.method, test.scheme+"://"+host+test.path, nil)
		if err != nil {
			return false, err
		}
		resp, err := c.Do(req)
		if err != nil {
			return false, transient{fmt.Sprintf("%s %s %s: %s", test.method, test.scheme, test.path, networkFailure(err))}
		}
		resp.Body.Close()
		if resp.StatusCode >= 500 {
			return false, transient{fmt.Sprintf("%s %s %s returned HTTP %d", test.method, test.scheme, test.path, resp.StatusCode)}
		}
		if resp.StatusCode != test.status {
			return false, fmt.Errorf("unexpected HTTP %d for %s", resp.StatusCode, test.path)
		}
		if test.scheme == "http" {
			if resp.Header.Get("Location") != "https://"+host+test.path {
				return false, errors.New("unsafe HTTPS redirect")
			}
			continue
		}
		switch strings.ToUpper(resp.Header.Get("CF-Cache-Status")) {
		case "BYPASS", "DYNAMIC", "NONE", "UNKNOWN", "":
		default:
			return false, errors.New("unexpected cache behavior")
		}
		private := false
		for _, part := range strings.Split(resp.Header.Get("Cache-Control"), ",") {
			if strings.EqualFold(strings.TrimSpace(part), "no-store") {
				private = true
			}
		}
		if !private {
			return false, errors.New("missing private cache protection")
		}
	}
	return true, nil
}
