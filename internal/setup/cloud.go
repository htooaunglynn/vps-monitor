// Package setup provisions only the dedicated dashboard hostname.
package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type object = map[string]any

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

func ValidHost(h string) bool { return h != "monitor.test" && len(h) <= 253 && hostname.MatchString(h) }

// Account token templates accept canonical permission group IDs. User templates
// silently omit unrecognized keys and cannot express these groups reliably.
func Template() string {
	permissions := []object{
		{"key": "c8fed203ed3043cba015a93ad1616f1f", "type": "read"}, // Zone
		{"key": "4755a26eedb94da69e1066d98aa820be", "type": "edit"}, // DNS
		{"key": "c07321b023e944ff818fec44d8203567", "type": "edit"}, // Tunnel
		{"key": "9ff81cbbe65c400b97d92c3c1033cab6", "type": "edit"}, // Cache settings
		{"key": "74e1036f577a48528b78d2413b40538d", "type": "edit"}, // Dynamic redirects
	}
	raw, _ := json.Marshal(permissions)
	return "https://dash.cloudflare.com/?to=/:account/api-tokens&name=VPS%20Monitor%20setup&permissionGroupKeys=" + url.QueryEscape(string(raw))
}

type api struct {
	base, token string
	client      *http.Client
}

func client() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

var missing = errors.New("Cloudflare resource missing")
var uncertain = errors.New("Cloudflare request unconfirmed, rerun setup to reconcile")

// Only report known operations and numeric codes, never provider text or URLs.
func operation(path string) string {
	switch {
	case strings.HasPrefix(path, "/zones?"):
		return "zone lookup"
	case strings.Contains(path, "/dns_records"):
		return "DNS records"
	case strings.Contains(path, "http_request_cache_settings"):
		return "cache rule lookup"
	case strings.Contains(path, "http_request_dynamic_redirect"):
		return "redirect rule lookup"
	case strings.Contains(path, "/rulesets"):
		return "dashboard rules"
	case strings.HasSuffix(path, "/token"):
		return "tunnel connector token"
	case strings.HasSuffix(path, "/configurations"):
		return "tunnel routes"
	default:
		return "tunnel inventory"
	}
}

func validateToken(token string) error {
	if token == "" || strings.ContainsAny(token, " \t\r\n:/") || len(token) > 4096 {
		return errors.New("paste only the API token copied after Create Token. Open the template URL in your browser")
	}
	return nil
}

