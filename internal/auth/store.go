// Package auth implements single-owner passkeys for a single pinned HTTPS origin.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
	_ "modernc.org/sqlite"

	"vps-monitor/internal/httpserver"
)

const (
	rpID         = "monitor.test"
	Origin       = "https://" + rpID
	sessionLife  = 24 * time.Hour
	ceremonyLife = 2 * time.Minute
)

var denied = errors.New("authorization denied")

type Service struct {
	host, origin string
	db           *sql.DB
	webauthn     *wa.WebAuthn
	now          func() time.Time
	owner        owner
	mu           sync.Mutex
	reset        time.Time
	attempts     int
}

type owner struct {
	id   []byte
	keys []wa.Credential
}

func (o owner) WebAuthnID() []byte { return o.id }

func (owner) WebAuthnName() string { return "owner" }

func (owner) WebAuthnDisplayName() string { return "Owner" }

func (o owner) WebAuthnCredentials() []wa.Credential { return o.keys }

const schema = `
CREATE TABLE owner (id BLOB PRIMARY KEY);
CREATE TABLE passkeys (id TEXT PRIMARY KEY, credential BLOB NOT NULL, state TEXT NOT NULL CHECK(state IN ('pending','approved','revoked','rejected')));
CREATE TABLE auth_invitations (digest BLOB PRIMARY KEY, expires INTEGER NOT NULL);
CREATE TABLE auth_challenges (digest BLOB PRIMARY KEY, registration INTEGER NOT NULL, data BLOB NOT NULL, expires INTEGER NOT NULL);
CREATE TABLE sessions (digest BLOB PRIMARY KEY, key_id TEXT NOT NULL REFERENCES passkeys(id), expires INTEGER NOT NULL);
CREATE TABLE audit_logs (id INTEGER PRIMARY KEY, event TEXT NOT NULL, at INTEGER NOT NULL);
PRAGMA user_version=1;`

// Open uses a dedicated authentication file in a private test directory.
func Open(ctx context.Context, path string, now func() time.Time) (*Service, error) {
	return openIdentity(ctx, path, rpID, Origin, now)
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// OpenProduction requires a canonical HTTPS origin and a host-only RP ID.
func OpenProduction(ctx context.Context, path, host, origin string, now func() time.Time) (*Service, error) {
	if host == rpID || len(host) > 253 || !strings.Contains(host, ".") || origin != "https://"+host {
		return nil, denied
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return nil, denied
		}
	}
	if host[strings.LastIndexByte(host, '.')+1] < 'a' {
		return nil, denied
	}
	return openIdentity(ctx, path, host, origin, now)
}

func openIdentity(ctx context.Context, path, host, origin string, now func() time.Time) (*Service, error) {
	timeout := wa.TimeoutConfig{Timeout: ceremonyLife}
	engine, err := wa.New(&wa.Config{RPID: host, RPDisplayName: "VPS Monitor", RPOrigins: []string{origin},
		AuthenticatorSelection: protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired},
		Timeouts:               wa.TimeoutsConfig{Login: timeout, Registration: timeout}})
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_pragma=foreign_keys(1)&_pragma=busy_timeout(1000)&_txlock=immediate"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Service{host: host, origin: origin, db: db, webauthn: engine, now: now}
	err = s.write(ctx, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		switch version {
		case 0:
			if _, err := tx.ExecContext(ctx, schema); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO owner VALUES(?)", random()); err != nil {
				return err
			}
			if host != rpID {
				if _, err := tx.ExecContext(ctx, "CREATE TABLE web_identity(id INTEGER PRIMARY KEY CHECK(id=1),origin TEXT NOT NULL)"); err != nil {
					return err
				}
				if _, err := tx.ExecContext(ctx, "INSERT INTO web_identity VALUES(1,?)", origin); err != nil {
					return err
				}
			}
		case 1:
			var pinned string
			if host != rpID {
				if tx.QueryRowContext(ctx, "SELECT origin FROM web_identity WHERE id=1").Scan(&pinned) != nil || pinned != origin {
					return denied
				}
			} else {
				var count int
				if tx.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_schema WHERE name='web_identity'").Scan(&count) != nil || count != 0 {
					return denied
				}
			}
		default:
			return errors.New("unknown auth schema")
		}
		return tx.QueryRowContext(ctx, "SELECT id FROM owner").Scan(&s.owner.id)
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Service) Close() error { return s.db.Close() }

func random() []byte { b := make([]byte, 32); rand.Read(b); return b }

func token() string { return base64.RawURLEncoding.EncodeToString(random()) }

func digest(value string) []byte { sum := sha256.Sum256([]byte(value)); return sum[:] }

func (s *Service) write(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) audit(ctx context.Context, tx *sql.Tx, event string) error {
	_, err := tx.ExecContext(ctx, "INSERT INTO audit_logs(event,at) VALUES(?,?)", event, s.now().Unix())
	return err
}

func (s *Service) Lookup(ctx context.Context, sum [32]byte) (httpserver.Session, error) {
	var expires int64
	err := s.db.QueryRowContext(ctx, `SELECT expires FROM sessions JOIN passkeys ON key_id=id
 WHERE digest=? AND state='approved' AND expires>?`, sum[:], s.now().Unix()).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return httpserver.Session{}, nil
	}
	if err != nil {
		return httpserver.Session{}, err
	}
	return httpserver.Session{Owner: true, Approved: true, ExpiresAt: time.Unix(expires, 0).UTC()}, nil
}

func one(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return denied
	}
	return nil
}

func (s *Service) AuditLogs(ctx context.Context, p httpserver.Page) ([]httpserver.AuditEvent, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,event,at FROM audit_logs WHERE (?=0 OR id<?) ORDER BY id DESC LIMIT ?", p.BeforeID, p.BeforeID, p.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var events []httpserver.AuditEvent
	for rows.Next() {
		var e httpserver.AuditEvent
		var at int64
		if err := rows.Scan(&e.ID, &e.Event, &at); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		events = append(events, e)
	}
	return events, rows.Err()
}
