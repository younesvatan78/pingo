package engine

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"
)

// TunnelPrefixes are the tunnel adapter's own networks (for the kill switch).
func TunnelPrefixes() (v4, v6 netip.Prefix) { return tunPrefix4.Masked(), tunPrefix6.Masked() }

var (
	lastGoodMu sync.Mutex
	lastGood   = map[string][]netip.Addr{} // server name -> addresses from the last good lookup
)

// lookupServer resolves a VPN server name. It tries Windows' resolver first (same answers
// as every other app), then asks DNS servers directly from this process: while the kill
// switch blocks, Windows' own DNS client cannot get out, but this process can. As a last
// resort it reuses the answer from the previous successful lookup.
func lookupServer(ctx context.Context, host string) ([]netip.Addr, error) {
	sctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	addrs, err := net.DefaultResolver.LookupNetIP(sctx, "ip", host)
	cancel()
	if err == nil && len(addrs) > 0 {
		remember(host, addrs)
		return addrs, nil
	}
	firstErr := err
	for _, server := range fallbackDNSServers() {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "udp", net.JoinHostPort(server, "53"))
		}}
		fctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		addrs, err = r.LookupNetIP(fctx, "ip", host)
		cancel()
		if err == nil && len(addrs) > 0 {
			remember(host, addrs)
			return addrs, nil
		}
	}
	lastGoodMu.Lock()
	cached := lastGood[host]
	lastGoodMu.Unlock()
	if len(cached) > 0 {
		return cached, nil
	}
	if firstErr == nil {
		firstErr = errors.New("no addresses")
	}
	return nil, firstErr
}

func remember(host string, addrs []netip.Addr) {
	lastGoodMu.Lock()
	lastGood[host] = addrs
	lastGoodMu.Unlock()
}

// fallbackDNSServers: the DNS servers of the physical network adapters (what Windows would
// have asked), then public resolvers.
func fallbackDNSServers() []string {
	servers := adapterDNSServers()
	return append(servers, "1.1.1.1", "8.8.8.8")
}
