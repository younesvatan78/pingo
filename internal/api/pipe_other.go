//go:build !windows

package api

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"time"
)

// systemSocket is where the service (running as root under systemd) listens.
const systemSocket = "/run/pingo.sock"

// SocketPath is the Unix socket used instead of the Windows named pipe: the system socket,
// or a temporary one for a service run by a normal user during development.
var SocketPath = defaultSocket()

func defaultSocket() string {
	if os.Geteuid() == 0 {
		return systemSocket
	}
	if _, err := os.Stat(systemSocket); err == nil {
		return systemSocket
	}
	return filepath.Join(os.TempDir(), "pingo.sock")
}

// Listen opens the service's socket. Like the pipe on Windows, every local user may use
// it: anyone signed in to the computer can connect, disconnect and change servers.
func Listen() (net.Listener, error) {
	os.Remove(SocketPath)
	l, err := net.Listen("unix", SocketPath)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(SocketPath, 0o666); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Dial connects to the service.
func Dial(ctx context.Context) (net.Conn, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	var d net.Dialer
	return d.DialContext(ctx, "unix", SocketPath)
}
