package engine

import (
	"context"
	"net/http"
	"os"
	"runtime"
	"testing"

	"pingo/internal/geo"
	"pingo/internal/profile"
)

const testLink = "vless://11111111-2222-3333-4444-555555555555@203.0.113.5:443?security=reality&sni=example.com&pbk=Z84J2IelR9ch3k8VtlVhhs5ycBUlXA7wHBWcBLjzwBk&fp=chrome&type=tcp&flow=xtls-rprx-vision#test"

func TestBuildConfigGlobal(t *testing.T) {
	p, err := profile.Parse(testLink)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := buildConfig(p, Options{Mux: true}, "Ethernet", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := startXrayNoStart(cfg); err != nil {
		t.Fatal(err)
	}
}

// PINGO_GEO_DIR=<dir> downloads the Iran rules there (if needed) and builds a Bypass Iran config.
func TestBuildConfigBypassIran(t *testing.T) {
	dir := os.Getenv("PINGO_GEO_DIR")
	if dir == "" {
		t.Skip("set PINGO_GEO_DIR")
	}
	if _, err := geo.Update(context.Background(), http.DefaultClient, dir, false); err != nil {
		t.Fatal(err)
	}
	os.Setenv("xray.location.asset", dir)
	p, _ := profile.Parse(testLink)
	cfg, err := buildConfig(p, Options{Mode: ModeBypassIran}, "Ethernet", true)
	if err != nil {
		t.Fatal(err)
	}
	var m0, m1 runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m0)
	x, err := startXrayNoStart(cfg)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&m1)
	t.Logf("heap with Iran rules loaded: +%.1f MB", float64(m1.HeapAlloc-m0.HeapAlloc)/(1<<20))
	runtime.KeepAlive(x)
}
