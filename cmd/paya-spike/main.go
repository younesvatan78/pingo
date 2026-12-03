// paya-spike is the milestone-1 throwaway: xray-core in-process + sing-tun full tunnel.
// It answers: does the whole system route through xray on Windows, without DNS/IPv6
// leaks or routing loops, and what does it cost in RAM/CPU?
//
// Usage (elevated): paya-spike.exe -config proxy.json -duration 5m
// The config is a normal xray JSON config; the first outbound is the proxy.
// The process always exits after -duration, and Windows removes the WFP filters and the
// Wintun adapter when it exits, so a stuck test can't leave the PC offline.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	_ "net/http/pprof"
	"net/netip"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	"github.com/sagernet/sing/common/control"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/xtls/xray-core/core"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/infra/conf/serial"
	_ "github.com/xtls/xray-core/main/distro/all"
)

var (
	tunPrefix4 = netip.MustParsePrefix("172.18.0.1/30")
	tunPrefix6 = netip.MustParsePrefix("fdfe:dcba:9876::1/126")
	tunDNS4    = netip.MustParseAddr("172.18.0.2")
)

func main() {
	cfgPath := flag.String("config", "proxy.json", "xray JSON config; first outbound = proxy")
	duration := flag.Duration("duration", 5*time.Minute, "auto-stop after this long (safety)")
	stackName := flag.String("stack", "system", "sing-tun stack: system | gvisor | mixed")
	dnsUp := flag.String("dns", "1.1.1.1:53", "upstream DNS, reached through the proxy")
	pprofAddr := flag.String("pprof", "127.0.0.1:6060", "pprof listen address (empty = off)")
	ipv4Only := flag.Bool("ipv4only", false, "DNS answers IPv4 only (one public IP per session)")
	blockQUIC := flag.Bool("blockquic", false, "reject UDP/443 so browsers use TCP instead of QUIC")
	memLimit := flag.Int64("memlimit", 64, "Go soft memory limit in MiB (0 = off)")
	flag.Parse()
	log.SetFlags(log.Ltime | log.Lmicroseconds)

	if *pprofAddr != "" {
		go func() { log.Print(http.ListenAndServe(*pprofAddr, nil)) }()
	}
	if *memLimit > 0 {
		debug.SetMemoryLimit(*memLimit << 20)
	}
	dnsUpstream := M.ParseSocksaddr(*dnsUp)
	if !dnsUpstream.IsIP() {
		log.Fatalf("-dns must be ip:port")
	}

	// Interface tracking: needed to bind xray's outgoing sockets to the real NIC.
	slog := stdLogger{}
	finder := control.NewDefaultInterfaceFinder()
	must(finder.Update(), "interface finder")
	netMon, err := tun.NewNetworkUpdateMonitor(slog)
	must(err, "network monitor")
	ifMon, err := tun.NewDefaultInterfaceMonitor(netMon, slog, tun.DefaultInterfaceMonitorOptions{InterfaceFinder: finder})
	must(err, "interface monitor")
	must(netMon.Start(), "start network monitor")
	must(ifMon.Start(), "start interface monitor")
	def := ifMon.DefaultInterface()
	if def == nil {
		log.Fatal("no default interface: is the PC online?")
	}
	log.Printf("physical default interface: %q (index %d)", def.Name, def.Index)
	ifMon.RegisterCallback(func(i *control.Interface, _ int) {
		if i != nil {
			log.Printf("default interface changed -> %q (xray stays bound to %q until restart)", i.Name, def.Name)
		}
	})

	// Load the xray config, pin the proxy server to IPs (resolved now, before the tunnel
	// exists, so xray never has to resolve it through itself) and bind it to the NIC.
	raw, err := os.ReadFile(*cfgPath)
	must(err, "read config")
	raw, serverIPs, err := prepareConfig(raw, def.Name, *ipv4Only)
	must(err, "prepare config")
	log.Printf("proxy server pinned to %v, excluded from the tunnel", serverIPs)

	xcfg, err := serial.LoadJSONConfig(bytes.NewReader(raw))
	must(err, "parse xray config")
	x, err := core.New(xcfg)
	must(err, "create xray")
	must(x.Start(), "start xray")
	log.Print("xray started")

	var exclude4, exclude6 []netip.Prefix
	for _, ip := range serverIPs {
		if ip.Is4() {
			exclude4 = append(exclude4, netip.PrefixFrom(ip, 32))
		} else {
			exclude6 = append(exclude6, netip.PrefixFrom(ip, 128))
		}
	}
	opts := tun.Options{
		Name:                     "Paya",
		Inet4Address:             []netip.Prefix{tunPrefix4},
		Inet6Address:             []netip.Prefix{tunPrefix6},
		MTU:                      9000,
		AutoRoute:                true,
		StrictRoute:              true,
		DNSMode:                  tun.DNSModeHijack, // adds WFP rules blocking port 53 off-tunnel: Windows cannot fall back to the ISP resolver
		DNSAddress:               []netip.Addr{tunDNS4},
		Inet4RouteExcludeAddress: exclude4,
		Inet6RouteExcludeAddress: exclude6,
		InterfaceFinder:          finder,
		InterfaceMonitor:         ifMon,
		Logger:                   slog,
	}
	// After a crash or force-kill Windows can take a few seconds to remove the old adapter;
	// creating it meanwhile fails with "already exists" / "element not found". Retry.
	var t tun.Tun
	for attempt := 1; ; attempt++ {
		t, err = tun.New(opts)
		if err == nil || attempt == 5 {
			break
		}
		log.Printf("create tun failed (attempt %d/5), retrying in 2s: %v", attempt, err)
		time.Sleep(2 * time.Second)
	}
	must(err, "create tun (are you elevated?)")

	h := &handler{x: x, dnsUp: dnsUpstream, blockQUIC: *blockQUIC, udpPorts: map[uint16]int{}}
	ctx, cancel := context.WithCancel(context.Background())
	stack, err := tun.NewStack(*stackName, tun.StackOptions{
		Context:         ctx,
		Tun:             t,
		TunOptions:      opts,
		UDPTimeout:      2 * time.Minute,
		Handler:         h,
		Logger:          slog,
		InterfaceFinder: finder,
	})
	must(err, "create stack")
	must(stack.Start(), "start stack")
	must(t.Start(), "start tun (routes + WFP)")
	log.Printf("TUNNEL UP: stack=%s, auto-stop in %s", *stackName, *duration)

	go reportLoop(ctx, h)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	select {
	case <-sig:
		log.Print("interrupted")
	case <-time.After(*duration):
		log.Print("duration reached")
	}
	cancel()
	stack.Close()
	t.Close()
	x.Close()
	ifMon.Close()
	netMon.Close()
	log.Print("TUNNEL DOWN: routes, DNS and WFP filters removed")
}

