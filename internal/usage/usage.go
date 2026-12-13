// Package usage keeps how much data each program sent and received through Pingo since the
// user last reset it, day by day, split into traffic that went through the VPN (what a
// subscription counts) and traffic that went directly (Iranian sites in that mode).
package usage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"pingo/internal/procinfo"
)

// Counts are bytes; Up is from the computer, Down to it.
type Counts struct {
	VPNUp      int64 `json:"vpnUp"`
	VPNDown    int64 `json:"vpnDown"`
	DirectUp   int64 `json:"directUp,omitempty"`
	DirectDown int64 `json:"directDown,omitempty"`
}

func (c *Counts) add(o Counts) {
	c.VPNUp += o.VPNUp
	c.VPNDown += o.VPNDown
	c.DirectUp += o.DirectUp
	c.DirectDown += o.DirectDown
}

// App is one program's usage.
type App struct {
	procinfo.App
	Counts
}

// Report is what the window shows.
type Report struct {
	// Since is when the report starts: the first day asked for, or the last reset.
	Since time.Time `json:"since"`
	// VPNUp/VPNDown are everything that went through the VPN server, as the server counts
	// it: the programs' traffic plus Pingo's own (DNS lookups and connection checks).
	VPNUp   int64 `json:"vpnUp"`
	VPNDown int64 `json:"vpnDown"`
	// PingoUp/PingoDown are Pingo's own share of it.
	PingoUp   int64 `json:"pingoUp"`
	PingoDown int64 `json:"pingoDown"`
	Apps      []App `json:"apps"` // most VPN data first
}

// Days are kept one by one for keepDays; older ones are added together into one.
const (
	keepDays = 92
	olderKey = "0000-00-00" // sorts before every day
	dayFmt   = "2006-01-02"
)

type day struct {
	VPN  Counts          `json:"vpn"` // VPNUp/VPNDown only: the server-side total
	Apps map[string]*App `json:"apps"`
}

// Tracker is safe for concurrent use.
type Tracker struct {
	path string
	now  func() time.Time

	mu    sync.Mutex
	since time.Time
	days  map[string]*day // by local date
	dirty bool
}

type file struct {
	Version int             `json:"version"`
	Since   time.Time       `json:"since"`
	Days    map[string]*day `json:"days"`
	// Version 1: one total since Since.
	VPNUp   int64 `json:"vpnUp,omitempty"`
	VPNDown int64 `json:"vpnDown,omitempty"`
	Apps    []App `json:"apps,omitempty"`
}

// Open loads the usage saved at path, or starts counting now.
func Open(path string) *Tracker {
	t := &Tracker{path: path, now: time.Now, days: map[string]*day{}}
	t.since = t.now().UTC()
	b, err := os.ReadFile(path)
	if err != nil {
		return t
	}
	var f file
	if json.Unmarshal(b, &f) != nil || f.Since.IsZero() {
		return t
	}
	t.since = f.Since
	if f.Version >= 2 {
		for k, d := range f.Days {
			if d.Apps == nil {
				d.Apps = map[string]*App{}
			}
			t.days[k] = d
		}
		return t
	}
	d := t.day(f.Since.Local().Format(dayFmt))
	d.VPN = Counts{VPNUp: f.VPNUp, VPNDown: f.VPNDown}
	for i := range f.Apps {
		a := f.Apps[i]
		d.Apps[a.Key] = &a
	}
	return t
}

func (t *Tracker) day(k string) *day {
	d := t.days[k]
	if d == nil {
		d = &day{Apps: map[string]*App{}}
		t.days[k] = d
	}
	return d
}

func (t *Tracker) today() *day { return t.day(t.now().Format(dayFmt)) }

