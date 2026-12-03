//go:build windows

package api

import (
	"context"
	"net"
	"time"

	"github.com/Microsoft/go-winio"
)

// pipeSDDL: full access for SYSTEM and Administrators, read/write for interactively
// logged-on users (the person at the PC). Network logons and services get nothing.
const pipeSDDL = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;IU)"

// Listen opens the service's named pipe.
func Listen() (net.Listener, error) {
	return winio.ListenPipe(PipeName, &winio.PipeConfig{
		SecurityDescriptor: pipeSDDL,
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
}

// Dial connects to the service.
func Dial(ctx context.Context) (net.Conn, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
	}
	return winio.DialPipeContext(ctx, PipeName)
}
