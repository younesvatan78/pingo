// pingo-tray is Pingo's notification-area icon. It is small and always running; the window
// (Pingo.exe, which carries WebView2) starts only when opened and exits when closed.
// Left click opens the window; right click shows the menu.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"fyne.io/systray"

	"pingo/internal/api"
)

type status struct {
	State   string    `json:"state"`
	Profile string    `json:"profile"`
	Error   string    `json:"error"`
	Mode    string    `json:"mode"`
	Since   time.Time `json:"since"`
	Latency int64     `json:"latency"` // nanoseconds
	Up      int64     `json:"up"`
	Down    int64     `json:"down"`
}

type settings struct {
	Mode string `json:"mode"`
}

type svcData struct {
	Settings settings `json:"settings"`
	Subs     []struct {
		Name string `json:"name"`
		Info *struct {
			Upload   int64     `json:"upload"`
			Download int64     `json:"download"`
			Total    int64     `json:"total"`
			Expire   time.Time `json:"expire"`
		} `json:"info"`
	} `json:"subscriptions"`
}

// subWarning describes the most urgent subscription problem (expiring within 3 days, or
// 90% of the data used), or "" when there is none.
func (d svcData) subWarning() string {
	for _, sub := range d.Subs {
		i := sub.Info
		if i == nil {
			continue
		}
		if i.Expire.Year() > 2000 {
			days := int(time.Until(i.Expire).Hours()/24 + 0.999)
			switch {
			case days <= 0:
				return sub.Name + ": expired"
			case days == 1:
				return sub.Name + ": 1 day left"
			case days <= 3:
				return fmt.Sprintf("%s: %d days left", sub.Name, days)
			}
		}
		if i.Total > 0 && float64(i.Upload+i.Download) >= 0.9*float64(i.Total) {
			return fmt.Sprintf("%s: %d%% of data used", sub.Name, (i.Upload+i.Download)*100/i.Total)
		}
	}
	return ""
}

type tray struct {
	mu       sync.Mutex
	st       status
	data     svcData
	blocking bool
	service  bool
	icon     string
	head     *systray.MenuItem
	subWarn  *systray.MenuItem
	toggle   *systray.MenuItem
	global   *systray.MenuItem
	bypass   *systray.MenuItem
	open     *systray.MenuItem
	quit     *systray.MenuItem
	iconOn   []byte
	iconOff  []byte
	iconWait []byte

	updItem  *systray.MenuItem
	updReady string // version of a downloaded update, "" if none
	updShown string

	// Live speed for the hover summary, from the once-a-second counters.
	last     status
	lastAt   time.Time
	upRate   float64
	downRate float64
}

func main() {
	if !singleInstance() {
		log.Print("another tray is already running; exiting")
		return
	}
	log.Print("tray starting")
	t := &tray{iconOn: iconOn(), iconOff: iconOff(), iconWait: iconConnecting()}
	systray.Run(t.ready, func() {})
}

func (t *tray) ready() {
	systray.SetTitle("Pingo")
	systray.SetIcon(t.iconOff)
	systray.SetTooltip("Pingo")
	systray.SetOnTapped(openWindow)

	t.head = systray.AddMenuItem("Pingo", "")
	t.head.Disable()
	t.subWarn = systray.AddMenuItem("", "Renew or top up the subscription with your provider")
	t.subWarn.Disable()
	t.subWarn.Hide()
	t.toggle = systray.AddMenuItem("Connect", "")
	t.updItem = systray.AddMenuItem("", "Installs the new version; the VPN reconnects by itself")
	t.updItem.Hide()
	systray.AddSeparator()
	t.global = systray.AddMenuItemCheckbox("All via VPN", "", true)
	t.bypass = systray.AddMenuItemCheckbox("All but Iranian sites", "", false)
	systray.AddSeparator()
	t.open = systray.AddMenuItem("Open Pingo", "")
	t.quit = systray.AddMenuItem("Hide this icon", "Pingo stays connected; open Pingo from your apps menu to get the icon back")

	go t.clicks()
	go t.watch()
}

