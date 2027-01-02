package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, result any) *http.Response {
	b, _ := json.Marshal(object{"success": status == 200, "result": result})
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(b)))}
}

const (
	zid  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	tid  = "11111111-1111-1111-1111-111111111111"
	host = "monitor.example.org"
)

type provider struct {
	t                      *testing.T
	dns                    []record
	tunnels                []object
	config                 object
	rules                  map[string]ruleset
	writes                 int
	loseResponse, inactive bool
}

func (m *provider) request(r *http.Request) (*http.Response, error) {
	if r.Header.Get("Authorization") != "Bearer synthetic" {
		m.t.Fatal("missing authorization")
	}
	path := r.URL.Path
	if r.Method != "GET" {
		m.writes++
	}
	decode := func(v any) {
		if err := json.NewDecoder(r.Body).Decode(v); err != nil {
			m.t.Fatal(err)
		}
	}
	switch {
	case path == "/zones":
		if r.URL.Query().Get("name") != "example.org" {
			return response(200, []zone{}), nil
		}
		status := "active"
		if m.inactive {
			status = "pending"
		}
		return response(200, []object{{"name": "example.org", "status": status, "id": zid, "account": object{"id": zid}}}), nil
	case strings.HasSuffix(path, "/dns_records"):
		if r.Method == "GET" {
			return response(200, append([]record{}, m.dns...)), nil
		}
		var rec record
		decode(&rec)
		rec.ID = zid
		m.dns = append(m.dns, rec)
		if m.loseResponse {
			return nil, errors.New("synthetic lost response")
		}
		return response(200, rec), nil
	case strings.HasSuffix(path, "/dns_records/"+zid) && r.Method == "DELETE":
		m.dns = nil
	case strings.HasSuffix(path, "/cfd_tunnel"):
		if r.Method == "GET" {
			return response(200, append([]object{}, m.tunnels...)), nil
		}
		var tunnel object
		decode(&tunnel)
		tunnel["id"] = tid
		tunnel["remote_config"] = true
		m.tunnels = append(m.tunnels, tunnel)
		return response(200, tunnel), nil
	case strings.HasSuffix(path, "/"+tid+"/configurations"):
		if r.Method == "PUT" {
			decode(&m.config)
		}
		if m.config == nil {
			return response(404, nil), nil
		}
		return response(200, m.config), nil
	case strings.HasSuffix(path, "/"+tid+"/token"):
		return response(200, "connector"), nil
	case strings.HasSuffix(path, "/"+tid):
		return response(200, object{"status": "healthy"}), nil
	case strings.HasSuffix(path, "/entrypoint"):
		phase := strings.Split(path, "/")[5]
		set, ok := m.rules[phase]
		if !ok {
			return response(404, nil), nil
		}
		return response(200, set), nil
	case strings.HasSuffix(path, "/rulesets") && r.Method == "POST":
		var v struct {
			Phase string
			Rules []rule
		}
		decode(&v)
		if _, ok := m.rules[v.Phase]; ok {
			m.t.Fatal("duplicate ruleset")
		}
		m.rules[v.Phase] = ruleset{zid, v.Rules}
	case strings.HasSuffix(path, "/rulesets/"+zid+"/rules") && r.Method == "POST":
		var v rule
		decode(&v)
		set := m.rules["http_request_cache_settings"]
		set.Rules = append(set.Rules, v)
		m.rules["http_request_cache_settings"] = set
	default:
		m.t.Fatalf("unexpected %s %s", r.Method, path)
	}
	return response(200, object{}), nil
}
func TestPublish(t *testing.T) {
	for _, name := range []string{"repeat", "legacy", "interrupted", "lost", "conflict", "rollback", "existing", "inactive", "shared"} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "state")
			s, err := load(file, host)
			if err != nil {
				t.Fatal(err)
			}
			m := &provider{t: t, rules: map[string]ruleset{"http_request_cache_settings": {zid, []rule{{Ref: "unrelated"}}}}, loseResponse: name == "lost", inactive: name == "inactive"}
			if name == "legacy" {
				s.TunnelName = ""
			}
			if name == "conflict" {
				m.dns = []record{{Type: "A"}}
			}
			if name == "shared" {
				m.tunnels = []object{{"name": s.TunnelName, "id": tid, "remote_config": true}}
				m.config = object{"config": object{"ingress": []ingress{{"unrelated.example.org", "http://localhost:80"}}}}
			}
			p := publisher{api: api{"https://mock.invalid", "synthetic", &http.Client{Transport: transport(m.request)}}, out: io.Discard,
				save: func() error { data, _ := json.Marshal(s); return Atomic(file, data, 0600) },
				connect: func(ctx context.Context, token string) error {
					if token != "connector" {
						t.Fatal("wrong credential")
					}
					return nil
				},
				verify: func(context.Context, string) error { return nil }}
			fail := func(context.Context, string) error { return errors.New("failed check") }
			if name == "rollback" {
				p.verify = fail
			}
			err = p.run(t.Context(), &s)
			switch name {
			case "inactive", "shared", "conflict":
				if err == nil || m.writes != 0 {
					t.Fatal("unexpected modification")
				}
				return
			case "rollback":
				if err == nil || len(m.dns) != 0 || s.Verified {
					t.Fatal("unsafe DNS retained")
				}
				return
			}
			if err != nil || !s.Verified || len(m.dns) != 1 || len(m.rules) != 2 || len(m.rules["http_request_cache_settings"].Rules) != 2 {
				t.Fatalf("initial provision: %v", err)
			}
			if name == "legacy" {
				if m.tunnels[0]["name"] != s.Marker {
					t.Fatal("legacy tunnel renamed")
				}
				for _, set := range m.rules {
					for i := range set.Rules {
						set.Rules[i].Description = ""
					}
				}
			} else if !strings.Contains(m.tunnels[0]["name"].(string), host) || m.rules["http_request_cache_settings"].Rules[1].Description != "Bypass cache for "+host || m.rules["http_request_dynamic_redirect"].Rules[0].Description != "Redirect to HTTPS for "+host {
				t.Fatal("missing resource labels")
			}
			writes := m.writes
			s, err = load(file, host)
			if err != nil {
				t.Fatal(err)
			}
			if name == "interrupted" {
				s.Publishing = true
				s.Verified = false
				s.DNS = ""
				p.verify = fail
				if err := p.run(t.Context(), &s); err == nil || len(m.dns) != 0 || s.Publishing {
					t.Fatal("failed to withdraw unverified record after interruption")
				}
				return
			}
			if name == "existing" {
				p.verify = fail
			}
			err = p.run(t.Context(), &s)
			if (err != nil) != (name == "existing") || m.writes != writes || len(m.dns) != 1 {
				t.Fatalf("repeat changed remote state: %v", err)
			}
			raw, _ := os.ReadFile(file)
			if strings.Contains(string(raw), "synthetic") || strings.Contains(string(raw), "connector") {
				t.Fatal("stored credentials")
			}
			if _, err = load(file, "other.example.org"); err == nil {
				t.Fatal("accepted changed host")
			}
		})
	}
}
func TestProviderErrors(t *testing.T) {
	for _, status := range []int{401, 403, 429, 500} {
		a := api{"https://mock.invalid", "synthetic", &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
			resp := response(status, "private-error")
			resp.Header.Set("Retry-After", "30")
			return resp, nil
		})}}
		err := a.call(t.Context(), "GET", "/zones", nil, nil)
		if err == nil || strings.Contains(err.Error(), "private-error") || status == 429 && !strings.Contains(err.Error(), "30") {
			t.Fatal(status, err)
		}
	}
}
func TestPublicChecks(t *testing.T) {
	for _, bad := range []string{"", "cached", "public", "redirect"} {
		c := client()
		c.Transport = transport(func(r *http.Request) (*http.Response, error) {
			resp := response(404, nil)
			resp.Header.Set("Cache-Control", "private, no-store")
			if r.URL.Scheme == "http" {
				resp.StatusCode = 301
				resp.Header.Set("Location", fmt.Sprintf("https://%s/login/", host))
				if bad == "redirect" {
					resp.Header.Set("Location", "https://other.invalid/")
				}
			} else if r.URL.Path == "/login/" {
				resp.StatusCode = 200
			} else if r.URL.Path == "/api/v1/overview" {
				resp.StatusCode = 401
				if bad == "cached" {
					resp.Header.Set("CF-Cache-Status", "HIT")
				}
				if bad == "public" {
					resp.StatusCode = 200
				}
			}
			return resp, nil
		})
		ok, _ := probe(t.Context(), c, host)
		if ok != (bad == "") {
			t.Fatal(bad)
		}
	}
}

func TestVerificationTimeoutDetails(t *testing.T) {
	for _, reason := range []string{"DNS lookup failed", "HTTP 502", "request timed out", "connection failed"} {
		c := client()
		c.Transport = transport(func(r *http.Request) (*http.Response, error) {
			switch reason {
			case "DNS lookup failed":
				return nil, &net.DNSError{Name: "private-error", IsNotFound: true}
			case "HTTP 502":
				return response(502, "private-error"), nil
			case "request timed out":
				return nil, context.DeadlineExceeded
			default:
				return nil, errors.New("private-error")
			}
		})
		err := verifyPublic(t.Context(), c, host, 0)
		if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "/login/") || strings.Contains(err.Error(), "private-error") {
			t.Fatalf("unexpected diagnostic: %v", err)
		}
	}
}
