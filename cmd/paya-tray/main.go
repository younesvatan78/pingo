// paya-tray is Paya's notification-area icon. It is small and always running; the window
// (Paya.exe, which carries WebView2) starts only when opened and exits when closed.
// Left click opens the window; right click shows the menu.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"fyne.io/systray"

	"paya/internal/api"
)

type status struct {
	State   string `json:"state"`
	Profile string `json:"profile"`
	Error   string `json:"error"`
	Mode    string `json:"mode"`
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
	systray.SetTitle("Paya")
	systray.SetIcon(t.iconOff)
	systray.SetTooltip("Paya")
	systray.SetOnTapped(openWindow)

	t.head = systray.AddMenuItem("Paya", "")
	t.head.Disable()
	t.subWarn = systray.AddMenuItem("", "Renew or top up the subscription with your provider")
	t.subWarn.Disable()
	t.subWarn.Hide()
	t.toggle = systray.AddMenuItem("Connect", "")
	systray.AddSeparator()
	t.global = systray.AddMenuItemCheckbox("All traffic through Paya", "", true)
	t.bypass = systray.AddMenuItemCheckbox("Iranian sites direct", "", false)
	systray.AddSeparator()
	t.open = systray.AddMenuItem("Open Paya", "")
	t.quit = systray.AddMenuItem("Hide this icon", "Paya stays connected; open Paya from the Start menu to get the icon back")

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
				}
				if json.Unmarshal(data, &s) == nil {
					t.update(func() { t.st, t.data, t.blocking = s.Status, s.Data, s.Blocking })
				}
			case "status":
				var s status
				if json.Unmarshal(data, &s) == nil {
					t.update(func() { t.st = s })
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
	icon, head, tip, toggle := "off", "Not connected", "Paya: not connected", "Connect"
	switch {
	case !t.service:
		head, tip = "Paya service is not running", "Paya: service not running"
		t.toggle.Disable()
	case t.st.State == "connected":
		icon, head, tip, toggle = "on", "Connected to "+t.st.Profile, "Paya: connected to "+t.st.Profile, "Disconnect"
	case t.st.State == "connecting":
		icon, head, tip, toggle = "wait", "Connecting…", "Paya: connecting", "Cancel"
	case t.st.State == "disconnecting":
		icon, head, tip = "wait", "Disconnecting…", "Paya: disconnecting"
	case t.blocking:
		icon, head, tip, toggle = "wait", "Internet blocked until Paya reconnects", "Paya: blocking until reconnected", "Turn off and unblock"
	case t.st.Error != "":
		head = "Not connected: " + shorten(t.st.Error, 60)
	}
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
	if len(tip) > 120 {
		tip = tip[:120]
	}
	systray.SetTooltip(tip)
	t.head.SetTitle(head)
	t.toggle.SetTitle(toggle)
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

// openWindow starts Paya.exe from the tray's own folder; the window's single-instance
// lock brings an already open window to the front instead.
func openWindow() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), "Paya.exe"))
	if cmd.Start() == nil {
		go cmd.Wait()
	}
}