func (t *tray) clicks() {
	for {
		select {
		case <-t.toggle.ClickedCh:
			t.mu.Lock()
			on := t.st.State == "connected" || t.st.State == "connecting" || t.blocking
			t.mu.Unlock()
			if on {
				go call("disconnect", nil)
			} else {
				go call("connect", map[string]string{"id": ""})
			}
		case <-t.global.ClickedCh:
			go call("updateSettings", map[string]any{"mode": "global"})
		case <-t.bypass.ClickedCh:
			go call("updateSettings", map[string]any{"mode": "bypass-iran"})
		case <-t.updItem.ClickedCh:
			t.updItem.Disable()
			t.updItem.SetTitle("Updating…")
			go call("installUpdate", nil)
		case <-t.open.ClickedCh:
			openWindow()
		case <-t.quit.ClickedCh:
			systray.Quit()
			return
		}
	}
}

// watch follows the service's event stream for as long as the tray runs.
func (t *tray) watch() {
	ctx := context.Background()
	for {
		conn, err := api.Dial(ctx)
		if err != nil {
			t.update(func() { t.service = false })
			time.Sleep(3 * time.Second)
			continue
		}
		t.update(func() { t.service = true })
		api.Watch(ctx, conn, func(ev string, data json.RawMessage) {
			switch ev {
			case "state":
				var s struct {
					Status   status  `json:"status"`
					Data     svcData `json:"data"`
					Blocking bool    `json:"blocking"`
					Update   *struct {
						Version string `json:"version"`
						Ready   bool   `json:"ready"`
					} `json:"update"`
				}
				if json.Unmarshal(data, &s) == nil {
					ready := ""
					if s.Update != nil && s.Update.Ready {
						ready = s.Update.Version
					}
					t.update(func() { t.st, t.data, t.blocking, t.updReady = s.Status, s.Data, s.Blocking, ready })
				}
			case "status":
				var s status
				if json.Unmarshal(data, &s) == nil {
					t.update(func() { t.sample(s); t.st = s })
				}
			case "data":
				var d svcData
				if json.Unmarshal(data, &d) == nil {
					t.update(func() { t.data = d })
				}
			}
		})
		t.update(func() { t.service = false })
		time.Sleep(time.Second)
	}
}

// update applies a change and redraws the icon and menu. Status arrives every second
// while connected, so the icon is only replaced when it actually changes.
func (t *tray) update(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f()
	icon, head, toggle := "off", "Not connected", "Connect"
	switch {
	case !t.service:
		head = "Pingo service is not running"
		t.toggle.Disable()
	case t.st.State == "connected":
		icon, head, toggle = "on", "Connected to "+t.st.Profile, "Disconnect"
	case t.st.State == "connecting":
		icon, head, toggle = "wait", "Connecting…", "Cancel"
	case t.st.State == "disconnecting":
		icon, head = "wait", "Disconnecting…"
	case t.blocking:
		icon, head, toggle = "wait", "Internet blocked until Pingo reconnects", "Turn off and unblock"
	case t.st.Error != "":
		head = "Not connected: " + shorten(t.st.Error, 60)
	}
	tip := t.summary()
	if t.service {
		t.toggle.Enable()
	}
	if icon != t.icon {
		t.icon = icon
		switch icon {
		case "on":
			systray.SetIcon(t.iconOn)
		case "wait":
			systray.SetIcon(t.iconWait)
		default:
			systray.SetIcon(t.iconOff)
		}
	}
	systray.SetTooltip(fitTip(tip))
	t.head.SetTitle(head)
	t.toggle.SetTitle(toggle)
	if t.updReady != "" && t.service {
		if t.updShown != t.updReady {
			t.updShown = t.updReady
			t.updItem.SetTitle("Update to Pingo " + t.updReady)
			t.updItem.Enable()
		}
		t.updItem.Show()
	} else {
		t.updShown = ""
		t.updItem.Hide()
	}
	if w := t.data.subWarning(); w != "" {
		t.subWarn.SetTitle(w)
		t.subWarn.Show()
	} else {
		t.subWarn.Hide()
	}
	if t.data.Settings.Mode == "bypass-iran" {
		t.global.Uncheck()
		t.bypass.Check()
	} else {
		t.global.Check()
		t.bypass.Uncheck()
	}
}

