//go:build !windows

package engine

import "net/netip"

// Linux interface names are lower case by convention.
const AdapterName = "pingo"

// Docker's networks take 172.17.0.0/16 and up, so the tunnel uses the benchmarking range
// (RFC 2544), which no LAN or container network should use.
var (
	tunPrefix4 = netip.MustParsePrefix("198.18.0.1/30")
	tunDNS4    = netip.MustParseAddr("198.18.0.2")
	tunBcast4  = netip.MustParseAddr("198.18.0.3")
)

// lanPrefixes stay off the tunnel. On Windows the LAN keeps working because its routes are
// more specific than the tunnel's; on Linux the tunnel's routing table is consulted before
// the main one, so without these the local network (printers, NAS, SSH, Docker) would
// disappear while connected.
var lanPrefixes = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("ff00::/8"),
}
