// Package web serves the static, data-free output of the Astro build.
package web

import (
	"embed"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var assets embed.FS

// Pages exposes only known shells and their build assets. API requests stay
// with the existing authenticated router, including all unknown API paths.
func Pages(api http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.EscapedPath()
		if r.Method != "GET" && r.Method != "HEAD" {
			api.ServeHTTP(w, r)
			return
		}
		var file string
		switch strings.TrimSuffix(p, "/") {
		case "":
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "/login/", http.StatusFound)
			return
		case "/login", "/invitation", "/overview", "/history", "/workloads", "/security", "/maintenance", "/alerts", "/deliveries":
			file = "dist" + strings.TrimSuffix(p, "/") + "/index.html"
		case "/manifest.webmanifest", "/icon.svg":
			file = "dist" + p
		default:
			if !strings.HasPrefix(p, "/_astro/") || path.Clean(p) != p {
				api.ServeHTTP(w, r)
				return
			}
			file = "dist" + p
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		data, err := assets.ReadFile(file)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		kind := mime.TypeByExtension(path.Ext(file))
		if path.Ext(file) == ".webmanifest" {
			kind = "application/manifest+json"
		}
		w.Header().Set("Content-Type", kind)
		if r.Method == "GET" {
			w.Write(data)
		}
	})
}
