//go:build !windows

package api

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestCallAndWatch(t *testing.T) {
	SocketPath = filepath.Join(t.TempDir(), "p.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv := NewServer()
	srv.Handle("echo", func(_ context.Context, p json.RawMessage) (any, error) {
		var v map[string]string
		json.Unmarshal(p, &v)
		return v, nil
	})
	srv.Handle("fail", func(context.Context, json.RawMessage) (any, error) { return nil, errors.New("boom") })
	srv.Handle("slow", func(ctx context.Context, _ json.RawMessage) (any, error) {
		time.Sleep(300 * time.Millisecond)
		return "slow done", nil
	})
	srv.Handle("state", func(context.Context, json.RawMessage) (any, error) { return map[string]string{"state": "initial"}, nil })
	ln, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ctx, ln)
	defer ln.Close()

	c, err := Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cl := NewClient(c)
	defer cl.Close()

	// A slow call must not block a fast one on the same connection.
	slowDone := make(chan string)
	go func() {
		var s string
		cl.Call(ctx, "slow", nil, &s)
		slowDone <- s
	}()
	var out map[string]string
	start := time.Now()
	if err := cl.Call(ctx, "echo", map[string]string{"a": "b"}, &out); err != nil || out["a"] != "b" {
		t.Fatalf("echo: %v %v", out, err)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Error("fast call waited for slow call")
	}
	if s := <-slowDone; s != "slow done" {
		t.Errorf("slow: %q", s)
	}
	if err := cl.Call(ctx, "fail", nil, nil); err == nil || err.Error() != "boom" {
		t.Errorf("fail: %v", err)
	}
	if err := cl.Call(ctx, "nope", nil, nil); err == nil {
		t.Error("unknown method accepted")
	}

	// Watch: initial state, then published events.
	wc, err := Dial(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events := make(chan string, 4)
	wctx, wcancel := context.WithCancel(ctx)
	go Watch(wctx, wc, func(ev string, data json.RawMessage) { events <- ev + ":" + string(data) })
	if got := <-events; got != `state:{"state":"initial"}` {
		t.Fatalf("initial: %s", got)
	}
	for srv.Watchers() == 0 {
		time.Sleep(5 * time.Millisecond)
	}
	srv.Publish("state", map[string]int{"n": 2})
	if got := <-events; got != `state:{"n":2}` {
		t.Fatalf("published: %s", got)
	}
	wcancel()
	deadline := time.Now().Add(2 * time.Second)
	for srv.Watchers() != 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if srv.Watchers() != 0 {
		t.Error("watcher not removed after client left")
	}
}