// prepareConfig resolves the first outbound's server to IPs and sets
// streamSettings.sockopt.interface so xray's own traffic bypasses the tunnel.
func prepareConfig(raw []byte, iface string, ipv4Only bool) ([]byte, []netip.Addr, error) {
	var cfg map[string]any
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, nil, err
	}
	outs, _ := cfg["outbounds"].([]any)
	if len(outs) == 0 {
		return nil, nil, fmt.Errorf("no outbounds")
	}
	ob := outs[0].(map[string]any)
	settings, _ := ob["settings"].(map[string]any)
	var server map[string]any
	for _, key := range []string{"vnext", "servers", "peers"} {
		if list, ok := settings[key].([]any); ok && len(list) > 0 {
			server, _ = list[0].(map[string]any)
			break
		}
	}
	if server == nil {
		return nil, nil, fmt.Errorf("first outbound has no vnext/servers")
	}
	addrKey := "address"
	if _, ok := server[addrKey]; !ok {
		addrKey = "endpoint" // wireguard peers
	}
	host, _ := server[addrKey].(string)
	if addrKey == "endpoint" {
		h, _, err := net.SplitHostPort(host)
		if err != nil {
			return nil, nil, err
		}
		host = h
	}
	var ips []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		ips = []netip.Addr{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupNetIP(context.Background(), "ip4", host)
		if err != nil || len(addrs) == 0 {
			return nil, nil, fmt.Errorf("resolve %s: %v", host, err)
		}
		ips = addrs
		if addrKey == "address" {
			server[addrKey] = addrs[0].String() // TLS/REALITY SNI is separate, so this is safe
		}
	}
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

	// DNS: everything on port 53 goes to xray's dns outbound, which answers A/AAAA from
	// xray's DNS module (cached, DoH over one long-lived proxied connection).
	outs = append(outs, map[string]any{"tag": "dns-out", "protocol": "dns",
		// non-A/AAAA queries (TXT, SRV, HTTPS...) are forwarded, not rejected: a rejection
		// makes Windows retry on another adapter. They go to 8.8.8.8 *through the proxy*.
		"settings":      map[string]any{"nonIPQuery": "skip", "address": "8.8.8.8", "port": 53},
		"proxySettings": map[string]any{"tag": "proxy"}})
	cfg["outbounds"] = outs
	strategy := "UseIP"
	if ipv4Only {
		strategy = "UseIPv4"
	}
	cfg["dns"] = map[string]any{"servers": []any{"https://8.8.8.8/dns-query"}, "queryStrategy": strategy}
	cfg["routing"] = map[string]any{"rules": []any{
		map[string]any{"port": "53", "outboundTag": "dns-out"},
	}}
	out, err := json.Marshal(cfg)
	return out, ips, err
}

