package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/auth"
)

func TestLocalClient(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := auth.Open(t.Context(), filepath.Join(dir, "auth-test.db"), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ln, err := net.Listen("unix", filepath.Join(dir, "admin.sock"))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(s.Control)}
	defer server.Close()
	go server.Serve(ln)
	var buf bytes.Buffer
	if err := Run(t.Context(), []string{"auth-test", dir, "invite"}, &buf); err != nil {
		t.Fatal(err)
	}
	var result auth.Result
	if json.Unmarshal(buf.Bytes(), &result) != nil || len(result.Invitation) != 43 {
		t.Fatal("invitation unavailable")
	}
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := Run(t.Context(), []string{"auth-test", dir, "recover"}, &buf); err == nil {
		t.Fatal("accepted shared directory")
	}
}

func TestServeShutdown(t *testing.T) {
	if os.Getenv("VPS_MONITOR_TEST_LOOPBACK") != "1" {
		t.Skip("requires free loopback port 8080")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	ready := make(chan struct{})
	done := make(chan error, 1)
	socket := filepath.Join(dir, "admin.sock")
	go func() { done <- serve(ctx, dir, socket, ready, false) }()
	select {
	case err := <-done:
		cancel()
		t.Fatal(err)
	case <-ready:
	}
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(socket); !os.IsNotExist(err) {
			t.Error("left socket")
		}
	}()
	if info, err := os.Stat(socket); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("socket permissions")
	}
	if _, err := control(ctx, socket, auth.Command{Action: "pending"}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	for path, want := range map[string]int{"auth/login/begin": 200, "auth/approve": 404, "control": 404, "ingest/system": 404} {
		req, err := http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:8080/api/v1/"+path, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "monitor.test"
		req.Header.Set("Origin", auth.Origin)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s got %d", path, resp.StatusCode)
		}
	}
}

func TestProductionHostBoundary(t *testing.T) {
	const host = "dash.example.org"
	h := exactOrigin(host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		host, origin string
		want         int
	}{
		{host, "https://" + host, 204}, {host, "", 204}, {"monitor.test", "", 403}, {host, auth.Origin, 403},
	} {
		r := httptest.NewRequest("GET", "https://"+tc.host+"/api/v1/overview", nil)
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatal(w.Code)
		}
	}
}
