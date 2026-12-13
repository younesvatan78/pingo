// Package engine runs one full-tunnel session: xray-core in-process, fed by a sing-tun
// (Wintun) adapter that captures all system traffic.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/control"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/core"
	_ "github.com/xtls/xray-core/main/distro/all" // register every xray protocol and transport

	"pingo/internal/profile"
	"pingo/internal/usage"
)

// AdapterName and the tunnel's addresses (tunPrefix4, tunDNS4, tunBcast4) are set per OS
// in addr_*.go.
var tunPrefix6 = netip.MustParsePrefix("fdfe:dcba:9876::1/126")

type State string

const (
	Disconnected  State = "disconnected"
	Connecting    State = "connecting"
	Connected     State = "connected"
	Disconnecting State = "disconnecting"
)

// Options for one session.
type Options struct {
	Profile *profile.Profile
	Mux     bool   // multiplex flows over few server connections (recommended)
	DoH     string // DNS-over-HTTPS server reached through the proxy; default Google
	Stack   string // sing-tun stack: "system" (default) | "gvisor" | "mixed"

	Mode        string   // ModeGlobal (default) or ModeBypassIran
	DomesticDNS []string // Bypass Iran: resolvers for Iranian names; default DefaultDomesticDNS
}

// Status is a snapshot for the UI.
type Status struct {
	State     State         `json:"state"`
	Error     string        `json:"error,omitempty"`
	Profile   string        `json:"profile,omitempty"`
	ServerIP  string        `json:"serverIp,omitempty"`
	IPv6      bool          `json:"ipv6"`
	Latency   time.Duration `json:"latency,omitempty"`
	Since     time.Time     `json:"since,omitempty"`
	Interface string        `json:"interface,omitempty"`
	Up        int64         `json:"up"`
	Down      int64         `json:"down"`
	TCP       int64         `json:"tcp"`
	UDP       int64         `json:"udp"`
	Mode      string        `json:"mode,omitempty"`
}

// Engine owns at most one session at a time. All methods are safe for concurrent use.
type Engine struct {
	log      *slog.Logger
	onChange func(Status)

	mu    sync.Mutex // guards st, sess and usage
	st    Status
	sess  *session
	usage *usage.Tracker
}

type session struct {
	opts     Options
	pinned   *profile.Profile
	ipv4Only bool
	h        *handler
	cancel   context.CancelFunc
	netMon   tun.NetworkUpdateMonitor
	ifMon    tun.DefaultInterfaceMonitor
	tun      tun.Tun
	stack    tun.Stack

	rebindMu sync.Mutex
	iface    string
}

// New returns an idle engine. onChange (may be nil) is called after every state change.
func New(log *slog.Logger, onChange func(Status)) *Engine {
	if log == nil {
		log = slog.Default()
	}
	return &Engine{log: log, onChange: onChange, st: Status{State: Disconnected}}
}

// Status returns the current state with live counters.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	st := e.st
	if s := e.sess; s != nil && st.State == Connected {
		st.Up, st.Down = s.h.up.Load(), s.h.down.Load()
		st.TCP, st.UDP = s.h.tcpOpen.Load(), s.h.udpOpen.Load()
		s.rebindMu.Lock()
		st.Interface = s.iface
		s.rebindMu.Unlock()
	}
	return st
}

func (e *Engine) set(f func(*Status)) {
	e.mu.Lock()
	f(&e.st)
	st := e.st
	e.mu.Unlock()
	if e.onChange != nil {
		e.onChange(st)
	}
}