type handler struct {
	x         *core.Instance
	dnsUp     M.Socksaddr
	blockQUIC bool

	portsMu  sync.Mutex
	udpPorts map[uint16]int // non-DNS UDP flows by destination port, for diagnosis

	tcpOpen, tcpTotal, udpOpen, udpTotal, dnsQueries, dialFail, dropped atomic.Int64
}

var tunBroadcast4 = netip.MustParseAddr("172.18.0.3")

// JudgeFlow drops traffic that must never be proxied: multicast and broadcast. Windows sends
// SSDP, LLMNR, mDNS and WS-Discovery to every adapter including ours; proxied, each packet
// becomes a dead xray session (hundreds of them on an idle PC).
func (h *handler) JudgeFlow(proto uint8, _ netip.AddrPort, dst netip.AddrPort, _ []byte) tun.FlowVerdict {
	if h.blockQUIC && proto == 17 && dst.Port() == 443 {
		h.dropped.Add(1)
		return tun.FlowVerdict{Action: tun.ActionReject}
	}
	a := dst.Addr().Unmap()
	if a.IsMulticast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		a == netip.IPv4Unspecified() || a == tunBroadcast4 || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		h.dropped.Add(1)
		return tun.FlowVerdict{Action: tun.ActionDrop}
	}
	return tun.FlowVerdict{} // ActionAccept: hand the flow to our handlers
}

func (h *handler) NewDNSPacket([]byte, M.Socksaddr, M.Socksaddr, N.PacketWriter) {}

func xdest(network xnet.Network, a M.Socksaddr) xnet.Destination {
	return xnet.Destination{Network: network, Address: xnet.IPAddress(a.Addr.AsSlice()), Port: xnet.Port(a.Port)}
}

func (h *handler) NewConnectionEx(ctx context.Context, conn net.Conn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	onClose = safeClose(onClose) // the system stack passes nil
	h.tcpOpen.Add(1)
	h.tcpTotal.Add(1)
	defer h.tcpOpen.Add(-1)
	if destination.Port == 53 {
		destination = h.dnsUp
	}
	remote, err := core.Dial(ctx, h.x, xdest(xnet.Network_TCP, destination))
	if err != nil {
		h.dialFail.Add(1)
		conn.Close()
		onClose(err)
		return
	}
	err = bufio.CopyConn(ctx, conn, remote)
	conn.Close()
	remote.Close()
	onClose(err)
}

