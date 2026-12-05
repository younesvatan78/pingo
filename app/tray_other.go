//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
)

// ensureTray starts pingo-tray (next to this program) unless it is already running; the
// tray holds a lock on pingo-tray.lock in the user's runtime folder for its lifetime.
func ensureTray() {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "pingo-"+strconv.Itoa(os.Getuid()))
	}
	if f, err := os.Open(filepath.Join(dir, "pingo-tray.lock")); err == nil {
		busy := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
		f.Close()
		if busy {
			return
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "pingo-tray"))
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // outlive the window
	if cmd.Start() == nil {
		cmd.Process.Release()
	}
}
