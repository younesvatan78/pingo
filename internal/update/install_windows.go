package update

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Kind: on Windows Pingo always comes from its installer.
func Kind() string { return KindWindows }

// Install runs the downloaded installer silently, detached from the service: the installer
// stops the service (leaving the marker that makes it reconnect), replaces the files and
// starts it again; the new service then starts the tray in the user's session
// (RestoreUserApps).
func Install(path string) error {
	cmd := exec.Command(path, "/S", "/updater")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS | windows.CREATE_BREAKAWAY_FROM_JOB,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
