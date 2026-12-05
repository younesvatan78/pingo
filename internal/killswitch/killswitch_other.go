//go:build !windows && !linux

package killswitch

import (
	"errors"
	"net/netip"
)

// Options mirrors the Windows and Linux versions; there is no kill switch elsewhere yet.
type Options struct {
	ServiceExe string
	Interface  string
	TunnelV4   netip.Prefix
	TunnelV6   netip.Prefix
	AllowLAN   bool
	ExtraAllow []netip.Prefix
}

func Enabled() bool        { return false }
func Disable() error       { return nil }
func Enable(Options) error { return errors.New("the kill switch is not available on this system") }
