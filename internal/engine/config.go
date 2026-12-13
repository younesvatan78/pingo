package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf/serial"

	"pingo/internal/profile"
)

const defaultDoH = "https://8.8.8.8/dns-query"

// pinServer resolves the profile's server to IPs before the tunnel exists, so xray never
// has to resolve its own server through itself, and returns a copy that dials the IP.
// Names that the server address used to imply (TLS SNI, the HTTP Host of ws/xhttp) are made
// explicit first, or swapping in the IP would break CDN-fronted servers.
func pinServer(ctx context.Context, p *profile.Profile) (*profile.Profile, []netip.Addr, error) {
	cp := *p
	if ip, err := netip.ParseAddr(cp.Address); err == nil {
		return &cp, []netip.Addr{ip.Unmap()}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	addrs, err := lookupServer(ctx, cp.Address)
	if err != nil || len(addrs) == 0 {
		return nil, nil, fmt.Errorf("cannot resolve server %s: %v", cp.Address, err)
	}
	// Prefer IPv4: the tunnel's own server connection should not depend on IPv6 working.
	ips := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if a.Unmap().Is4() {
			ips = append(ips, a.Unmap())
		}
	}
	for _, a := range addrs {
		if !a.Unmap().Is4() {
			ips = append(ips, a)
		}
	}
	if cp.SNI == "" && (cp.Security == "tls" || cp.Protocol == "hysteria2") {
		cp.SNI = cp.Address
	}
	if cp.Host == "" && (cp.Network == "ws" || cp.Network == "httpupgrade" || cp.Network == "xhttp" ||
		(cp.Network == "tcp" && cp.HeaderType == "http")) {
		cp.Host = cp.Address
	}
	cp.Address = ips[0].String()
	return &cp, ips, nil
}

// Routing modes.
const (
	ModeGlobal     = "global"      // everything through the proxy
	ModeBypassIran = "bypass-iran" // Iranian sites and IPs go direct
)

// DefaultDomesticDNS answers names of Iranian sites in Bypass Iran mode. .ir nameservers
// refuse many foreign resolvers, and a domestic answer points at the domestic CDN node.
var DefaultDomesticDNS = []string{"217.218.155.155", "78.157.42.100"}

// buildConfig is the full xray config for one session: the proxy outbound (bound to the
// physical interface so its own traffic bypasses the tunnel) and the DNS module that answers
// every port-53 query arriving through the tunnel. In Bypass Iran mode a direct outbound
// (also bound to the physical interface) takes Iranian domains and IPs, using the
// geosite/geoip files from the asset directory.
func buildConfig(p *profile.Profile, o Options, iface string, ipv4Only bool) ([]byte, error) {
	ob, err := p.Outbound(profile.OutboundOptions{Tag: "proxy", Mux: o.Mux})
	if err != nil {
		return nil, err
	}
	bindInterface(ob, iface)

	strategy := "UseIP"
	if ipv4Only {
		strategy = "UseIPv4"
	}
	doh := o.DoH
	if doh == "" {
		doh = defaultDoH
	}
	outbounds := []any{
		ob, // first outbound: the default route
		// A/AAAA come from xray's DNS module (cached; DoH over one long-lived proxied
		// connection). Other query types are forwarded through the proxy, never rejected:
		// a rejection makes Windows retry the query on another adapter, i.e. a leak.
		map[string]any{"tag": "dns-out", "protocol": "dns",
			"settings":      map[string]any{"nonIPQuery": "skip", "address": "8.8.8.8", "port": 53},
			"proxySettings": map[string]any{"tag": "proxy"}},
	}
	servers := []any{doh}
	rules := []any{}

	if o.Mode == ModeBypassIran {
		direct := map[string]any{"tag": "direct", "protocol": "freedom"}
		bindInterface(direct, iface)
		outbounds = append(outbounds, direct)
		domestic := o.DomesticDNS
		if len(domestic) == 0 {
			domestic = DefaultDomesticDNS
		}
		for _, d := range domestic {
			servers = append(servers, map[string]any{"address": d, "port": 53,
				"domains": []string{"geosite:ir"}, "skipFallback": true})
		}
		// The DNS module's own queries: domestic servers direct, the rest proxied.
		rules = append(rules,
			map[string]any{"inboundTag": []string{"dns-module"}, "ip": domestic, "outboundTag": "direct"},
			map[string]any{"inboundTag": []string{"dns-module"}, "outboundTag": "proxy"})
	}
	rules = append(rules, map[string]any{"port": "53", "outboundTag": "dns-out"})
	if o.Mode == ModeBypassIran {
		rules = append(rules,
			map[string]any{"domain": []string{"geosite:ir"}, "outboundTag": "direct"},
			map[string]any{"ip": []string{"geoip:ir", "geoip:private"}, "outboundTag": "direct"})
	}

	cfg := map[string]any{
		"log":       map[string]any{"loglevel": "warning"},
		"outbounds": outbounds,
		"dns":       map[string]any{"servers": servers, "queryStrategy": strategy, "tag": "dns-module"},
		"routing":   map[string]any{"domainStrategy": "AsIs", "rules": rules},
		// Byte counters on the outbounds: the proxy one is what the VPN server counts
		// (see flows.go).
		"stats":  map[string]any{},
		"policy": map[string]any{"system": map[string]any{"statsOutboundUplink": true, "statsOutboundDownlink": true}},
	}
	return json.Marshal(cfg)
}

