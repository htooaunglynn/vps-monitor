// Package ingestion serves the local system collector on Linux.
package ingestion

import (
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"

	"vps-monitor/internal/metrics"
)

// Scope binds the system token to one server and one Unix identity.
type Scope struct {
	ServerID, Token string
	UID             uint32
}

type Save func(context.Context, metrics.Sample, time.Time) error
type peerKey struct{}

func peerContext(ctx context.Context, c net.Conn) context.Context {
	conn, ok := c.(*net.UnixConn)
	if !ok {
		return ctx
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return ctx
	}
	var peer *syscall.Ucred
	var sockErr error
	err = raw.Control(func(fd uintptr) {
		peer, sockErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || sockErr != nil || peer == nil {
		return ctx
	}
	return context.WithValue(ctx, peerKey{}, peer.Uid)
}

func Listen(path string, scope Scope, save Save, now func() time.Time) (*http.Server, *net.UnixListener, error) {
	if len(path) == 0 || path[0] != '/' || scope.ServerID == "" || len(scope.Token) < 32 || save == nil || now == nil {
		return nil, nil, errors.New("invalid ingestion configuration")
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	if err := os.Chmod(path, 0660); err != nil {
		listener.Close()
		return nil, nil, err
	}
	server := &http.Server{
		ConnContext:       peerContext,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       4 * time.Second,
		WriteTimeout:      8 * time.Second,
		IdleTimeout:       5 * time.Second,
		MaxHeaderBytes:    4096,
		// Never print untrusted HTTP parser diagnostics.
		ErrorLog: log.New(io.Discard, "", 0),
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" || r.URL.Path != "/api/v1/ingest/system" || r.URL.RawQuery != "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			uid, ok := r.Context().Value(peerKey{}).(uint32)
			auth := r.Header.Values("Authorization")
			if !ok || uid != scope.UID || len(auth) != 1 || subtle.ConstantTimeCompare([]byte(auth[0]), []byte("Bearer "+scope.Token)) != 1 {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if r.Header.Get("Content-Type") != "application/json" || r.Header.Get("Content-Encoding") != "" {
				w.WriteHeader(http.StatusUnsupportedMediaType)
				return
			}
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
			if err != nil {
				w.WriteHeader(http.StatusRequestEntityTooLarge)
				return
			}
			at := now().UTC()
			s, err := metrics.Decode(body, at)
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if s.ServerID != scope.ServerID {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			switch err := save(ctx, s, at); {
			case err == nil:
				w.WriteHeader(http.StatusNoContent)
			case errors.Is(err, metrics.ErrConflict):
				w.WriteHeader(http.StatusConflict)
			default:
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		}),
	}
	return server, listener, nil
}
