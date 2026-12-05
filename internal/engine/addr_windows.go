package engine

import "net/netip"

const AdapterName = "Pingo"

var (
	tunPrefix4 = netip.MustParsePrefix("172.18.0.1/30")
	tunDNS4    = netip.MustParseAddr("172.18.0.2")
	tunBcast4  = netip.MustParseAddr("172.18.0.3")
)

// lanPrefixes: none needed on Windows, where LAN routes outrank the tunnel's.
var lanPrefixes []netip.Prefix
