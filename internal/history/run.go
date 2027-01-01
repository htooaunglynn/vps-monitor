package history

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

var usage = errors.New("usage: db init DIR AGE_PUBLIC_RECIPIENT | db enroll DIR AGE_PUBLIC_RECIPIENT | db backup DIR DEST | db verify DIR | db prune DIR")

func Run(ctx context.Context, args []string, now time.Time) error {
	if len(args) < 2 {
		return usage
	}
	switch args[0] {
	case "init", "enroll", "backup":
		if len(args) != 3 {
			return usage
		}
	case "verify", "prune":
		if len(args) != 2 {
			return usage
		}
	default:
		return usage
	}
	dir, err := filepath.Abs(args[1])
	if err != nil || !private(dir) {
		return invalid
	}
	lock, err := os.Open(dir)
	if err != nil {
		return invalid
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("history job busy")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	now = now.UTC()
	if args[0] == "init" {
		if initStore(ctx, dir, args[2]) != nil {
			return invalid
		}
		return nil
	}
	db, err := open(filepath.Join(dir, mainFile), "rw")
	if err != nil {
		return invalid
	}
	defer db.Close()
	c, err := configuration(ctx, db)
	if err == nil && args[0] == "enroll" {
		return enroll(ctx, dir, db, c, args[2])
	}
	if err == nil {
		var actual config
		actual, err = inventory(dir, c.key)
		if actual != c {
			err = invalid
		}
	}
	if args[0] == "backup" {
		if err == nil {
			err = backup(ctx, dir, args[2], c, now)
		}
		logctx, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		if record(logctx, db, now, err == nil) != nil {
			return errors.New("critical: could not record backup status")
		}
		if err != nil {
			return errors.New("critical: backup failed, check snapshot, recipient and destination")
		}
		return nil
	}
	if err != nil {
		return invalid
	}
	if args[0] == "prune" {
		if prune(ctx, dir, db, c, now) != nil {
			return errors.New("prune failed, check today's verified backup and history")
		}
		return nil
	}
	for _, name := range c.files() {
		if checkFile(ctx, filepath.Join(dir, name), c) != nil {
			return invalid
		}
	}
	return nil
}
