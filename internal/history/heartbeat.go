package history

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const interval = 5 * time.Minute

var (
	noSample     = errors.New("heartbeat withheld: no committed current host sample")
	channelError = errors.New("heartbeat withheld: check private channel and receiver configuration")
	sendError    = errors.New("heartbeat acceptance unconfirmed")
)

// Heartbeat is a local timer command. Each receiver has its own private
// directory, so an outage drill cannot consume a production check-in.
func Heartbeat(ctx context.Context, args []string) error {
	if len(args) != 3 {
		return errors.New("usage: heartbeat HISTORY_DIR SERVER_ID CHANNEL_DIR")
	}
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true}
	return heartbeat(ctx, args[0], args[1], args[2], time.Now, transport)
}

func heartbeat(ctx context.Context, dir, server, channel string, now func() time.Time, transport http.RoundTripper) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	dir, err := filepath.Abs(dir)
	if err != nil || !private(dir) || server == "" {
		return invalid
	}
	if !private(channel) {
		return channelError
	}
	slot := now().UTC().Truncate(interval).Unix()
	db, err := open(filepath.Join(dir, mainFile), "ro")
	if err != nil {
		return invalid
	}
	defer db.Close()
	var fresh bool
	// This independent connection sees committed rows only. Never infer
	// freshness from a timer tick, a backup, or a prior successful check-in.
	err = db.QueryRowContext(ctx, `SELECT (SELECT user_version FROM pragma_user_version)=1
 AND EXISTS(SELECT 1 FROM settings WHERE id=1 AND marker='vps-monitor-v1')
 AND EXISTS(SELECT 1 FROM metric_snapshots
 WHERE slot_utc=? AND server_id=? AND source='system' AND mount='/')`, slot, server).Scan(&fresh)
	if err != nil {
		return invalid
	}
	if !fresh {
		return noSample
	}
	endpoint, err := receiverURL(channel)
	if err != nil {
		return channelError
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, nil)
	if err != nil {
		return channelError
	}
	req.Header.Set("User-Agent", "")
	ok, err := claim(channel, slot)
	if err != nil {
		return channelError
	}
	if !ok {
		return nil
	}
	if now().UTC().Truncate(interval).Unix() != slot {
		return noSample
	}
	client := http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return sendError
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return sendError
	}
	return nil
}

func receiverURL(channel string) (string, error) {
	f, err := os.OpenFile(filepath.Join(channel, "receiver.url"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", channelError
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0177 != 0 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		return "", channelError
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return "", channelError
	}
	endpoint := strings.TrimSpace(string(data))
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return "", channelError
	}
	return endpoint, nil
}

// Persist an attempt before network I/O. A crash or timeout can lose a
// check-in, but replaying an old sample must never hide an outage.
func claim(channel string, slot int64) (bool, error) {
	d, err := os.Open(channel)
	if err != nil {
		return false, err
	}
	defer d.Close()
	if err = syscall.Flock(int(d.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false, err
	}
	path := filepath.Join(channel, "last-attempt")
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err == nil {
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 32))
		if err != nil {
			return false, err
		}
		last, err := strconv.ParseInt(string(b), 10, 64)
		if err != nil || last >= slot {
			return false, err
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	tmp, err := os.CreateTemp(channel, ".attempt-")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(strconv.FormatInt(slot, 10))
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return false, err
	}
	if err = os.Rename(tmp.Name(), path); err != nil {
		return false, err
	}
	return true, d.Sync()
}
