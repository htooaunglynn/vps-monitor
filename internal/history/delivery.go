package history

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"

	"vps-monitor/internal/monitor"
)

// Upgrade the existing outbox in place, including pending 1C transitions.
const deliveryMigration = `
ALTER TABLE notification_logs ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_logs ADD COLUMN next_attempt_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_logs ADD COLUMN lease_until INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_logs ADD COLUMN retry_after INTEGER NOT NULL DEFAULT 0;
ALTER TABLE notification_logs ADD COLUMN last_error_code TEXT NOT NULL DEFAULT '';
ALTER TABLE notification_logs ADD COLUMN report_end INTEGER;
CREATE INDEX delivery_due ON notification_logs(state,next_attempt_at);
CREATE INDEX delivery_order ON notification_logs(alert_id,state);
CREATE INDEX delivery_pause ON notification_logs(destination_alias,retry_after);
ALTER TABLE alerts ADD COLUMN critical_at INTEGER;
UPDATE settings SET system_version=2;`

const MaxAttempts = 5

type Delivery struct {
	Key, Destination, Text string
	Attempt                int
	lease                  int64
}

// Claim holds the write lock only while selecting and leasing one item.
// A crash after the last claim leaves acceptance uncertain, not a sixth try.
func (s *SystemStore) Claim(ctx context.Context, now time.Time) (*Delivery, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	stamp := now.Unix()
	if _, err = tx.ExecContext(ctx, `UPDATE notification_logs SET state='failed',last_error_code='lease_expired',lease_until=0
 WHERE state='pending' AND attempts>=? AND lease_until<=?`, MaxAttempts, stamp); err != nil {
		return nil, err
	}
	if err = skipOld(ctx, tx, monitor.Cutoff(now), now); err != nil {
		return nil, err
	}
	var d Delivery
	d.lease = deadline(now.Add(time.Minute))
	err = tx.QueryRowContext(ctx, `UPDATE notification_logs SET attempts=attempts+1,lease_until=?
 WHERE rowid=(
 SELECT n.rowid FROM notification_logs n
 WHERE n.state='pending' AND n.next_attempt_at<=? AND n.lease_until<=?
 AND NOT EXISTS (SELECT 1 FROM notification_logs p WHERE p.alert_id=n.alert_id
 AND p.rowid<n.rowid AND p.state NOT IN ('sent','skipped'))
 AND NOT EXISTS (SELECT 1 FROM notification_logs p WHERE p.destination_alias=n.destination_alias AND p.retry_after>?)
 ORDER BY n.rowid LIMIT 1)
 RETURNING event_key,destination_alias,safe_payload,attempts`, d.lease, stamp, stamp, stamp).Scan(&d.Key, &d.Destination, &d.Text, &d.Attempt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	return &d, tx.Commit()
}

func skipOld(ctx context.Context, tx *sql.Tx, end, now time.Time) error {
	_, err := tx.ExecContext(ctx, `UPDATE notification_logs SET state='skipped',last_error_code='superseded',lease_until=0
 WHERE destination_alias='daily' AND state IN ('pending','failed') AND report_end<? AND lease_until<=?`, end.Unix(), now.Unix())
	return err
}

// Finish can only acknowledge the attempt that actually held this lease.
// An empty code means acceptance. A zero retry time makes a failure terminal.
func (s *SystemStore) Finish(ctx context.Context, d Delivery, now time.Time, code string, next, pause time.Time) error {
	state := "failed"
	var sent any
	var due, until int64
	if code == "" {
		state = "sent"
		sent = now.Unix()
	} else if !next.IsZero() && d.Attempt < MaxAttempts {
		state = "pending"
		due = deadline(next)
	}
	if !pause.IsZero() {
		until = deadline(pause)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE notification_logs SET state=?,sent_at=?,last_error_code=?,next_attempt_at=?,retry_after=?,lease_until=0
 WHERE state='pending' AND event_key=? AND attempts=? AND lease_until=?`, state, sent, code, due, until, d.Key, d.Attempt, d.lease)
	return changedOne(res, err)
}

// Whole-second SQLite deadlines must never shorten Retry-After.
func deadline(t time.Time) int64 {
	seconds := t.Unix()
	if t.Nanosecond() > 0 {
		seconds++
	}
	return seconds
}

func changedOne(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n != 1 {
		return errors.New("delivery state changed")
	}
	return nil
}

type Failure struct {
	Key      string `json:"event_key"`
	Attempts int    `json:"attempts"`
	Code     string `json:"error_code"`
}
type QueueStatus struct {
	Counts map[string]int `json:"counts"`
	Failed []Failure      `json:"failed"`
}

func queueDB(path, mode string) (*sql.DB, error) {
	if !filepath.IsAbs(path) || !private(filepath.Dir(path)) {
		return nil, invalid
	}
	return open(path, mode)
}

func SlackStatus(ctx context.Context, path string) (QueueStatus, error) {
	v := QueueStatus{Counts: map[string]int{}, Failed: []Failure{}}
	db, err := queueDB(path, "ro")
	if err != nil {
		return v, err
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, "SELECT state,count(*) FROM notification_logs GROUP BY state")
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		var state string
		var count int
		if err = rows.Scan(&state, &count); err != nil {
			return v, err
		}
		v.Counts[state] = count
	}
	if err = rows.Err(); err != nil {
		return v, err
	}
	failed, err := db.QueryContext(ctx, "SELECT event_key,attempts,last_error_code FROM notification_logs WHERE state='failed' ORDER BY rowid LIMIT 100")
	if err != nil {
		return v, err
	}
	defer failed.Close()
	for failed.Next() {
		var f Failure
		if err = failed.Scan(&f.Key, &f.Attempts, &f.Code); err != nil {
			return v, err
		}
		v.Failed = append(v.Failed, f)
	}
	return v, failed.Err()
}

func RetryFailed(ctx context.Context, path, key string) error {
	db, err := queueDB(path, "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	return changedOne(db.ExecContext(ctx, `UPDATE notification_logs SET state='pending',attempts=0,lease_until=0,
 next_attempt_at=0,last_error_code='' WHERE event_key=? AND state='failed'`, key))
}