// AddApp adds one program's traffic.
func (t *Tracker) AddApp(app procinfo.App, direct bool, up, down int64) {
	if up == 0 && down == 0 {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	d := t.today()
	a := d.Apps[app.Key]
	if a == nil {
		a = &App{App: app}
		d.Apps[app.Key] = a
	} else if app.Name != "" {
		a.App = app // keep the latest name (a service's display name can change)
	}
	if direct {
		a.DirectUp += up
		a.DirectDown += down
	} else {
		a.VPNUp += up
		a.VPNDown += down
	}
	t.dirty = true
}

// AddVPN adds to the total that went through the VPN server.
func (t *Tracker) AddVPN(up, down int64) {
	if up == 0 && down == 0 {
		return
	}
	t.mu.Lock()
	d := t.today()
	d.VPN.VPNUp += up
	d.VPN.VPNDown += down
	t.dirty = true
	t.mu.Unlock()
}

// Report returns the usage of the last n days, today included; n <= 0 is everything since
// the last reset.
func (t *Tracker) Report(n int) Report {
	t.mu.Lock()
	defer t.mu.Unlock()
	from, since := "", t.since
	if n > 0 {
		now := t.now()
		start := time.Date(now.Year(), now.Month(), now.Day()-(n-1), 0, 0, 0, 0, now.Location())
		from = start.Format(dayFmt)
		if start.After(since) {
			since = start
		}
	}
	r := Report{Since: since}
	var vpn Counts
	apps := map[string]*App{}
	for k, d := range t.days {
		if k < from {
			continue
		}
		vpn.add(d.VPN)
		for key, a := range d.Apps {
			s := apps[key]
			if s == nil {
				s = &App{App: a.App}
				apps[key] = s
			}
			s.Counts.add(a.Counts)
		}
	}
	r.VPNUp, r.VPNDown = vpn.VPNUp, vpn.VPNDown
	var appsUp, appsDown int64
	for _, a := range apps {
		if a.Key == procinfo.Self.Key {
			continue // shown in Pingo's own share, the remainder below
		}
		r.Apps = append(r.Apps, *a)
		appsUp += a.VPNUp
		appsDown += a.VPNDown
	}
	// The server-side total also carries Pingo's own lookups and checks. The two are
	// counted at slightly different moments, so never show a negative remainder, and
	// never a total smaller than its parts.
	r.PingoUp, r.PingoDown = max(r.VPNUp-appsUp, 0), max(r.VPNDown-appsDown, 0)
	r.VPNUp, r.VPNDown = max(r.VPNUp, appsUp), max(r.VPNDown, appsDown)
	sort.Slice(r.Apps, func(i, j int) bool {
		a, b := r.Apps[i], r.Apps[j]
		if av, bv := a.VPNUp+a.VPNDown, b.VPNUp+b.VPNDown; av != bv {
			return av > bv
		}
		if ad, bd := a.DirectUp+a.DirectDown, b.DirectUp+b.DirectDown; ad != bd {
			return ad > bd
		}
		return a.Key < b.Key
	})
	return r
}

// Reset starts counting again from now.
func (t *Tracker) Reset() error {
	t.mu.Lock()
	t.since, t.days, t.dirty = t.now().UTC(), map[string]*day{}, true
	t.mu.Unlock()
	return t.Save()
}

// prune adds days older than keepDays together, to keep the file small.
func (t *Tracker) prune() {
	now := t.now()
	cut := time.Date(now.Year(), now.Month(), now.Day()-(keepDays-1), 0, 0, 0, 0, now.Location()).Format(dayFmt)
	for k, d := range t.days {
		if k >= cut || k == olderKey {
			continue
		}
		o := t.day(olderKey)
		o.VPN.add(d.VPN)
		for key, a := range d.Apps {
			s := o.Apps[key]
			if s == nil {
				s = &App{App: a.App}
				o.Apps[key] = s
			}
			s.Counts.add(a.Counts)
		}
		delete(t.days, k)
	}
}

// Save writes the usage to disk if it changed.
func (t *Tracker) Save() error {
	t.mu.Lock()
	if !t.dirty {
		t.mu.Unlock()
		return nil
	}
	t.prune()
	b, err := json.Marshal(file{Version: 2, Since: t.since, Days: t.days})
	t.dirty = false
	t.mu.Unlock()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.path), 0o755); err != nil {
		return err
	}
	tmp := t.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, t.path)
}
