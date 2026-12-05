//go:build !windows && !linux

package main

import (
	"context"
	"errors"
	"io"

	"pingo/internal/service"
)

// Non-Windows builds exist only so the code compiles and the API can be exercised in
// development; the tunnel runs only on Windows and Linux.

func isService() bool     { return false }
func runAsService() error { return errors.New("not supported on this OS") }
func install() error      { return errors.New("not supported on this OS") }
func uninstall() error    { return errors.New("not supported on this OS") }
func stop() error         { return errors.New("not supported on this OS") }
func runService(ctx context.Context, extra io.Writer) error {
	log, err := logger(extra)
	if err != nil {
		return err
	}
	s, err := service.New(dataDir(), log)
	if err != nil {
		return err
	}
	return s.Run(ctx)
}
