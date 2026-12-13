package engine

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"sync/atomic"
	"time"

	tun "github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common/buf"
	"github.com/sagernet/sing/common/bufio"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	xnet "github.com/xtls/xray-core/common/net"
	xsession "github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"

	"pingo/internal/usage"
)

// dnsTarget is where port-53 flows are sent; xray's routing hands port 53 to the dns
// outbound, so the address itself is never contacted.
var dnsTarget = M.ParseSocksaddr("8.8.8.8:53")

// handler receives every flow sing-tun captures and relays it through xray.
type handler struct {
	x      atomic.Pointer[core.Instance] // swapped when the physical interface changes
	noIPv6 atomic.Bool                   // the server cannot carry IPv6

	up, down             atomic.Int64 // bytes from / to apps
	tcpOpen, udpOpen     atomic.Int64
	dialFail, dnsQueries atomic.Int64
	broadcast            netip.Addr
	sniff                bool // read TLS/HTTP/QUIC names so domain rules can route (Bypass Iran)

	usage    *usage.Tracker // per-program data use; nil = not tracked
	usageOff atomic.Bool    // set if counting hit a bug: the tunnel carries on without it
	log      *slog.Logger
	lookups  chan lookupReq
	flowsMu  sync.Mutex
	flows    map[*flow]struct{}
}

// sniffing lets xray read the site name from the first packet for routing only; the
// connection still goes to the IP the app chose (it came from our own DNS answer).
var sniffing = xsession.SniffingRequest{
	Enabled:                        true,
	RouteOnly:                      true,
	OverrideDestinationForProtocol: []string{"http", "tls", "quic"},
}

func (h *handler) dialCtx(ctx context.Context, port uint16) context.Context {
	if !h.sniff || port == 53 {
		return ctx
	}
	return xsession.ContextWithContent(ctx, &xsession.Content{SniffingRequest: sniffing})
}

func (h *handler) JudgeFlow(_ uint8, _ netip.AddrPort, dst netip.AddrPort, _ []byte) tun.FlowVerdict {
	a := dst.Addr().Unmap()
	// Never proxy multicast/broadcast: Windows sends SSDP, LLMNR, mDNS and WS-Discovery to
	// every adapter, and each packet would become a dead xray session.
	if a.IsMulticast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast() ||
		a == netip.IPv4Unspecified() || a == h.broadcast || a == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
		return tun.FlowVerdict{Action: tun.ActionDrop}
	}
	// IPv6 stays captured (no leak) but is refused when the server has none, so apps fall
	// back to IPv4 at once instead of hanging on a connection the system stack accepted.
	if a.Is6() && h.noIPv6.Load() {
		return tun.FlowVerdict{Action: tun.ActionReject}
	}
	return tun.FlowVerdict{}
}

func (h *handler) NewDNSPacket([]byte, M.Socksaddr, M.Socksaddr, N.PacketWriter) {}

func xdest(network xnet.Network, a M.Socksaddr) xnet.Destination {
	return xnet.Destination{Network: network, Address: xnet.IPAddress(a.Addr.AsSlice()), Port: xnet.Port(a.Port)}
}

func (h *handler) NewConnectionEx(ctx context.Context, conn net.Conn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	onClose = safeClose(onClose) // the system stack passes nil
	h.tcpOpen.Add(1)
	defer h.tcpOpen.Add(-1)
	ups, downs := []*atomic.Int64{&h.up}, []*atomic.Int64{&h.down}
	if destination.Port == 53 {
		destination = dnsTarget
	} else {
		var f *flow
		if f, ctx = h.newFlow(ctx, "tcp", source, nil); f != nil {
			defer h.endFlow(f)
			ups, downs = append(ups, &f.up), append(downs, &f.down)
		}
	}
	remote, err := core.Dial(h.dialCtx(ctx, destination.Port), h.x.Load(), xdest(xnet.Network_TCP, destination))
	if err != nil {
		h.dialFail.Add(1)
		conn.Close()
		onClose(err)
		return
	}
	counted := bufio.NewInt64CounterConn(conn, ups, downs)
	err = bufio.CopyConn(ctx, counted, remote)
	conn.Close()
	remote.Close()
	onClose(err)
}

// NewPacketConnectionEx relays one UDP flow. It opens one xray session per destination with
// core.Dial (closing it ends the session; core.DialUDP would leave each session and its
// server connection alive for a minute), and writes replies back with the destination the
// app used, so rewritten DNS needs no address mapping.
func (h *handler) NewPacketConnectionEx(ctx context.Context, conn N.PacketConn, source, destination M.Socksaddr, onClose N.CloseHandlerFunc) {
	onClose = safeClose(onClose)
	h.udpOpen.Add(1)
	defer h.udpOpen.Add(-1)

	isDNS := destination.Port == 53
	var (
		mu       sync.Mutex
		sessions = map[M.Socksaddr]net.Conn{}
		flows    = map[M.Socksaddr]*flow{} // per destination, like the xray sessions
		first    *flow                     // the socket's first flow: its owner is everyone's
		closed   bool
		wg       sync.WaitGroup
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
	if isDNS { // one query, one answer: close on the reply, or after 10s
		t := time.AfterFunc(10*time.Second, stop)
		defer t.Stop()
	}
	session := func(dst M.Socksaddr) (net.Conn, *flow, error) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return nil, nil, net.ErrClosed
		}
		if c := sessions[dst]; c != nil {
			return c, flows[dst], nil
		}
		target, dctx := dst, ctx
		var f *flow
		if dst.Port == 53 {
			target = dnsTarget
		} else {
			f, dctx = h.newFlow(ctx, "udp", source, first)
			if first == nil {
				first = f
			}
		}
		c, err := core.Dial(h.dialCtx(dctx, target.Port), h.x.Load(), xdest(xnet.Network_UDP, target))
		if err != nil {
			h.endFlow(f)
			return nil, nil, err
		}
		sessions[dst] = c
		flows[dst] = f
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
				h.down.Add(int64(n))
				if f != nil {
					f.down.Add(int64(n))
				}
				if conn.WritePacket(out, dst) != nil { // takes ownership of out
					return
				}
				if isDNS {
					stop()
					return
				}
			}
		}()
		return c, f, nil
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
		}
		c, f, err := session(dst)
		if err != nil {
			in.Release()
			h.dialFail.Add(1)
			break
		}
		h.up.Add(int64(in.Len()))
		if f != nil {
			f.up.Add(int64(in.Len()))
		}
		_, err = c.Write(in.Bytes())
		in.Release()
		if err != nil {
			break
		}
	}
	stop()
	wg.Wait()
	mu.Lock()
	for _, f := range flows {
		h.endFlow(f)
	}
	mu.Unlock()
	onClose(nil)
}

func safeClose(f N.CloseHandlerFunc) N.CloseHandlerFunc {
	if f == nil {
		return func(error) {}
	}
	return f
}