// Start connects. It returns when the tunnel is up or has failed; on failure nothing is
// left behind (no adapter, routes or firewall filters).
func (e *Engine) Start(ctx context.Context, o Options) (err error) {
	if o.Profile == nil {
		return errors.New("no server selected")
	}
	e.mu.Lock()
	if e.st.State != Disconnected {
		e.mu.Unlock()
		return fmt.Errorf("already %s", e.st.State)
	}
	e.st = Status{State: Connecting, Profile: o.Profile.Name}
	e.mu.Unlock()
	e.set(func(*Status) {})

	s := &session{opts: o, h: &handler{broadcast: tunBcast4, sniff: o.Mode == ModeBypassIran,
		usage: e.usage, log: e.log, lookups: make(chan lookupReq, 1024), flows: map[*flow]struct{}{}}}
	defer func() {
		if err != nil {
			s.close()
			e.set(func(st *Status) { *st = Status{State: Disconnected, Error: err.Error(), Profile: o.Profile.Name} })
		}
	}()

	// Track the physical default interface: xray's own connections are bound to it.
	finder := control.NewDefaultInterfaceFinder()
	if err := finder.Update(); err != nil {
		return fmt.Errorf("list interfaces: %w", err)
	}
	slog := sloggerAdapter{e.log}
	if s.netMon, err = tun.NewNetworkUpdateMonitor(slog); err != nil {
		return fmt.Errorf("network monitor: %w", err)
	}
	if s.ifMon, err = tun.NewDefaultInterfaceMonitor(s.netMon, slog, tun.DefaultInterfaceMonitorOptions{InterfaceFinder: finder}); err != nil {
		return fmt.Errorf("interface monitor: %w", err)
	}
	if err = s.netMon.Start(); err != nil {
		return fmt.Errorf("network monitor: %w", err)
	}
	if err = s.ifMon.Start(); err != nil {
		return fmt.Errorf("interface monitor: %w", err)
	}
	def := s.ifMon.DefaultInterface()
	if def == nil {
		return errors.New("no internet connection")
	}
	s.iface = def.Name

	var serverIPs []netip.Addr
	if s.pinned, serverIPs, err = pinServer(ctx, o.Profile); err != nil {
		return err
	}

	// Start xray, then check the server works and whether it can carry IPv6.
	cfg, err := buildConfig(s.pinned, o, s.iface, false)
	if err != nil {
		return err
	}
	x, err := startXray(cfg)
	if err != nil {
		return err
	}
	s.h.x.Store(x)
	ok, latency := probe(ctx, x, "1.1.1.1")
	if !ok && ctx.Err() == nil {
		// One retry: a chained or busy server can miss the first window, especially right
		// after the previous session's connections were torn down.
		ok, latency = probe(ctx, x, "1.1.1.1")
	}
	if !ok {
		return errors.New("the server did not respond (it may be down, blocked, or the link may be wrong)")
	}
	if v6, _ := probe(ctx, x, "2606:4700:4700::1111"); !v6 {
		s.ipv4Only = true
		s.h.noIPv6.Store(true)
		cfg, _ = buildConfig(s.pinned, o, s.iface, true)
		x2, err := startXray(cfg)
		if err != nil {
			return err
		}
		s.h.x.Store(x2)
		x.Close()
	}

	// Bring the tunnel up.
	var ex4, ex6 []netip.Prefix
	for _, p := range lanPrefixes {
		if p.Addr().Is4() {
			ex4 = append(ex4, p)
		} else {
			ex6 = append(ex6, p)
		}
	}
	for _, ip := range serverIPs {
		if ip.Is4() {
			ex4 = append(ex4, netip.PrefixFrom(ip, 32))
		} else {
			ex6 = append(ex6, netip.PrefixFrom(ip, 128))
		}
	}
	topts := tun.Options{
		Name:                     AdapterName,
		Inet4Address:             []netip.Prefix{tunPrefix4},
		Inet6Address:             []netip.Prefix{tunPrefix6},
		MTU:                      9000,
		AutoRoute:                true,
		StrictRoute:              true,              // WFP: nothing leaves outside the tunnel
		DNSMode:                  tun.DNSModeHijack, // WFP: port 53 blocked off-tunnel, no ISP fallback
		DNSAddress:               []netip.Addr{tunDNS4},
		Inet4RouteExcludeAddress: ex4,
		Inet6RouteExcludeAddress: ex6,
		InterfaceFinder:          finder,
		InterfaceMonitor:         s.ifMon,
		Logger:                   slog,
	}
	// After a crash Windows can take a few seconds to remove the old adapter.
	for attempt := 1; ; attempt++ {
		s.tun, err = tun.New(topts)
		if err == nil || attempt == 5 {
			break
		}
		e.log.Warn("create adapter failed, retrying", "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if err != nil {
		return fmt.Errorf("create network adapter: %w", err)
	}
	sctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	stackName := o.Stack
	if stackName == "" {
		stackName = "system"
	}
	if s.stack, err = tun.NewStack(stackName, tun.StackOptions{
		Context: sctx, Tun: s.tun, TunOptions: topts, UDPTimeout: 2 * time.Minute,
		Handler: s.h, Logger: slog, InterfaceFinder: finder,
	}); err != nil {
		return fmt.Errorf("network stack: %w", err)
	}
	if err = s.stack.Start(); err != nil {
		return fmt.Errorf("network stack: %w", err)
	}
	go s.h.usageLoop(sctx)
	if err = s.tun.Start(); err != nil {
		return fmt.Errorf("routes and firewall: %w", err)
	}

	// sing-tun calls this only when the default interface really changed: another one
	// (Wi-Fi <-> Ethernet), or the same one on another network (new addresses, as after
	// joining another Wi-Fi network). Either way the old server connections are dead.
	s.ifMon.RegisterCallback(func(i *control.Interface, _ int) {
		if i != nil {
			go e.rebind(s, i.Name)
		}
	})

	e.mu.Lock()
	e.sess = s
	e.mu.Unlock()
	e.set(func(st *Status) {
		*st = Status{State: Connected, Profile: o.Profile.Name, ServerIP: serverIPs[0].String(),
			IPv6: !s.ipv4Only, Latency: latency, Since: time.Now(), Interface: s.iface, Mode: o.Mode}
	})
	e.log.Info("connected", "server", o.Profile.Name, "ip", serverIPs[0], "ipv6", !s.ipv4Only,
		"latency", latency.Round(time.Millisecond), "interface", s.iface, "mode", o.Mode)
	return nil
}

// rebind moves xray's server connections onto the network now behind iface. Flows on the
// old xray instance die; the network changed under them anyway.
func (e *Engine) rebind(s *session, iface string) { e.rebuild(s, iface, true) }

// rebuild starts a fresh xray instance for the session (same server, given interface, ""
// for the current one) and swaps it in.
func (e *Engine) rebuild(s *session, iface string, network bool) {
	s.rebindMu.Lock()
	defer s.rebindMu.Unlock()
	if iface == "" {
		iface = s.iface
	}
	if iface == AdapterName {
		return
	}
	cfg, err := buildConfig(s.pinned, s.opts, iface, s.ipv4Only)
	if err != nil {
		e.log.Error("rebind failed", "interface", iface, "err", err)
		return
	}
	nx, err := startXray(cfg)
	if err != nil {
		e.log.Error("rebind failed", "interface", iface, "err", err)
		return
	}
	old := s.h.x.Swap(nx)
	old.Close()
	s.h.takeVPN(old) // what it carried since the last flush
	switch {
	case iface != s.iface:
		e.log.Info("network changed: rebound to new interface", "from", s.iface, "to", iface)
		s.iface = iface
	case network:
		e.log.Info("network changed: reconnected", "interface", iface)
	default:
		e.log.Info("server connection rebuilt", "interface", iface)
	}
}

// Stop disconnects. Safe to call when not connected.
func (e *Engine) Stop() {
	e.mu.Lock()
	s := e.sess
	e.sess = nil
	if s == nil {
		e.mu.Unlock()
		return
	}
	e.st.State = Disconnecting
	e.mu.Unlock()
	e.set(func(*Status) {})
	s.close()
	e.set(func(st *Status) { *st = Status{State: Disconnected} })
	e.log.Info("disconnected")
}

func (s *session) close() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.stack != nil {
		s.stack.Close()
	}
	if s.tun != nil {
		s.tun.Close() // removes routes, DNS and WFP filters, then the adapter
	}
	if x := s.h.x.Load(); x != nil {
		x.Close()
		s.h.takeVPN(x)
	}
	s.h.flushFlows(true)
	if s.ifMon != nil {
		s.ifMon.Close()
	}
	if s.netMon != nil {
		s.netMon.Close()
	}
}

