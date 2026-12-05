//go:build linux

package killswitch

import (
	"net/netip"
	"strings"
	"testing"
)

func TestScript(t *testing.T) {
	s := script(Options{
		Interface:  "pingo",
		TunnelV4:   netip.MustParsePrefix("198.18.0.1/30"),
		TunnelV6:   netip.MustParsePrefix("fdfe:dcba:9876::1/126"),
		AllowLAN:   true,
		ExtraAllow: []netip.Prefix{netip.MustParsePrefix("203.0.113.7/32")},
	}, `socket cgroupv2 level 2 "system.slice/pingo.service"`)
	for _, want := range []string{
		"add table inet pingo_killswitch\ndelete table inet pingo_killswitch\n",
		"type filter hook output priority filter - 10; policy accept;",
		`oifname "pingo" accept`,
		"ip saddr 198.18.0.0/30 accept",
		"ip6 saddr fdfe:dcba:9876::/126 accept",
		`socket cgroupv2 level 2 "system.slice/pingo.service" accept`,
		"ip daddr 203.0.113.7/32 accept",
		"\t\treject\n\t}\n}\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if s := script(Options{}, "meta skuid 0"); strings.Contains(s, "10.0.0.0/8") {
		t.Error("LAN allowed without AllowLAN")
	}
}