func (a api) call(ctx context.Context, method, path string, body, out any) error {
	var data []byte
	if body != nil {
		data, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.base+path, bytes.NewReader(data))
	if err != nil {
		return uncertain
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return uncertain
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403:
		return fmt.Errorf("Cloudflare denied %s (HTTP %d). Check the account, zone and five token permissions", operation(path), resp.StatusCode)
	case 404:
		return missing
	case 429:
		delay := resp.Header.Get("Retry-After")
		if _, e := strconv.ParseUint(delay, 10, 32); e != nil {
			return errors.New("Cloudflare rate limit, wait for the provider retry window before rerunning setup")
		}
		return fmt.Errorf("Cloudflare rate limit, retry after %s seconds", delay)
	}
	if resp.StatusCode >= 500 {
		return uncertain
	}
	var envelope struct {
		Success bool
		Result  json.RawMessage
		Errors  []struct{ Code int }
		Info    struct {
			Pages int `json:"total_pages"`
		} `json:"result_info"`
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || json.Unmarshal(raw, &envelope) != nil {
		return uncertain
	}
	if resp.StatusCode/100 != 2 || !envelope.Success {
		code := ""
		if len(envelope.Errors) > 0 && envelope.Errors[0].Code > 0 {
			code = fmt.Sprintf(", code %d", envelope.Errors[0].Code)
		}
		return fmt.Errorf("Cloudflare rejected %s (%s, HTTP %d%s). Check the token value, scope and permissions", operation(path), method, resp.StatusCode, code)
	}
	if envelope.Info.Pages > 1 {
		return errors.New("ambiguous Cloudflare inventory")
	}
	if out != nil && (string(envelope.Result) == "null" || json.Unmarshal(envelope.Result, out) != nil) {
		return uncertain
	}
	return nil
}

var idPattern = regexp.MustCompile("^[a-f0-9]{32}$")
var tunnelPattern = regexp.MustCompile("^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

type zone struct {
	ID, Name, Status string
	Account          struct{ ID string }
}

func (a api) zone(ctx context.Context, host string) (zone, error) {
	for name := host; strings.Contains(name, "."); name = strings.SplitN(name, ".", 2)[1] {
		var zones []zone
		if err := a.call(ctx, "GET", "/zones?name="+name, nil, &zones); err != nil {
			return zone{}, err
		}
		if len(zones) == 0 {
			continue
		}
		z := zones[0]
		if len(zones) == 1 && z.Name == name && z.Status == "active" && idPattern.MatchString(z.ID) && idPattern.MatchString(z.Account.ID) {
			return z, nil
		}
		break
	}
	return zone{}, errors.New("no unique active Cloudflare zone, check DNS and token scope")
}

type rule struct {
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	Ref         string `json:"ref"`
	Action      string `json:"action"`
	Expression  string `json:"expression"`
	Parameters  object `json:"action_parameters"`
	Enabled     bool   `json:"enabled"`
}
type ruleset struct {
	ID    string
	Rules []rule
}

func policies(host, marker string) map[string]rule {
	match := fmt.Sprintf(`(http.host eq "%s")`, host)
	redirect := object{
		"status_code": 301, "preserve_query_string": true,
		"target_url": object{"expression": fmt.Sprintf(`concat("https://%s", http.request.uri.path)`, host)},
	}
	return map[string]rule{
		"http_request_cache_settings":   {Description: "Bypass cache for " + host, Ref: marker + "_cache", Action: "set_cache_settings", Expression: match, Parameters: object{"cache": false}, Enabled: true},
		"http_request_dynamic_redirect": {Description: "Redirect to HTTPS for " + host, Ref: marker + "_https", Action: "redirect", Expression: match + " and (not ssl)", Parameters: object{"from_value": redirect}, Enabled: true},
	}
}

func matchesRule(actual, want rule) bool {
	// RC.5 created rules without descriptions. Names and IDs are cosmetic here.
	actual.ID, actual.Description = want.ID, want.Description
	left, _ := json.Marshal(actual)
	right, _ := json.Marshal(want)
	return bytes.Equal(left, right)
}

// Only append a rule. Replacing a phase entry point can erase other sites' rules.
func (a api) ensureRule(ctx context.Context, base, phase string, want rule, apply bool) error {
	var set ruleset
	err := a.call(ctx, "GET", base+"/rulesets/phases/"+phase+"/entrypoint", nil, &set)
	if err == missing {
		if !apply {
			return nil
		}
		return a.call(ctx, "POST", base+"/rulesets", object{"name": "VPS Monitor " + phase, "kind": "zone", "phase": phase, "rules": []rule{want}}, nil)
	}
	if err != nil {
		return err
	}
	if !idPattern.MatchString(set.ID) {
		return uncertain
	}
	for _, r := range set.Rules {
		if r.Ref != want.Ref {
			continue
		}
		if !matchesRule(r, want) {
			return errors.New("monitor rule changed, review it before continuing")
		}
		return nil
	}
	if !apply {
		return nil
	}
	return a.call(ctx, "POST", base+"/rulesets/"+set.ID+"/rules", want, nil)
}

type record struct {
	ID, Name, Content, Type, Comment string
	Proxied                          bool
}

var conflict = errors.New("hostname or tunnel conflict, existing resources left in place")

func (a api) record(ctx context.Context, base string, s *State) (string, error) {
	var rows []record
	if err := a.call(ctx, "GET", base+"/dns_records?name="+s.Host, nil, &rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	r := rows[0]
	if len(rows) != 1 || !idPattern.MatchString(r.ID) || s.Tunnel == "" || r.Name != s.Host || r.Comment != s.Marker || r.Type != "CNAME" || !r.Proxied || r.Content != s.Tunnel+".cfargotunnel.com" || s.DNS != "" && s.DNS != r.ID {
		return "", conflict
	}
	return r.ID, nil
}

type tunnel struct {
	ID, Name, Status string
	Remote           bool `json:"remote_config"`
}
type ingress struct {
	Host    string `json:"hostname,omitempty"`
	Service string `json:"service"`
}

func (a api) route(ctx context.Context, base string, s *State, save func() error) (string, error) {
	name := s.TunnelName
	if name == "" {
		// Resume RC.5 without creating a second tunnel.
		name = s.Marker
	}
	var list []tunnel
	if err := a.call(ctx, "GET", base+"?is_deleted=false&name="+url.QueryEscape(name), nil, &list); err != nil {
		return "", err
	}
	var t tunnel
	if len(list) == 0 {
		if s.Tunnel != "" {
			return "", conflict
		}
		if err := a.call(ctx, "POST", base, object{"name": name, "config_src": "cloudflare"}, &t); err != nil {
			return "", err
		}
	} else {
		t = list[0]
		if len(list) != 1 || !t.Remote || t.Name != name || s.Tunnel != "" && t.ID != s.Tunnel {
			return "", conflict
		}
	}
	if !tunnelPattern.MatchString(t.ID) {
		return "", uncertain
	}
	if t.Name != name || !t.Remote {
		return "", conflict
	}
	s.Tunnel = t.ID
	if err := save(); err != nil {
		return "", err
	}
	path := base + "/" + t.ID
	var config struct{ Config struct{ Ingress []ingress } }
	err := a.call(ctx, "GET", path+"/configurations", nil, &config)
	if err != nil && err != missing {
		return "", err
	}
	routes := config.Config.Ingress
	want := []ingress{{s.Host, "http://127.0.0.1:8080"}, {"", "http_status:404"}}
	if (len(routes) == 0 || len(routes) == 1 && routes[0] == want[1]) && !s.Routed && t.Status != "healthy" {
		if err := a.call(ctx, "PUT", path+"/configurations", object{"config": object{"ingress": want}}, nil); err != nil {
			return "", err
		}
	} else if len(routes) != 2 || routes[0] != want[0] || routes[1] != want[1] {
		return "", conflict
	}
	s.Routed = true
	return path, save()
}
