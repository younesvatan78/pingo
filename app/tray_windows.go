//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ensureTray starts pingo-tray.exe (next to this exe) unless it is already running; the
// tray holds the session mutex Local\PingoTray for its lifetime.
func ensureTray() {
	name, _ := windows.UTF16PtrFromString(`Local\PingoTray`)
	if h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name); err == nil {
		windows.CloseHandle(h)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "pingo-tray.exe"))
	if cmd.Start() == nil {
		cmd.Process.Release()
	}
}
