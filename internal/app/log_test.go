package app

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"
)

func TestMigrationLog(t *testing.T) {
	for code, level := range map[string]string{"": "INFO", "invalid_config": "ERROR"} {
		var out bytes.Buffer
		logMigration(logger(&out), time.Now(), code)
		var record struct {
			Source, Event, Level string
			Duration             *int64
			Code                 string `json:"error_code"`
		}
		if err := json.Unmarshal(out.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if record.Source != "vps-monitor" || record.Event != "db_migrate" ||
			record.Level != level || record.Duration == nil || record.Code != code {
			t.Fatal("unexpected log fields")
		}
	}
}
