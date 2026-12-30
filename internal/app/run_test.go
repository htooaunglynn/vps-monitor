package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vps-monitor/internal/database"
)

type readyLog struct{ ready chan struct{} }

func (l readyLog) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte("ingestion ready")) {
		close(l.ready)
	}
	return len(b), nil
}

func TestLocalCommands(t *testing.T) {
	dir := t.TempDir()
	cfg, db, sock, token := filepath.Join(dir, "config.toml"), filepath.Join(dir, "data.db"), filepath.Join(dir, "s"), filepath.Join(dir, "system.token")
	config := fmt.Sprintf("server_id='dev'\ndatabase_path=%q\nsocket_path=%q\nsystem_token_file=%q\nsystem_uid=%d\n", db, sock, token, os.Getuid())
	if err := os.WriteFile(cfg, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(token, []byte(strings.Repeat("t", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	args := func(command string) []string { return []string{command, "-config", cfg} }
	var out bytes.Buffer
	if Run(t.Context(), args("status"), &out, io.Discard) == 0 {
		t.Fatal("status created database")
	}
	if _, err := os.Stat(db); !os.IsNotExist(err) {
		t.Fatal("unexpected database")
	}
	if Run(t.Context(), []string{"db", "migrate", "-config", cfg}, &out, io.Discard) != 0 {
		t.Fatal("migration failed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	log := readyLog{make(chan struct{})}
	done := make(chan int, 1)
	go func() { done <- Run(ctx, args("serve"), io.Discard, log) }()
	select {
	case <-log.ready:
	case <-ctx.Done():
		t.Fatal("listener timed out")
	case <-done:
		t.Fatal("listener failed")
	}
	payload := fmt.Sprintf(`{"schema_version":1,"server_id":"dev","source":"system","observed_at":%q,"cpu_percent":0,"mount":"/","memory_total_bytes":8,"memory_available_bytes":3,"disk_used_bytes":96,"disk_available_bytes":4}`, time.Now().UTC().Format(time.RFC3339))
	for i := 0; i < 2; i++ {
		cmd := exec.CommandContext(ctx, "bash", "../../collectors/lib/transport.sh", sock, token)
		cmd.Stdin = strings.NewReader(payload)
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	if <-done != 0 {
		t.Fatal("shutdown failed")
	}
	if Run(t.Context(), args("cleanup"), io.Discard, io.Discard) != 0 {
		t.Fatal("cleanup failed")
	}
	if Run(t.Context(), args("status"), &out, io.Discard) != 0 {
		t.Fatal("status failed")
	}
	var st database.Status
	if json.Unmarshal(out.Bytes(), &st) != nil || st.Pending != 1 || len(st.Active) != 1 || st.Active[0].Peak != "critical" || st.System != "fresh" || st.DiskPercent == nil || *st.DiskPercent != 96 || st.MemoryPercent == nil || *st.MemoryPercent != 62.5 {
		t.Fatal("unexpected persisted status")
	}
}

func TestRejectExposedToken(t *testing.T) {
	file := filepath.Join(t.TempDir(), "test.token")
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(file, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readToken(file); err == nil {
		t.Fatal("accepted world-readable credential")
	}
}
