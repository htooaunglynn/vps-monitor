package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEmbeddedPages(t *testing.T) {
	h := Pages(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(418) }))
	for _, p := range []string{"login/", "invitation/", "overview/", "history/", "workloads/", "security/", "maintenance/", "alerts/", "deliveries/", "manifest.webmanifest", "icon.svg"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/"+p, nil))
		if w.Code != 200 || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || w.Body.Len() == 0 {
			t.Errorf("%s: %d", p, w.Code)
		}
	}
	for _, p := range []string{"/api/v1/overview", "/api/v1/ingest/system", "/control", "/src/pages", "/_astro/../overview/index.html", "/dist/"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", p, nil))
		if w.Code != 418 {
			t.Errorf("intercepted %s", p)
		}
	}
}
