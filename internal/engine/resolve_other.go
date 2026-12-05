//go:build !windows

package engine

import (
	"bufio"
	"net/netip"
	"os"
	"strings"
)

// adapterDNSServers lists the computer's own IPv4 DNS servers. With systemd-resolved,
// /etc/resolv.conf names only its local stub (127.0.0.53), so the real servers are read
// from resolved's own file first.
func adapterDNSServers() []string {
	var out []string
	seen := map[string]bool{}
	for _, path := range []string{"/run/systemd/resolve/resolv.conf", "/etc/resolv.conf"} {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) < 2 || fields[0] != "nameserver" {
				continue
			}
			ip, err := netip.ParseAddr(fields[1])
			if err != nil || !ip.Is4() || ip.IsLoopback() || tunPrefix4.Contains(ip) {
				continue
			}
			if s := ip.String(); !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
		f.Close()
		if len(out) > 0 {
			break
		}
	}
	return out
}
