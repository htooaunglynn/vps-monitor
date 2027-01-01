package ingest

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Doctor is read-only. systemd creates the runtime directory at service start.
func Doctor(c Config) error {
	s := c.Ingestion.System
	uid, _, err := credentials(s)
	if err != nil || int(uid) != os.Geteuid() {
		return errors.New("invalid ingestion peer or token file")
	}
	if _, _, err := destinations(c); err != nil {
		return err
	}
	if _, err := time.LoadLocation(c.Timezone); err != nil {
		return errors.New("report timezone unavailable")
	}
	for _, name := range []string{"env", "bash", "awk", "df", "sleep", "jq"} {
		if _, err := exec.LookPath(name); err != nil {
			return errors.New("missing collector dependency: " + name)
		}
	}
	owned := func(i os.FileInfo) bool { return i.Sys().(*syscall.Stat_t).Uid == uid }
	dir, err := os.Lstat(filepath.Dir(c.Database))
	if err != nil || !dir.IsDir() || !owned(dir) || dir.Mode().Perm() != 0700 {
		return errors.New("invalid state directory")
	}
	db, err := os.Lstat(c.Database)
	if !os.IsNotExist(err) && (err != nil || !db.Mode().IsRegular() || !owned(db) || db.Mode().Perm() != 0600 || db.Sys().(*syscall.Stat_t).Nlink != 1) {
		return errors.New("invalid database permissions")
	}
	dir, err = os.Lstat(filepath.Dir(s.Socket))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !dir.IsDir() || !owned(dir) || dir.Mode().Perm()&0727 != 0700 {
		return errors.New("invalid runtime directory")
	}
	sock, err := os.Lstat(s.Socket)
	if !os.IsNotExist(err) && (err != nil || sock.Mode()&os.ModeSocket == 0 || !owned(sock) || sock.Mode().Perm() != socketMode(s)) {
		return errors.New("invalid ingestion socket")
	}
	return nil
}
