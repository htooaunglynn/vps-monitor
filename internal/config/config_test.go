package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.toml")
	valid := "server_id = 'dev'\ndatabase_path = '" + filepath.Join(dir, "test.db") + "'\n"
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"defaults", valid, true},
		{"no path", "server_id = 'dev'", false},
		{"relative", "server_id = 'dev'\ndatabase_path = 'test.db'", false},
		{"missing alias", "database_path = '/tmp/example.db'", false},
		{"unknown", valid + "unexpected = 1", false},
		{"malformed", valid + "[", false},
		{"warning", valid + "disk_warning = 95", false},
		{"recovery", valid + "disk_recovery = -1", false},
		{"critical", valid + "disk_critical = 101", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(path)
			if (err == nil) != tc.ok {
				t.Fatalf("unexpected load result: %v", err)
			}
			if tc.ok && (cfg.ServerID != "dev" || cfg.DiskRecovery != 80 || cfg.DiskWarning != 85 || cfg.DiskCritical != 95) {
				t.Fatal("unexpected configuration")
			}
		})
	}
}
