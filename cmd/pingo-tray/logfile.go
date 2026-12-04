package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
)

// A windowed process has no console: send systray errors and Go crash reports to
// %LOCALAPPDATA%\Pingo\tray.log instead of nowhere.
func init() {
	base, err := os.UserCacheDir() // %LOCALAPPDATA% on Windows
	if err != nil {
		return
	}
	dir := filepath.Join(base, "Pingo")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	path := filepath.Join(dir, "tray.log")
	if st, err := os.Stat(path); err == nil && st.Size() > 1<<20 {
		os.Remove(path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	log.SetOutput(f)
	debug.SetCrashOutput(f, debug.CrashOptions{})
}
