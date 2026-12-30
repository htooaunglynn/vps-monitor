package config

import (
	"path/filepath"
	"testing"
)

func TestValidate(t *testing.T) {
	valid := Config{ServerID: "dev", DatabasePath: filepath.Join(t.TempDir(), "test.db"),
		DiskRecovery: 80, DiskWarning: 85, DiskCritical: 95}
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*Config){
		"alias":    func(c *Config) { c.ServerID = "" },
		"path":     func(c *Config) { c.DatabasePath = "relative.db" },
		"recovery": func(c *Config) { c.DiskRecovery = -1 },
		"order":    func(c *Config) { c.DiskWarning = c.DiskCritical },
		"critical": func(c *Config) { c.DiskCritical = 101 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			change(&cfg)
			if cfg.validate() == nil {
				t.Fatal("invalid configuration accepted")
			}
		})
	}
}