// sloggerAdapter gives sing-tun our structured logger.
type sloggerAdapter struct{ l *slog.Logger }

func (a sloggerAdapter) Trace(...any)   {}
func (a sloggerAdapter) Debug(...any)   {}
func (a sloggerAdapter) Info(v ...any)  { a.l.Info(fmt.Sprint(v...), "src", "tun") }
func (a sloggerAdapter) Warn(v ...any)  { a.l.Warn(fmt.Sprint(v...), "src", "tun") }
func (a sloggerAdapter) Error(v ...any) { a.l.Error(fmt.Sprint(v...), "src", "tun") }
func (a sloggerAdapter) Fatal(v ...any) { a.l.Error(fmt.Sprint(v...), "src", "tun") }
func (a sloggerAdapter) Panic(v ...any) { a.l.Error(fmt.Sprint(v...), "src", "tun") }

// TestLatency measures a server without touching the tunnel: a throwaway xray instance
// makes a real request through it. While connected, its connection is bound to the
// physical interface like the tunnel's own, so the test does not run through the tunnel.
func (e *Engine) TestLatency(ctx context.Context, p *profile.Profile) (time.Duration, error) {
	iface := ""
	e.mu.Lock()
	if s := e.sess; s != nil {
		s.rebindMu.Lock()
		iface = s.iface
		s.rebindMu.Unlock()
	}
	e.mu.Unlock()
	pinned, _, err := pinServer(ctx, p)
	if err != nil {
		return 0, err
	}
	cfg, err := buildConfig(pinned, Options{}, iface, true)
	if err != nil {
		return 0, err
	}
	x, err := startXray(cfg)
	if err != nil {
		return 0, err
	}
	defer x.Close()
	// The first request includes the TCP+TLS/REALITY handshake; a second one on a fresh
	// connection gives a fairer number when the first was slowed by a cold DNS cache.
	ok, d := probe(ctx, x, "1.1.1.1")
	if !ok {
		return 0, errors.New("no response")
	}
	if ok2, d2 := probe(ctx, x, "1.1.1.1"); ok2 && d2 < d {
		d = d2
	}
	return d, nil
}

