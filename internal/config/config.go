package config

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BurntSushi/toml"
)

var alias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type Config struct {
	SocketPath          string  `toml:"socket_path"`
	SystemTokenFile     string  `toml:"system_token_file"`
	SystemUID           *uint32 `toml:"system_uid"`
	IncidentDestination string  `toml:"incident_destination"`
	ServerID            string  `toml:"server_id"`
	DatabasePath        string  `toml:"database_path"`
	DiskRecovery        int     `toml:"disk_recovery"`
	DiskWarning         int     `toml:"disk_warning"`
	DiskCritical        int     `toml:"disk_critical"`
}

func (c Config) validate() error {
	if !alias.MatchString(c.ServerID) {
		return errors.New("invalid server_id")
	}
	if !filepath.IsAbs(c.DatabasePath) || filepath.Clean(c.DatabasePath) != c.DatabasePath ||
		c.DatabasePath == "/" || strings.ContainsRune(c.DatabasePath, 0) {
		return errors.New("database_path must be an absolute file path")
	}
	if !(0 <= c.DiskRecovery && c.DiskRecovery < c.DiskWarning &&
		c.DiskWarning < c.DiskCritical && c.DiskCritical <= 100) {
		return errors.New("require 0 <= disk_recovery < disk_warning < disk_critical <= 100")
	}
	return nil
}

func Load(path string) (Config, error) {
	c := Config{DiskRecovery: 80, DiskWarning: 85, DiskCritical: 95, IncidentDestination: "incidents"}
	md, err := toml.DecodeFile(path, &c)
	if err != nil || len(md.Undecoded()) > 0 {
		return Config{}, errors.New("invalid configuration")
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

func (c Config) CheckIngestion() error {
	if !filepath.IsAbs(c.SocketPath) || !filepath.IsAbs(c.SystemTokenFile) || c.SystemUID == nil ||
		!alias.MatchString(c.IncidentDestination) {
		return errors.New("invalid ingestion configuration")
	}
	return nil
}
