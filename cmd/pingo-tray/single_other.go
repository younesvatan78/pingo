//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
)

// trayLock is a per-user lock file; the tray holds it (flock) for its lifetime.
func trayLock() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "pingo-"+strconv.Itoa(os.Getuid()))
		os.MkdirAll(dir, 0o700)
	}
	return filepath.Join(dir, "pingo-tray.lock")
}

var lockFile *os.File // kept open (and locked) until the process exits

func singleInstance() bool {
	f, err := os.OpenFile(trayLock(), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true // no lock possible: run anyway
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return false
	}
	lockFile = f
	return true
}
