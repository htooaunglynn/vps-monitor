package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"vps-monitor/internal/httpserver"
)

const flowCookie = "__Host-vps-ceremony"

func cookie(r *http.Request, name string) string {
	values := r.CookiesNamed(name)
	if len(values) != 1 || len(values[0].Value) != 43 {
		return ""
	}
	return values[0].Value
}

func setCookie(w http.ResponseWriter, name, value string, life time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: int(life / time.Second)})
}

func csrf(session string) string {
	return base64.RawURLEncoding.EncodeToString(digest("csrf:" + session))
}

// Web leaves all other paths to the read-only dashboard. Control is never mounted.
func (s *Service) Web(reads http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutPrefix(r.URL.EscapedPath(), "/api/v1/auth/")
		if !ok {
			reads.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		method := "POST"
		switch path {
		case "session":
			method = "GET"
		case "register/begin", "register/finish", "login/begin", "login/finish", "logout":
		default:
			http.NotFound(w, r)
			return
		}
		if r.Method != method {
			w.Header().Set("Allow", method)
			http.Error(w, "method not allowed", 405)
			return
		}
		if r.URL.RawQuery != "" || r.Host != s.host {
			http.Error(w, "forbidden", 403)
			return
		}
		origins := r.Header.Values("Origin")
		if (method == "POST" || len(origins) > 0) && (len(origins) != 1 || origins[0] != s.origin) {
			http.Error(w, "forbidden", 403)
			return
		}
		if method == "POST" {
			media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if err != nil || media != "application/json" {
				http.Error(w, "expected JSON", 415)
				return
			}
		}
		if path != "session" && path != "logout" && !s.allow() {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "rate limited", 429)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil {
			http.Error(w, "invalid body", 413)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		result, err := s.request(ctx, w, r, path, body)
		if errors.Is(err, denied) {
			http.Error(w, "unauthorized", 401)
			return
		}
		if err != nil {
			http.Error(w, "unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(result)
	})
}

func (s *Service) request(ctx context.Context, w http.ResponseWriter, r *http.Request, path string, body []byte) (any, error) {
	old := cookie(r, httpserver.SessionCookie)
	registration := strings.HasPrefix(path, "register/")
	switch path {
	case "session", "logout":
		session, err := s.Lookup(ctx, sha256.Sum256([]byte(old)))
		if err != nil {
			return nil, err
		}
		if !session.Owner {
			return nil, denied
		}
		if path == "session" {
			return map[string]any{"expires_at": session.ExpiresAt, "csrf": csrf(old)}, nil
		}
		if subtle.ConstantTimeCompare([]byte(csrf(old)), []byte(r.Header.Get("X-CSRF-Token"))) != 1 {
			return nil, denied
		}
		err = s.write(ctx, func(tx *sql.Tx) error {
			if err := one(tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", digest(old))); err != nil {
				return err
			}
			return s.audit(ctx, tx, "logout")
		})
		if err == nil {
			setCookie(w, httpserver.SessionCookie, "", -time.Second)
		}
		return struct{}{}, err
	case "register/begin", "login/begin":
		var input struct {
			Invitation string `json:"invitation"`
		}
		if json.Unmarshal(body, &input) != nil || (registration && len(input.Invitation) != 43) {
			return nil, denied
		}
		options, handle, err := s.begin(ctx, registration, input.Invitation)
		if err == nil {
			setCookie(w, flowCookie, handle, ceremonyLife)
		}
		return options, err
	default:
		handle := cookie(r, flowCookie)
		if handle == "" {
			return nil, denied
		}
		out, err := s.finish(ctx, registration, handle, old, body)
		setCookie(w, flowCookie, "", -time.Second)
		if err == nil && out.session != "" {
			setCookie(w, httpserver.SessionCookie, out.session, sessionLife)
		}
		return out, err
	}
}
