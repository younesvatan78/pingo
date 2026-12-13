//go:build !windows && !linux

package procinfo

import "net/netip"

func findPID(string, netip.AddrPort) (uint32, bool) { return 0, false }

func describe(uint32) App { return Unknown }
