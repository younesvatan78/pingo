//go:build !windows

package api

import (
	"context"
	"net"
	"os"
	"path/filepath"
)

// SocketPath is used instead of the named pipe on non-Windows systems (development/tests).
var SocketPath = filepath.Join(os.TempDir(), "pingo.sock")

func Listen() (net.Listener, error) {
	os.Remove(SocketPath)
	return net.Listen("unix", SocketPath)
}

func Dial(ctx context.Context) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", SocketPath)
}
