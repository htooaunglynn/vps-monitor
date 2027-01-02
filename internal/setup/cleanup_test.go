package setup

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestCloudflareCleanup(t *testing.T) {
	for _, tc := range []string{"owned", "rolled back", "wrong marker", "other alias", "extra route", "modified rule", "denied", "delete failed", "wrong tunnel"} {
		t.Run(tc, func(t *testing.T) {
			s := State{Host: host, Marker: "vps_monitor_aaaaaaaaaaaaaaaaaaaaaaaa", Zone: zid, Tunnel: tid, DNS: zid, Routed: true}
			var deleted []string
			c := client()
			c.Transport = transport(func(req *http.Request) (*http.Response, error) {
				p := req.URL.Path
				if req.Method == "DELETE" {
					deleted = append(deleted, p)
					if tc == "delete failed" {
						return response(403, nil), nil
					}
					return response(200, object{}), nil
				}
				if req.Method != "GET" {
					t.Fatalf("unexpected request %s", req.Method)
				}
				switch {
				case p == "/zones":
					if tc == "denied" {
						return response(403, nil), nil
					}
					if req.URL.Query().Get("name") == host {
						return response(200, []zone{}), nil
					}
					return response(200, []object{{"name": "example.org", "status": "active", "id": zid, "account": object{"id": zid}}}), nil
				case strings.HasSuffix(p, "/"+tid):
					status := "down"
					if tc == "wrong tunnel" {
						return response(200, tunnel{ID: tid, Name: "other", Status: "healthy", Remote: true}), nil
					}
					return response(200, tunnel{ID: tid, Name: s.Marker, Status: status, Remote: true}), nil
				case strings.HasSuffix(p, "/configurations"):
					routes := []ingress{{host, "http://127.0.0.1:8080"}, {"", "http_status:404"}}
					if tc == "extra route" {
						routes = append(routes, ingress{"other.example.org", "http://localhost:8000"})
					}
					return response(200, object{"config": object{"ingress": routes}}), nil
				case strings.HasSuffix(p, "/dns_records"):
					rows := []record{{ID: zid, Name: host, Type: "CNAME", Proxied: true, Content: tid + ".cfargotunnel.com", Comment: s.Marker}}
					if tc == "rolled back" {
						rows = nil
					}
					if tc == "wrong marker" {
						rows[0].Comment = "other"
					}
					if tc == "other alias" && req.URL.Query().Get("content") != "" {
						rows = append(rows, record{ID: "other"})
					}
					if rows == nil {
						rows = []record{}
					}
					return response(200, rows), nil
				case strings.HasSuffix(p, "/entrypoint"):
					phase := strings.Split(p, "/")[5]
					r := policies(host, s.Marker)[phase]
					r.ID = strings.Repeat("b", 32)
					if phase == "http_request_dynamic_redirect" {
						r.ID = strings.Repeat("c", 32)
					}
					if tc == "modified rule" {
						r.Enabled = false
					}
					return response(200, ruleset{zid, []rule{{Ref: "unrelated"}, r}}), nil
				}
				t.Fatal("unexpected request")
				return nil, nil
			})
			err := (api{"https://mock.invalid", "synthetic", c}).cleanup(t.Context(), s, io.Discard)
			switch tc {
			case "owned", "rolled back":
				want := 4
				if tc == "rolled back" {
					want = 3
				}
				if err != nil || len(deleted) != want || !strings.HasSuffix(deleted[want-1], "/cfd_tunnel/"+tid) {
					t.Fatalf("unexpected cleanup %v: %v", deleted, err)
				}
				if want == 4 && !strings.HasSuffix(deleted[0], "/dns_records/"+zid) {
					t.Fatal("DNS must be removed first")
				}
				for _, p := range deleted[want-3 : want-1] {
					if !strings.Contains(p, "/rulesets/"+zid+"/rules/") {
						t.Fatal("unexpected ruleset deletion")
					}
				}
			case "delete failed":
				if err == nil || len(deleted) != 1 {
					t.Fatal("continued after delete failed")
				}
			default:
				if err == nil || len(deleted) != 0 {
					t.Fatalf("unsafe removal %v", deleted)
				}
			}
		})
	}
}

func TestTokenInputAndDiagnostic(t *testing.T) {
	for _, bad := range []string{Template(), "Bearer synthetic", "https://dash.cloudflare.com/", ""} {
		if validateToken(bad) == nil {
			t.Fatal("accepted incorrect token format")
		}
	}
	c := client()
	c.Transport = transport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(`{"success":false,"errors":[{"code":6003,"message":"private-error"}]}`))}, nil
	})
	a := api{"https://mock.invalid", "synthetic", c}
	for path, label := range map[string]string{"/zones?name=private": "zone lookup", "/zones/id/dns_records": "DNS records", "/zones/id/rulesets/phases/http_request_cache_settings/entrypoint": "cache rule lookup"} {
		err := a.call(t.Context(), "GET", path, nil, nil)
		if err == nil || !strings.Contains(err.Error(), label) || !strings.Contains(err.Error(), "6003") || strings.Contains(err.Error(), "private") {
			t.Fatal("missing or unsafe diagnostic")
		}
	}
}
