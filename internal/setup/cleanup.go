package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// Cleanup never discovers ownership from a hostname alone. Missing or changed
// state requires manual review, including installations predating the wizard.
func Cleanup(ctx context.Context, host, token, file string, out io.Writer) error {
	if err := validateToken(token); err != nil {
		return err
	}
	fi, err := os.Lstat(file)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || !ValidHost(host) {
		return conflict
	}
	s, err := load(file, host)
	if err != nil || !idPattern.MatchString(s.Zone) || !tunnelPattern.MatchString(s.Tunnel) || !s.Routed {
		return conflict
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	a := api{"https://api.cloudflare.com/client/v4", token, client()}
	return a.cleanup(ctx, s, out)
}

func (a api) cleanup(ctx context.Context, s State, out io.Writer) error {
	z, err := a.zone(ctx, s.Host)
	if err != nil {
		return err
	}
	if s.Zone != z.ID {
		return conflict
	}
	base := "/zones/" + s.Zone
	tunnelPath := "/accounts/" + z.Account.ID + "/cfd_tunnel/" + s.Tunnel
	name := s.TunnelName
	if name == "" {
		name = s.Marker
	}
	// Cloudflare may take a moment to notice the local connector has stopped.
	disconnected := func() (bool, error) {
		var t tunnel
		if err := a.call(ctx, "GET", tunnelPath, nil, &t); err != nil {
			return false, err
		}
		if !t.Remote || t.ID != s.Tunnel || t.Name != name {
			return false, conflict
		}
		return t.Status == "down" || t.Status == "inactive", nil
	}
	if err = wait(ctx, 15*time.Second, disconnected); err != nil {
		if err == errTimeout {
			return errors.New("tunnel still connected. Check for other connectors before deleting it manually")
		}
		return err
	}
	var cfg struct {
		Config struct {
			Ingress []struct{ Hostname, Service, Path string }
			Warp    struct{ Enabled bool } `json:"warp-routing"`
		}
	}
	if err = a.call(ctx, "GET", tunnelPath+"/configurations", nil, &cfg); err != nil {
		return err
	}
	routes := cfg.Config.Ingress
	if cfg.Config.Warp.Enabled || len(routes) != 2 || routes[0].Hostname != s.Host || routes[0].Service != "http://127.0.0.1:8080" || routes[0].Path != "" || routes[1].Hostname != "" || routes[1].Service != "http_status:404" || routes[1].Path != "" {
		return conflict
	}
	dns, err := a.record(ctx, base, &s)
	if err != nil {
		return err
	}
	var aliases []record
	if err = a.call(ctx, "GET", base+"/dns_records?type=CNAME&content="+s.Tunnel+".cfargotunnel.com", nil, &aliases); err != nil {
		return err
	}
	if len(aliases) > 1 || len(aliases) == 1 && (dns == "" || aliases[0].ID != dns) || len(aliases) == 0 && dns != "" {
		return conflict
	}

	// Check every resource before the first delete. Never delete a ruleset.
	var paths []string
	if dns != "" {
		paths = append(paths, base+"/dns_records/"+dns)
	}
	for phase, want := range policies(s.Host, s.Marker) {
		var set ruleset
		err = a.call(ctx, "GET", base+"/rulesets/phases/"+phase+"/entrypoint", nil, &set)
		if err == missing {
			continue
		}
		if err != nil {
			return err
		}
		found := false
		for _, r := range set.Rules {
			if r.Ref != want.Ref {
				continue
			}
			if found || !idPattern.MatchString(set.ID) || !idPattern.MatchString(r.ID) || !matchesRule(r, want) {
				return conflict
			}
			found = true
			paths = append(paths, base+"/rulesets/"+set.ID+"/rules/"+r.ID)
		}
	}
	for _, path := range append(paths, tunnelPath) {
		if err = a.call(ctx, "DELETE", path, nil, nil); err != nil {
			return fmt.Errorf("could not remove %s: %w", operation(path), err)
		}
		switch {
		case path == tunnelPath:
			fmt.Fprintln(out, "Removed the dedicated tunnel.")
		case strings.Contains(path, "/dns_records/"):
			fmt.Fprintln(out, "Removed the dashboard CNAME.")
		default:
			fmt.Fprintln(out, "Removed a dashboard rule.")
		}
	}
	return nil
}
