package auth

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	wa "github.com/go-webauthn/webauthn/webauthn"
)

func (s *Service) begin(ctx context.Context, registration bool, invitation string) (any, string, error) {
	var options any
	var session *wa.SessionData
	var err error
	if registration {
		options, session, err = s.webauthn.BeginRegistration(s.owner)
	} else {
		options, session, err = s.webauthn.BeginDiscoverableLogin()
	}
	if err != nil {
		return nil, "", err
	}
	data, err := json.Marshal(session)
	if err != nil {
		return nil, "", err
	}
	handle := token()
	err = s.write(ctx, func(tx *sql.Tx) error {
		now := s.now()
		for _, stmt := range []string{"DELETE FROM auth_invitations WHERE expires<=?", "DELETE FROM auth_challenges WHERE expires<=?", "DELETE FROM sessions WHERE expires<=?"} {
			if _, err := tx.ExecContext(ctx, stmt, now.Unix()); err != nil {
				return err
			}
		}
		if registration {
			if err := one(tx.ExecContext(ctx, "DELETE FROM auth_invitations WHERE digest=? AND expires>?", digest(invitation), now.Unix())); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO auth_challenges VALUES(?,?,?,?)", digest(handle), registration, data, now.Add(ceremonyLife).Unix())
		return err
	})
	return options, handle, err
}

func keyID(raw []byte) string { return base64.RawURLEncoding.EncodeToString(digest(string(raw))) }

func (s *Service) verify(ctx context.Context, tx *sql.Tx, registration bool, session wa.SessionData, body []byte) (*wa.Credential, error) {
	if registration {
		parsed, err := protocol.ParseCredentialCreationResponseBytes(body)
		if err != nil || parsed.Response.CollectedClientData.Origin != s.origin {
			return nil, denied
		}
		return s.webauthn.CreateCredential(s.owner, session, parsed)
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(body)
	if err != nil || parsed.Response.CollectedClientData.Origin != s.origin {
		return nil, denied
	}
	return s.webauthn.ValidateDiscoverableLogin(func(raw, handle []byte) (wa.User, error) {
		if !bytes.Equal(handle, s.owner.id) {
			return nil, denied
		}
		var data []byte
		if err := tx.QueryRowContext(ctx, "SELECT credential FROM passkeys WHERE id=? AND state='approved'", keyID(raw)).Scan(&data); err != nil {
			return nil, err
		}
		var key wa.Credential
		if err := json.Unmarshal(data, &key); err != nil {
			return nil, err
		}
		return owner{id: s.owner.id, keys: []wa.Credential{key}}, nil
	}, session, parsed)
}

type outcome struct {
	ID      string `json:"id,omitempty"`
	State   string `json:"state"`
	session string
}

// Consume a challenge even on failed verification. Hold the writer lock through
// verification so approval, counters, recovery and session creation serialize.
func (s *Service) finish(ctx context.Context, registration bool, handle, old string, body []byte) (outcome, error) {
	var out outcome
	err := s.write(ctx, func(tx *sql.Tx) error {
		var data []byte
		err := tx.QueryRowContext(ctx, "DELETE FROM auth_challenges WHERE digest=? AND registration=? AND expires>? RETURNING data", digest(handle), registration, s.now().Unix()).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return denied
		}
		if err != nil {
			return err
		}
		var session wa.SessionData
		if err := json.Unmarshal(data, &session); err != nil {
			return err
		}
		key, err := s.verify(ctx, tx, registration, session, body)
		if err != nil || key.Authenticator.CloneWarning {
			return s.audit(ctx, tx, "verification-failed")
		}
		id := keyID(key.ID)
		// Retain the public key and counter, never the raw attestation response.
		key.Attestation = wa.CredentialAttestation{}
		encoded, err := json.Marshal(key)
		if err != nil {
			return err
		}
		if registration {
			result, err := tx.ExecContext(ctx, "INSERT INTO passkeys VALUES(?,?,'pending') ON CONFLICT(id) DO NOTHING", id, encoded)
			if err != nil {
				return err
			}
			if n, _ := result.RowsAffected(); n != 1 {
				return s.audit(ctx, tx, "duplicate-key")
			}
			out = outcome{ID: id, State: "pending"}
			return s.audit(ctx, tx, "pending")
		}
		if err := one(tx.ExecContext(ctx, "UPDATE passkeys SET credential=? WHERE id=? AND state='approved'", encoded, id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE digest=?", digest(old)); err != nil {
			return err
		}
		out = outcome{State: "authenticated", session: token()}
		if _, err := tx.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,?)", digest(out.session), id, s.now().Add(sessionLife).Unix()); err != nil {
			return err
		}
		return s.audit(ctx, tx, "login")
	})
	if err != nil {
		return outcome{}, err
	}
	if out.State == "" {
		return outcome{}, denied
	}
	return out, nil
}

// A single owner shares one budget. Forwarded addresses cannot bypass it.
func (s *Service) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if !now.Before(s.reset) {
		s.reset = now.Add(time.Minute)
		s.attempts = 0
	}
	if s.attempts >= 30 {
		return false
	}
	s.attempts++
	return true
}
