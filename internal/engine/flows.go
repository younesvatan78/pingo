package engine

import (
	"context"
	"net/netip"
	"sync/atomic"
	"time"

	M "github.com/sagernet/sing/common/metadata"
	xsession "github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/stats"

	"pingo/internal/procinfo"
	"pingo/internal/usage"
)

// Per-program data use. Each connection the tunnel captures becomes a flow: its bytes are
// counted on the app's side, its owner is looked up from its local address, and xray's
// routing decision (VPN or direct) is read from the Outbound record xray fills in.
//
// Accuracy: the bytes are the app's own data, the same thing the VPN server counts for a
// subscription. What the server also counts but no app sent (DNS lookups, Pingo's
// connection checks) comes out as the difference between xray's own counter for the proxy
// outbound and the sum of the apps.
//
// The tunnel comes first. A connection only ever adds to two atomic counters and a map
// entry; it never waits for a lookup or a lock held for long. Lookups run one at a time in
// a single worker, and a full queue makes the owner unknown rather than slow anything.
// A panic in any of this turns usage off for the session instead of stopping the service.

// flow is one TCP connection, or one UDP destination of an app's socket.
type flow struct {
	ob       *xsession.Outbound
	up, down atomic.Int64
	ended    atomic.Bool
	owner    *owner // shared by the destinations of one UDP socket

	// Owned by the flusher (under handler.flowsMu).
	route      int8 // 0 not known yet, 1 VPN, 2 direct
	fUp, fDown int64
	endedAt    time.Time // when the flusher first saw it ended
}

const (
	routeUnknown int8 = iota
	routeVPN
	routeDirect
)

// owner is the program behind a socket, once the lookup worker has found it.
type owner struct{ app atomic.Pointer[procinfo.App] }

type lookupReq struct {
	o       *owner
	network string
	src     netip.AddrPort
}

// tracking reports whether usage is counted in this session.
func (h *handler) tracking() bool { return h.usage != nil && !h.usageOff.Load() }

// newFlow starts tracking a connection from src and returns the context to dial xray with.
// same, if not nil, is an earlier flow of the same socket, whose owner is reused. It
// returns nil (and ctx unchanged) when usage is not tracked.
func (h *handler) newFlow(ctx context.Context, network string, src M.Socksaddr, same *flow) (*flow, context.Context) {
	if !h.tracking() {
		return nil, ctx
	}
	f := &flow{ob: &xsession.Outbound{}}
	if same != nil {
		f.owner = same.owner
	} else {
		f.owner = &owner{}
		select {
		case h.lookups <- lookupReq{f.owner, network, src.AddrPort()}:
		default: // the worker is behind: don't wait
			f.owner.app.Store(&procinfo.Unknown)
		}
	}
	h.flowsMu.Lock()
	h.flows[f] = struct{}{}
	h.flowsMu.Unlock()
	// xray records its routing decision in the last Outbound of the context (its
	// dispatcher adds this same empty record itself when there is none).
	return f, xsession.ContextWithOutbounds(ctx, []*xsession.Outbound{f.ob})
}

// endFlow marks a flow finished; the flusher counts what is left and forgets it.
func (h *handler) endFlow(f *flow) {
	if f != nil {
		f.ended.Store(true)
	}
}

// lookupLoop finds flow owners, one at a time.
func (h *handler) lookupLoop(ctx context.Context) {
	defer h.recoverUsage()
	for {
		select {
		case <-ctx.Done():
			return
		case r := <-h.lookups:
			a := procinfo.Lookup(r.network, r.src)
			r.o.app.Store(&a)
		}
	}
}

// flushFlows moves what flows have counted into the tracker. final counts everything,
// known or not, because the session is closing.
func (h *handler) flushFlows(final bool) {
	if !h.tracking() {
		return
	}
	defer h.recoverUsage()
	now := time.Now()
	h.flowsMu.Lock()
	defer h.flowsMu.Unlock()
	for f := range h.flows {
		ended := f.ended.Load() || final
		if ended && f.endedAt.IsZero() {
			f.endedAt = now
		}
		app := f.owner.app.Load()
		if app == nil {
			// A closed socket may still be looked up for a moment; then give up.
			if !ended || (!final && now.Sub(f.endedAt) < 3*time.Second) {
				continue
			}
			app = &procinfo.Unknown
		}
		if f.route == routeUnknown {
			switch {
			case f.down.Load() > 0:
				// Data came back, so xray has routed the flow: the write of ob.Tag
				// happened before that data reached us (through xray's pipe).
				if f.ob.Tag == "direct" {
					f.route = routeDirect
				} else {
					f.route = routeVPN
				}
			case ended:
				f.route = routeVPN // never answered: count it against the VPN, to be safe
			default:
				continue
			}
		}
		up, down := f.up.Load(), f.down.Load()
		if up != f.fUp || down != f.fDown {
			h.usage.AddApp(*app, f.route == routeDirect, up-f.fUp, down-f.fDown)
			f.fUp, f.fDown = up, down
		}
		if ended {
			delete(h.flows, f)
		}
	}
}

// takeVPN adds what xray's proxy outbound carried since the last call to the VPN total.
func (h *handler) takeVPN(x *core.Instance) {
	if !h.tracking() || x == nil {
		return
	}
	defer h.recoverUsage()
	m, _ := x.GetFeature(stats.ManagerType()).(stats.Manager)
	if m == nil {
		return
	}
	var up, down int64
	if c := m.GetCounter("outbound>>>proxy>>>traffic>>>uplink"); c != nil {
		up = c.Set(0)
	}
	if c := m.GetCounter("outbound>>>proxy>>>traffic>>>downlink"); c != nil {
		down = c.Set(0)
	}
	h.usage.AddVPN(up, down)
}

// usageLoop flushes the counters every two seconds while the session lives.
func (h *handler) usageLoop(ctx context.Context) {
	if !h.tracking() {
		return
	}
	defer h.recoverUsage()
	go h.lookupLoop(ctx)
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.flushFlows(false)
			h.takeVPN(h.x.Load())
		}
	}
}

// recoverUsage stops a bug in usage counting from taking the tunnel down with it.
func (h *handler) recoverUsage() {
	if r := recover(); r != nil {
		h.usageOff.Store(true)
		if h.log != nil {
			h.log.Error("data use counting stopped after an error", "err", r)
		}
	}
}

// SetUsage makes the engine count data per program into t (from the next connect).
func (e *Engine) SetUsage(t *usage.Tracker) {
	e.mu.Lock()
	e.usage = t
	e.mu.Unlock()
}
