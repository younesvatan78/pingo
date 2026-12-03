// paya-tray is Paya's notification-area icon. It is small and always running; the window
// (Paya.exe, which carries WebView2) starts only when opened and exits when closed.
// Left click opens the window; right click shows the menu.
package main

import (
	"context"
	"encoding/json"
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

type tray struct {
	mu       sync.Mutex
	st       status
	set      settings
	service  bool
	icon     string
	head     *systray.MenuItem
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
		return
	}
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
			on := t.st.State == "connected" || t.st.State == "connecting"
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
					Status status `json:"status"`
					Data   struct {
						Settings settings `json:"settings"`
					} `json:"data"`
				}
				if json.Unmarshal(data, &s) == nil {
					t.update(func() { t.st, t.set = s.Status, s.Data.Settings })
				}
			case "status":
				var s status
				if json.Unmarshal(data, &s) == nil {
					t.update(func() { t.st = s })
				}
			case "data":
				var d struct {
					Settings settings `json:"settings"`
				}
				if json.Unmarshal(data, &d) == nil {
					t.update(func() { t.set = d.Settings })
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
	if t.set.Mode == "bypass-iran" {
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
