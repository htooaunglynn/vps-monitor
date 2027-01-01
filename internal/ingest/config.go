// Package ingest accepts system measurements on a dedicated Unix socket.
package ingest

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"

	"github.com/pelletier/go-toml/v2"

	"vps-monitor/internal/history"
)

type Config struct {
	Interface string    `toml:"network_interface"`
	Users     Selection `toml:"users"`
	Server    string    `toml:"server_id"`
	Timezone  string    `toml:"timezone"`
	Database  string    `toml:"database"`
	RawDays   int       `toml:"raw_retention_days"`
	SentDays  int       `toml:"completed_delivery_retention_days"`
	Ingestion struct {
		System System `toml:"system"`
	} `toml:"ingestion"`
	Web struct {
		Origin string `toml:"origin"`
		RPID   string `toml:"rp_id"`
	} `toml:"web"`
	Disk history.DiskPolicy `toml:"disk"`

	Report struct {
		Time        string `toml:"daily_local_time"`
		Environment string `toml:"environment"`
	} `toml:"report"`
	Slack struct {
		Enabled  bool   `toml:"enabled"`
		Daily    string `toml:"daily_webhook_file"`
		Incident string `toml:"incident_webhook_file"`
		Timeout  int    `toml:"timeout_seconds"`
		Retry    []int  `toml:"retry_minutes"`
	} `toml:"slack"`
}

type System struct {
	Socket    string `toml:"socket"`
	Mode      string `toml:"socket_mode"`
	Peer      string `toml:"peer_user"`
	TokenFile string `toml:"token_file"`
	Slot      int    `toml:"slot_seconds"`
	Body      int64  `toml:"max_body_bytes"`
	Age       int    `toml:"max_age_seconds"`
	Future    int    `toml:"max_future_seconds"`
	Stale     int    `toml:"stale_after_seconds"`
}

var badConfig = errors.New("invalid system configuration")
var alias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,47}$`)

func trustedOwner(info os.FileInfo) bool {
	uid := info.Sys().(*syscall.Stat_t).Uid
	return uid == 0 || int(uid) == os.Geteuid()
}

func readFile(path string, limit int64, secret bool) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, badConfig
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return nil, badConfig
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !trustedOwner(info) {
		return nil, badConfig
	}
	if secret && (info.Mode().Perm()&0137 != 0 || stat.Nlink != 1) {
		return nil, badConfig
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, badConfig
	}
	return b, nil
}

func Load(path string) (Config, error) {
	var c Config
	c.Disk.Recovery = -1
	b, err := readFile(path, 64<<10, false)
	if err != nil || toml.NewDecoder(bytes.NewReader(b)).DisallowUnknownFields().Decode(&c) != nil {
		return Config{}, badConfig
	}
	s := c.Ingestion.System
	if c.Interface != "" && (!alias.MatchString(c.Interface) || len(c.Interface) > 15) {
		return Config{}, badConfig
	}
	if !alias.MatchString(c.Server) || c.Timezone != "Asia/Yangon" || !c.Disk.Valid() ||
		c.RawDays != 30 || c.SentDays != 90 || s.Slot != 300 || s.Age != 900 || s.Future != 60 || s.Stale != 900 ||
		s.Body < 1 || s.Body > 16384 || s.Mode != "0660" && s.Mode != "0600" || !alias.MatchString(s.Peer) ||
		c.Report.Time != "" && c.Report.Time != "08:00" {
		return Config{}, badConfig
	}
	paths := map[string]bool{}
	for _, p := range []string{c.Database, s.Socket, s.TokenFile} {
		if !filepath.IsAbs(p) || p == "/" || filepath.Clean(p) != p || paths[p] {
			return Config{}, badConfig
		}
		paths[p] = true
	}
	if c.Report.Environment == "" {
		c.Report.Environment = c.Server
	}
	if !alias.MatchString(c.Report.Environment) {
		return Config{}, badConfig
	}
	if c.Slack.Enabled {
		if c.Report.Time != "08:00" || c.Slack.Timeout < 1 || c.Slack.Timeout > 30 || len(c.Slack.Retry) != history.MaxAttempts-1 {
			return Config{}, badConfig
		}
		for _, p := range []string{c.Slack.Daily, c.Slack.Incident} {
			if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" || paths[p] {
				return Config{}, badConfig
			}
			paths[p] = true
		}
		for i, m := range c.Slack.Retry {
			if m < 1 || m > 1440 || i > 0 && m < c.Slack.Retry[i-1] {
				return Config{}, badConfig
			}
		}
	}
	return c, nil
}
