package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"
)

type Command struct{ Action, ID string }

type Key struct{ ID, State string }

type Result struct {
	Invitation string `json:"invitation,omitempty"`
	Keys       []Key  `json:"keys,omitempty"`
}

// Control is mounted exclusively on the private administrator Unix socket.
func (s *Service) Control(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || r.URL.Path != "/" || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var cmd Command
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&cmd) != nil {
		http.Error(w, "invalid command", 400)
		return
	}
	result, err := s.admin(ctx, cmd)
	if err != nil {
		http.Error(w, "command failed", 400)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (s *Service) admin(ctx context.Context, cmd Command) (Result, error) {
	var out Result
	err := s.write(ctx, func(tx *sql.Tx) error {
		switch cmd.Action {
		case "list", "pending":
			rows, err := tx.QueryContext(ctx, "SELECT id,state FROM passkeys WHERE ?='list' OR state='pending' ORDER BY rowid DESC LIMIT 100", cmd.Action)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var key Key
				if err := rows.Scan(&key.ID, &key.State); err != nil {
					return err
				}
				out.Keys = append(out.Keys, key)
			}
			return rows.Err()
		case "recover", "invite":
			if cmd.Action == "recover" {
				if _, err := tx.ExecContext(ctx, `DELETE FROM sessions; DELETE FROM auth_challenges; DELETE FROM auth_invitations;
 UPDATE passkeys SET state='revoked' WHERE state IN ('approved','pending')`); err != nil {
					return err
				}
			}
			out.Invitation = token()
			if _, err := tx.ExecContext(ctx, "INSERT INTO auth_invitations VALUES(?,?)", digest(out.Invitation), s.now().Add(5*time.Minute).Unix()); err != nil {
				return err
			}
		case "approve", "reject", "revoke":
			state := map[string]string{"approve": "approved", "reject": "rejected", "revoke": "revoked"}[cmd.Action]
			previous := "pending"
			if cmd.Action == "revoke" {
				previous = "approved"
			}
			if err := one(tx.ExecContext(ctx, "UPDATE passkeys SET state=? WHERE id=? AND state=?", state, cmd.ID, previous)); err != nil {
				return err
			}
			if cmd.Action == "revoke" {
				if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE key_id=?", cmd.ID); err != nil {
					return err
				}
			}
		case "logout-all":
			if _, err := tx.ExecContext(ctx, "DELETE FROM sessions; DELETE FROM auth_challenges"); err != nil {
				return err
			}
		default:
			return denied
		}
		return s.audit(ctx, tx, cmd.Action)
	})
	if err != nil {
		return Result{}, err
	}
	return out, nil
}
