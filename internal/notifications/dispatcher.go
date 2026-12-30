// Package notifications dispatches only explicitly labeled mock deliveries.
package notifications

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

const (
	Incidents = "mock-incidents"
	Daily     = "mock-daily"
	leaseTime = 30 * time.Second
)

type Dispatcher struct {
	db       *sql.DB
	endpoint string
	client   *http.Client
}

func New(db *sql.DB, endpoint string) *Dispatcher {
	return &Dispatcher{db: db, endpoint: endpoint, client: &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

type job struct {
	id, lease            int64
	attempts             int
	destination, payload string
	unresolved           bool
}

// The conditional update is the claim. An older worker cannot complete a reclaimed lease.
func (d *Dispatcher) claim(ctx context.Context, now time.Time) (job, error) {
	var j job
	j.lease = now.Add(leaseTime).UnixNano()
	err := d.db.QueryRowContext(ctx, `UPDATE notification_logs SET state='leased',lease_until=?,next_attempt_at=NULL
 WHERE id=(
 SELECT n.id FROM notification_logs n
 WHERE n.destination_alias IN (?,?) AND
 ((n.state IN ('pending','retry') AND n.next_attempt_at<=?) OR (n.state='leased' AND n.lease_until<=?))
 AND NOT EXISTS (SELECT 1 FROM notification_logs prior WHERE prior.alert_id=n.alert_id
 AND prior.id<n.id AND prior.state IN ('pending','retry','leased'))
 ORDER BY coalesce(n.next_attempt_at,n.lease_until),n.id LIMIT 1)
 RETURNING id,destination_alias,safe_payload,attempts,
 EXISTS(SELECT 1 FROM alerts WHERE alerts.id=notification_logs.alert_id AND resolved_at IS NULL AND peak_severity='critical')`,
		j.lease, Incidents, Daily, now.UnixNano(), now.UnixNano()).Scan(&j.id, &j.destination, &j.payload, &j.attempts, &j.unresolved)
	return j, err
}

type result struct {
	code      string
	permanent bool
	wait      time.Duration
}

// DispatchOne posts outside the write transaction. A crash after acceptance may cause a duplicate.
func (d *Dispatcher) DispatchOne(ctx context.Context, now time.Time) (bool, error) {
	j, err := d.claim(ctx, now)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	text, critical, err := format(j)
	if j.attempts >= 5 && !(critical && j.unresolved) {
		_, err = d.db.ExecContext(ctx, `UPDATE notification_logs SET state='failed',lease_until=NULL,
 last_error_code=coalesce(last_error_code,'uncertain') WHERE id=? AND state='leased' AND lease_until=?`, j.id, j.lease)
		return true, err
	}
	if err != nil {
		return true, d.finish(ctx, j, now, result{code: "invalid_payload", permanent: true}, false)
	}
	// Count before sending so a crash cannot reset the normal attempt budget.
	res, err := d.db.ExecContext(ctx, "UPDATE notification_logs SET attempts=attempts+1 WHERE id=? AND state='leased' AND lease_until=?", j.id, j.lease)
	if err != nil {
		return true, err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return true, err
	}
	j.attempts++
	outcome := d.post(ctx, j.destination, text)
	return true, d.finish(ctx, j, now, outcome, critical)
}

func (d *Dispatcher) finish(ctx context.Context, j job, now time.Time, r result, critical bool) error {
	state := "failed"
	var sent, due, code any
	if r.code == "" {
		state = "sent"
		sent = now.UnixNano()
	} else {
		code = r.code
		if !r.permanent && (j.attempts < 5 || critical && j.unresolved) {
			state = "retry"
			delay := [...]time.Duration{1, 5, 15, 60}[min(j.attempts-1, 3)] * time.Minute
			due = now.Add(max(delay, r.wait)).UnixNano()
		}
	}
	_, err := d.db.ExecContext(ctx, `UPDATE notification_logs SET state=?,next_attempt_at=?,lease_until=NULL,
 sent_at=?,completed_at=?,last_error_code=? WHERE id=? AND state='leased' AND lease_until=?`,
		state, due, sent, sent, code, j.id, j.lease)
	return err
}
