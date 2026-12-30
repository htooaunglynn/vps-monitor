package notifications

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"
)

// RunMock owns an isolated loopback receiver. No webhook or proxy is configured.
func RunMock(ctx context.Context, db *sql.DB, server string) error {
	mock := mockServer()
	defer mock.Close()
	return New(db, mock.URL).run(ctx, server)
}

func mockServer() *httptest.Server {
	mock := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text   string
			Blocks []json.RawMessage
		}
		if r.Method != "POST" || (r.URL.Path != "/"+Incidents && r.URL.Path != "/"+Daily) ||
			json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&payload) != nil || payload.Text == "" || len(payload.Blocks) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, "ok")
	}))
	mock.Config.ReadTimeout = 5 * time.Second
	mock.Config.WriteTimeout = 5 * time.Second
	mock.Start()
	return mock
}

func (d *Dispatcher) run(ctx context.Context, server string) error {
	loc, err := time.LoadLocation("Asia/Yangon")
	if err != nil {
		return err
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	var queued string
	for ctx.Err() == nil {
		now := time.Now().In(loc)
		if date := now.Format("2006-01-02"); now.Hour() >= 8 && date != queued {
			if err := d.QueueDaily(ctx, server, now); err != nil {
				return err
			}
			queued = date
		}
		for range 10 {
			processed, err := d.DispatchOne(ctx, time.Now())
			if err != nil {
				return err
			}
			if !processed {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}
