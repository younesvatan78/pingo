//go:build !windows

package killswitch

import (
	"errors"
	"net/netip"
)

// Options mirrors the Windows version; the kill switch exists only on Windows.
type Options struct {
	ServiceExe string
	TunnelV4   netip.Prefix
	TunnelV6   netip.Prefix
	AllowLAN   bool
	ExtraAllow []netip.Prefix
}

func Enabled() bool        { return false }
func Disable() error       { return nil }
func Enable(Options) error { return errors.New("the kill switch is only available on Windows") }
