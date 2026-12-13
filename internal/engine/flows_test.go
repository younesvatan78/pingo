package engine

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	M "github.com/sagernet/sing/common/metadata"

	"pingo/internal/procinfo"
	"pingo/internal/usage"
)

func testHandler(t *testing.T, queue int) *handler {
	return &handler{usage: usage.Open(filepath.Join(t.TempDir(), "usage.json")),
		lookups: make(chan lookupReq, queue), flows: map[*flow]struct{}{}}
}

// A connection never waits for the owner lookup, even when the worker is far behind.
func TestNewFlowNeverBlocks(t *testing.T) {
	h := testHandler(t, 1) // no worker reads the queue
	src := M.ParseSocksaddr("127.0.0.1:5000")
	done := make(chan struct{})
	go func() {
		for range 1000 {
			f, _ := h.newFlow(context.Background(), "tcp", src, nil)
			f.up.Add(10)
			h.endFlow(f)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("newFlow blocked")
	}
	h.flushFlows(true)
	if r := h.usage.Report(0); len(r.Apps) == 0 || len(h.flows) != 0 {
		t.Fatalf("not counted or not forgotten: %+v, %d live", r.Apps, len(h.flows))
	}
}

// Owners, routes and bytes end up in the tracker.
func TestFlushCountsByRoute(t *testing.T) {
	h := testHandler(t, 4)
	app := procinfo.App{Key: "/usr/bin/curl", Name: "curl"}
	mk := func(tag string, up, down int64) {
		f, _ := h.newFlow(context.Background(), "tcp", M.ParseSocksaddr("127.0.0.1:1"), nil)
		<-h.lookups
		f.owner.app.Store(&app)
		f.ob.Tag = tag
		f.up.Add(up)
		f.down.Add(down)
		h.endFlow(f)
	}
	mk("proxy", 100, 1000)
	mk("direct", 5, 50)
	h.flushFlows(false)
	r := h.usage.Report(0)
	if len(r.Apps) != 1 {
		t.Fatalf("apps: %+v", r.Apps)
	}
	a := r.Apps[0]
	if a.VPNUp != 100 || a.VPNDown != 1000 || a.DirectUp != 5 || a.DirectDown != 50 {
		t.Fatalf("counts: %+v", a.Counts)
	}
}

// A bug in counting turns counting off; it does not stop the service.
func TestUsagePanicTurnsCountingOff(t *testing.T) {
	h := testHandler(t, 4)
	f, _ := h.newFlow(context.Background(), "tcp", M.ParseSocksaddr("127.0.0.1:1"), nil)
	f.owner.app.Store(&procinfo.App{Key: "x"})
	f.down.Add(1)
	f.ob = nil // reading the route now panics
	h.flushFlows(false)
	if !h.usageOff.Load() {
		t.Fatal("counting still on after a panic")
	}
	if f, ctx := h.newFlow(context.Background(), "tcp", M.ParseSocksaddr("127.0.0.1:1"), nil); f != nil || ctx == nil {
		t.Fatal("new connections still tracked")
	}
}

// The destinations of one UDP socket share a single lookup.
func TestUDPDestinationsShareOwner(t *testing.T) {
	h := testHandler(t, 8)
	src := M.ParseSocksaddr("127.0.0.1:6881")
	first, _ := h.newFlow(context.Background(), "udp", src, nil)
	for range 100 {
		f, _ := h.newFlow(context.Background(), "udp", src, first)
		if f.owner != first.owner {
			t.Fatal("owner not shared")
		}
	}
	if n := len(h.lookups); n != 1 {
		t.Fatalf("%d lookups queued, want 1", n)
	}
}
