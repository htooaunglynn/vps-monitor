package history

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Trends struct {
	Swap      *int64
	Interface string
	RX, TX    int64
}

func (t Trends) save(ctx context.Context, tx *sql.Tx, m Sample, slot int64) error {
	if t.Swap == nil && t.Interface == "" {
		return nil
	}
	var rx, txCount, rxRate, txRate any
	if t.Interface != "" {
		rx, txCount = t.RX, t.TX
		var prevRX, prevTX int64
		var stamp string
		err := tx.QueryRowContext(ctx, `SELECT observed_at,rx_bytes,tx_bytes FROM metric_snapshots
 WHERE server_id=? AND source='system' AND mount='/' AND slot_utc=? AND interface=?`, m.Server, slot-300, t.Interface).Scan(&stamp, &prevRX, &prevTX)
		if err == nil {
			prev, err := time.Parse(time.RFC3339Nano, stamp)
			seconds := m.Observed.Sub(prev).Seconds()
			if err == nil && seconds > 0 && t.RX >= prevRX && t.TX >= prevTX {
				rxRate = float64(t.RX-prevRX) / seconds
				txRate = float64(t.TX-prevTX) / seconds
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE metric_snapshots SET swap_used=?,interface=?,rx_bytes=?,tx_bytes=?,rx_rate=?,tx_rate=?
 WHERE server_id=? AND source='system' AND mount='/' AND slot_utc=?`, t.Swap, t.Interface, rx, txCount, rxRate, txRate, m.Server, slot)
	return err
}