// bindInterface makes an outbound's sockets leave through the physical interface
// (IP_UNICAST_IF), so they never loop back into the tunnel.
func bindInterface(ob map[string]any, iface string) {
	ss, _ := ob["streamSettings"].(map[string]any)
	if ss == nil {
		ss = map[string]any{}
		ob["streamSettings"] = ss
	}
	so, _ := ss["sockopt"].(map[string]any)
	if so == nil {
		so = map[string]any{}
		ss["sockopt"] = so
	}
	so["interface"] = iface
}

func startXray(cfg []byte) (*core.Instance, error) {
	xcfg, err := serial.LoadJSONConfig(bytes.NewReader(cfg))
	if err != nil {
		return nil, fmt.Errorf("xray config: %w", err)
	}
	x, err := core.New(xcfg)
	if err != nil {
		return nil, fmt.Errorf("xray: %w", err)
	}
	if err := x.Start(); err != nil {
		x.Close()
		return nil, fmt.Errorf("xray start: %w", err)
	}
	return x, nil
}

// probe makes a real HTTP request through the proxy and reports whether an answer came back
// and how long it took. A dial alone proves nothing: VLESS and Shadowsocks connect lazily.
func probe(ctx context.Context, x *core.Instance, ip string) (bool, time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	start := time.Now()
	c, err := core.Dial(ctx, x, xnet.TCPDestination(xnet.ParseAddress(ip), 80))
	if err != nil {
		return false, 0
	}
	defer c.Close()
	go func() { <-ctx.Done(); c.Close() }()
	host := ip
	if net.ParseIP(ip).To4() == nil {
		host = "[" + ip + "]"
	}
	if _, err := io.WriteString(c, "HEAD / HTTP/1.1\r\nHost: "+host+"\r\nConnection: close\r\n\r\n"); err != nil {
		return false, 0
	}
	b := make([]byte, 5)
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "HTTP/" {
		return false, 0
	}
	return true, time.Since(start)
}

// startXrayNoStart builds an instance without starting it (tests: validates the config).
func startXrayNoStart(cfg []byte) (*core.Instance, error) {
	xcfg, err := serial.LoadJSONConfig(bytes.NewReader(cfg))
	if err != nil {
		return nil, fmt.Errorf("xray config: %w", err)
	}
	return core.New(xcfg)
}
