//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// ensureTray starts paya-tray.exe (next to this exe) unless it is already running; the
// tray holds the session mutex Local\PayaTray for its lifetime.
func ensureTray() {
	name, _ := windows.UTF16PtrFromString(`Local\PayaTray`)
	if h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, name); err == nil {
		windows.CloseHandle(h)
		return
	}
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "paya-tray.exe"))
	if cmd.Start() == nil {
		cmd.Process.Release()
	}
}