// sample turns the cumulative counters into smoothed bytes per second.
func (t *tray) sample(s status) {
	now := time.Now()
	if s.State != "connected" {
		t.upRate, t.downRate, t.lastAt = 0, 0, time.Time{}
		return
	}
	if !t.lastAt.IsZero() && t.last.Since.Equal(s.Since) {
		if dt := now.Sub(t.lastAt).Seconds(); dt > 0.4 {
			up := math.Max(0, float64(s.Up-t.last.Up)/dt)
			down := math.Max(0, float64(s.Down-t.last.Down)/dt)
			t.upRate = 0.4*t.upRate + 0.6*up
			t.downRate = 0.4*t.downRate + 0.6*down
		}
	}
	t.last, t.lastAt = s, now
}

// summary is what shows when the pointer rests on the tray icon: the state, the server,
// live speed and ping, the route, and any subscription warning.
func (t *tray) summary() string {
	route := "All via VPN"
	if t.data.Settings.Mode == "bypass-iran" {
		route = "All but Iranian sites"
	}
	var lines []string
	switch {
	case !t.service:
		lines = []string{"Pingo: service not running"}
	case t.st.State == "connected":
		lines = []string{
			"Pingo: connected",
			shorten(plainName(t.st.Profile), 40),
			fmt.Sprintf("↓ %s   ↑ %s   %d ms", rate(t.downRate), rate(t.upRate), t.st.Latency/1e6),
			route + "   " + elapsed(time.Since(t.st.Since)),
		}
	case t.st.State == "connecting":
		lines = []string{"Pingo: connecting…", route}
	case t.st.State == "disconnecting":
		lines = []string{"Pingo: disconnecting…"}
	case t.blocking:
		lines = []string{"Pingo: internet blocked", "Reconnecting…"}
	case t.st.Error != "":
		lines = []string{"Pingo: not connected", shorten(t.st.Error, 60)}
	default:
		lines = []string{"Pingo: not connected", route}
	}
	if w := t.data.subWarning(); w != "" && t.service {
		lines = append(lines, "⚠ "+shorten(w, 40))
	}
	return fitTooltip(lines, route)
}

// fitTooltip joins the lines within the 127 characters a Windows tooltip shows, dropping the
// route line first so a subscription warning at the end is not cut off.
func fitTooltip(lines []string, route string) string {
	out := strings.Join(lines, "\n")
	if len(utf16.Encode([]rune(out))) <= 127 {
		return out
	}
	kept := lines[:0:0]
	for _, l := range lines {
		if !strings.HasPrefix(l, route) {
			kept = append(kept, l)
		}
	}
	return strings.Join(kept, "\n")
}

// plainName drops flag emoji wherever they are: Windows tooltips show them as two letters.
func plainName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r >= 0x1F1E6 && r <= 0x1F1FF {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func rate(bps float64) string {
	switch {
	case bps >= 1<<20:
		return fmt.Sprintf("%.1f MB/s", bps/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%.0f KB/s", bps/(1<<10))
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func elapsed(d time.Duration) string {
	d = d.Round(time.Second)
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// fitTip keeps the tooltip within Windows' 128 UTF-16 units, terminator included; the
// systray library copies longer text without a terminator.
func fitTip(s string) string {
	n := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if n+w > 126 {
			return s[:i] + "…"
		}
		n += w
	}
	return s
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func call(method string, params any) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := api.Dial(ctx)
	if err != nil {
		return
	}
	cl := api.NewClient(conn)
	defer cl.Close()
	cl.Call(ctx, method, params, nil)
}

// openWindow starts the window (Pingo.exe, or pingo on Linux) from the tray's own folder;
// the window's single-instance lock brings an already open window to the front instead.
func openWindow() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), windowExe))
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