// Check makes one real request through the current server. It reports false when not
// connected.
func (e *Engine) Check(ctx context.Context) bool {
	e.mu.Lock()
	s := e.sess
	e.mu.Unlock()
	if s == nil {
		return false
	}
	ok, _ := probe(ctx, s.h.x.Load(), "1.1.1.1")
	return ok
}

// Refresh replaces the live session's server connections with new ones (same server).
// Stuck connections, such as a multiplexed one that outlived a network hiccup, recover
// without tearing down the tunnel.
func (e *Engine) Refresh() {
	e.mu.Lock()
	s := e.sess
	e.mu.Unlock()
	if s != nil {
		e.rebuild(s, "", false)
	}
}

// ProxiedClient returns an HTTP client whose requests go through server p, for fetching
// a subscription whose host is filtered on the local network. Host names are resolved by
// the server, so local DNS tampering does not matter either. Call close when done.
func (e *Engine) ProxiedClient(ctx context.Context, p *profile.Profile) (client *http.Client, close func(), err error) {
	iface := ""
	e.mu.Lock()
	if s := e.sess; s != nil {
		s.rebindMu.Lock()
		iface = s.iface
		s.rebindMu.Unlock()
	}
	e.mu.Unlock()
	pinned, _, err := pinServer(ctx, p)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := buildConfig(pinned, Options{}, iface, true)
	if err != nil {
		return nil, nil, err
	}
	x, err := startXray(cfg)
	if err != nil {
		return nil, nil, err
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			dest, err := xnet.ParseDestination("tcp:" + net.JoinHostPort(host, port))
			if err != nil {
				return nil, err
			}
			return core.Dial(ctx, x, dest)
		},
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: 15 * time.Second,
		MaxIdleConns:        2,
	}
	return &http.Client{Transport: tr, Timeout: 40 * time.Second}, func() {
		tr.CloseIdleConnections()
		x.Close()
	}, nil
}
