package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"pingo/internal/procinfo"
)

func TestTracker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	tr := Open(path)
	chrome := procinfo.App{Key: `c:\chrome.exe`, Name: "Google Chrome"}
	upd := procinfo.App{Key: "svc:wuauserv", Name: "Windows Update"}
	tr.AddApp(chrome, false, 100, 5000)
	tr.AddApp(chrome, true, 10, 900) // an Iranian site: direct
	tr.AddApp(upd, false, 50, 90000)
	tr.AddVPN(200, 95500) // server side: the apps' 150/95000 plus Pingo's own 50/500

	r := tr.Report(0)
	if len(r.Apps) != 2 || r.Apps[0].Name != "Windows Update" {
		t.Fatalf("order: %+v", r.Apps)
	}
	if c := r.Apps[1].Counts; c.VPNDown != 5000 || c.DirectDown != 900 || c.DirectUp != 10 {
		t.Fatalf("chrome: %+v", c)
	}
	if r.PingoUp != 50 || r.PingoDown != 500 || r.VPNDown != 95500 {
		t.Fatalf("totals: %+v", r)
	}

	// Saved and loaded back.
	if err := tr.Save(); err != nil {
		t.Fatal(err)
	}
	again := Open(path).Report(0)
	if again.VPNDown != 95500 || len(again.Apps) != 2 || !again.Since.Equal(r.Since) {
		t.Fatalf("reloaded: %+v", again)
	}

	// The total never shows less than the programs' sum.
	tr.AddApp(chrome, false, 0, 10000)
	if r := tr.Report(0); r.VPNDown != 105000 || r.PingoDown != 0 {
		t.Fatalf("clamp: %+v", r)
	}

	if err := tr.Reset(); err != nil {
		t.Fatal(err)
	}
	if r := Open(path).Report(0); len(r.Apps) != 0 || r.VPNDown != 0 {
		t.Fatalf("after reset: %+v", r)
	}
}

// Pingo's own connections are part of its share, not a program of their own.
func TestSelfInPingoShare(t *testing.T) {
	tr := Open(filepath.Join(t.TempDir(), "u.json"))
	tr.AddApp(procinfo.App{Key: "/usr/bin/curl", Name: "curl"}, false, 10, 1000)
	tr.AddApp(procinfo.Self, false, 5, 200)
	tr.AddVPN(20, 1300)
	r := tr.Report(0)
	if len(r.Apps) != 1 || r.PingoDown != 300 || r.PingoUp != 10 {
		t.Fatalf("%+v", r)
	}
}

// Days: today, the last week, everything; old days are added together but still counted.
func TestDays(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.json")
	tr := Open(path)
	clock := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	tr.now = func() time.Time { return clock }
	tr.since = clock
	app := procinfo.App{Key: "a", Name: "A"}
	for range 120 { // 1 MB a day for 120 days
		tr.AddApp(app, false, 0, 1000)
		tr.AddVPN(0, 1000)
		clock = clock.AddDate(0, 0, 1)
	}
	clock = clock.AddDate(0, 0, -1) // the last day counted is today
	for _, c := range []struct {
		n    int
		want int64
	}{{1, 1000}, {7, 7000}, {30, 30000}, {0, 120000}} {
		if r := tr.Report(c.n); r.VPNDown != c.want || r.Apps[0].VPNDown != c.want {
			t.Errorf("last %d days: %d, want %d", c.n, r.VPNDown, c.want)
		}
	}
	if r := tr.Report(7); !r.Since.Equal(time.Date(2026, 4, 24, 0, 0, 0, 0, time.Local)) {
		t.Errorf("since: %v", r.Since)
	}
	if err := tr.Save(); err != nil {
		t.Fatal(err)
	}
	if len(tr.days) != keepDays+1 {
		t.Errorf("%d days kept", len(tr.days))
	}
	again := Open(path)
	again.now = tr.now
	if r := again.Report(0); r.VPNDown != 120000 {
		t.Errorf("reloaded: %d", r.VPNDown)
	}
	if r := again.Report(30); r.VPNDown != 30000 {
		t.Errorf("reloaded, 30 days: %d", r.VPNDown)
	}
}

// A file from the first version (one total) still loads.
func TestOpenVersion1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "u.json")
	os.WriteFile(path, []byte(`{"since":"2026-12-13T09:47:00Z","vpnUp":5,"vpnDown":500,"apps":[{"key":"a","name":"A","vpnUp":4,"vpnDown":400}]}`), 0o644)
	r := Open(path).Report(0)
	if r.VPNDown != 500 || len(r.Apps) != 1 || r.Apps[0].VPNDown != 400 || r.PingoDown != 100 {
		t.Fatalf("%+v", r)
	}
}
