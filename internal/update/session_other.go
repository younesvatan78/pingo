//go:build !windows

package update

// RestoreUserApps: on Linux the package upgrade leaves the tray and window running.
func RestoreUserApps() {}
