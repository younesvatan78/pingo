package update

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RestoreUserApps starts the tray again in the signed-in user's session after an update: the
// installer closed it to replace its file, and the service (LocalSystem) cannot simply start
// it, as it would land in the invisible service session.
func RestoreUserApps() {
	session := windows.WTSGetActiveConsoleSessionId()
	if session == 0xFFFFFFFF {
		return // nobody at the console
	}
	var user windows.Token
	if windows.WTSQueryUserToken(session, &user) != nil {
		return
	}
	defer user.Close()
	exe, err := os.Executable()
	if err != nil {
		return
	}
	tray := filepath.Join(filepath.Dir(exe), "pingo-tray.exe")
	cmdline, _ := windows.UTF16PtrFromString(`"` + tray + `"`)
	desktop, _ := windows.UTF16PtrFromString(`winsta0\default`)
	var env *uint16
	if windows.CreateEnvironmentBlock(&env, user, false) == nil {
		defer windows.DestroyEnvironmentBlock(env)
	}
	si := windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfo{})), Desktop: desktop}
	var pi windows.ProcessInformation
	if windows.CreateProcessAsUser(user, nil, cmdline, nil, nil, false,
		windows.CREATE_UNICODE_ENVIRONMENT, env, nil, &si, &pi) == nil {
		windows.CloseHandle(pi.Thread)
		windows.CloseHandle(pi.Process)
	}
}
