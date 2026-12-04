//go:build windows

package main

import "golang.org/x/sys/windows"

// singleInstance holds a per-session mutex for the life of the process.
func singleInstance() bool {
	name, _ := windows.UTF16PtrFromString(`Local\PingoTray`)
	_, err := windows.CreateMutex(nil, false, name)
	return err != windows.ERROR_ALREADY_EXISTS
}
