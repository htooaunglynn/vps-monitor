package setup

import (
	"net/url"
	"strings"
	"testing"
)

func TestTemplate(t *testing.T) {
	u, err := url.Parse(Template())
	if err != nil || u.Host != "dash.cloudflare.com" || strings.Count(u.Query().Get("permissionGroupKeys"), "key") != 5 {
		t.Fatal("missing template permissions")
	}
}
func TestHostname(t *testing.T) {
	for _, host := range []string{"monitor.test", "https://bad.org", "example.org/path", "127.0.0.1", "example..org", "-a.example.org", "x.example.org\n"} {
		if ValidHost(host) {
			t.Fatal(host)
		}
	}
	if !ValidHost("monitor.example.org") {
		t.Fatal("valid host rejected")
	}
}