func (h *handler) NewPacketConnectionEx(ctx context.Context, conn N.PacketConn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	onClose = safeClose(onClose)
	h.udpOpen.Add(1)
	h.udpTotal.Add(1)
	defer h.udpOpen.Add(-1)

	// One xray UDP session per destination this flow talks to. core.Dial (unlike
	// core.DialUDP) ends the xray session when closed; DialUDP leaves it, and its REALITY
	// connection to the server, alive for a minute per flow. Replies are written back with
	// the destination the app used, so rewritten DNS needs no address mapping.
	isDNS := destination.Port == 53
	var (
		mu       sync.Mutex
		sessions = map[M.Socksaddr]net.Conn{}
		closed   bool
	)
	stop := func() {
		mu.Lock()
		closed = true
		for _, c := range sessions {
			c.Close()
		}
		mu.Unlock()
		conn.Close()
	}
	if isDNS {
		t := time.AfterFunc(10*time.Second, stop)
		defer t.Stop()
	}
	var wg sync.WaitGroup
	sessionExists := func(dst M.Socksaddr) bool {
		mu.Lock()
		defer mu.Unlock()
		return sessions[dst] != nil
	}
	session := func(dst M.Socksaddr) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return nil, net.ErrClosed
		}
		if c := sessions[dst]; c != nil {
			return c, nil
		}
		target := dst
		if dst.Port == 53 {
			target = h.dnsUp // routed to xray's DNS module by the config
		}
		c, err := core.Dial(ctx, h.x, xdest(xnet.Network_UDP, target))
		if err != nil {
			return nil, err
		}
		sessions[dst] = c
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				out := buf.NewPacket()
				n, err := c.Read(out.FreeBytes())
				if err != nil {
					out.Release()
					return
				}
				out.Truncate(n)
				if conn.WritePacket(out, dst) != nil { // takes ownership of out
					return
				}
				if isDNS {
					stop()
					return
				}
			}
		}()
		return c, nil
	}

	for {
		in := buf.NewPacket()
		dst, err := conn.ReadPacket(in)
		if err != nil {
			in.Release()
			break
		}
		dst = dst.Unwrap()
		if dst.Port == 53 {
			h.dnsQueries.Add(1)
		} else if !sessionExists(dst) {
			h.portsMu.Lock()
			h.udpPorts[dst.Port]++
			h.portsMu.Unlock()
		}
		c, err := session(dst)
		if err != nil {
			in.Release()
			h.dialFail.Add(1)
			break
		}
		_, err = c.Write(in.Bytes())
		in.Release()
		if err != nil {
			break
		}
	}
	stop()
	wg.Wait()
	onClose(nil)
}

func safeClose(f N.CloseHandlerFunc) N.CloseHandlerFunc {
	if f == nil {
		return func(error) {}
	}
	return f
}

func reportLoop(ctx context.Context, h *handler) {
	tk := time.NewTicker(30 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
		}
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		log.Printf("STATS heap=%.1fMiB sys=%.1fMiB goroutines=%d | tcp open=%d total=%d | udp open=%d total=%d | dns=%d dialFail=%d dropped=%d",
			float64(ms.HeapAlloc)/(1<<20), float64(ms.Sys)/(1<<20), runtime.NumGoroutine(),
			h.tcpOpen.Load(), h.tcpTotal.Load(), h.udpOpen.Load(), h.udpTotal.Load(), h.dnsQueries.Load(), h.dialFail.Load(), h.dropped.Load())
		h.portsMu.Lock()
		type portCount struct {
			port uint16
			n    int
		}
		var top []portCount
		for p, n := range h.udpPorts {
			top = append(top, portCount{p, n})
		}
		h.portsMu.Unlock()
		sort.Slice(top, func(i, j int) bool { return top[i].n > top[j].n })
		if len(top) > 6 {
			top = top[:6]
		}
		log.Printf("UDP non-DNS sessions by port: %v", top)
	}
}

func must(err error, what string) {
	if err != nil {
		log.Fatalf("%s: %v", what, err)
	}
}

type stdLogger struct{}

func (stdLogger) Trace(...any)      {}
func (stdLogger) Debug(...any)      {}
func (stdLogger) Info(a ...any)     { log.Print(append([]any{"[tun] "}, a...)...) }
func (stdLogger) Warn(a ...any)     { log.Print(append([]any{"[tun] WARN "}, a...)...) }
func (stdLogger) Error(a ...any)    { log.Print(append([]any{"[tun] ERROR "}, a...)...) }
func (stdLogger) Fatal(a ...any)    { log.Fatal(a...) }
func (stdLogger) Panic(a ...any)    { log.Panic(a...) }
