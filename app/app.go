package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/runtime"

	"pingo/internal/api"
	"pingo/internal/version"
)

// App is the bridge between the window and the Pingo service. It holds no state of its own:
// everything comes from the service, so closing the window never affects the tunnel.
type App struct {
	ctx context.Context

	mu   sync.Mutex
	cl   *api.Client
	link string // what a pingo:// link carried, until the page takes it
}

// TakeLink returns, once, what the pingo:// link that opened the window carried ("" if
// none). Links that arrive while the window is open come as a "link" event instead.
func (a *App) TakeLink() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.link
	a.link = ""
	return l
}

func NewApp() *App { return &App{} }

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	go a.watchLoop()
	go ensureTray()
}

// watchLoop keeps a live event stream from the service and forwards it to the page as
// "state", "status" and "data" events, plus "service" (true/false) for reachability.
func (a *App) watchLoop() {
	for a.ctx.Err() == nil {
		conn, err := api.Dial(a.ctx)
		if err != nil {
			runtime.EventsEmit(a.ctx, "service", false)
			sleep(a.ctx, 2*time.Second)
			continue
		}
		runtime.EventsEmit(a.ctx, "service", true)
		api.Watch(a.ctx, conn, func(ev string, data json.RawMessage) {
			runtime.EventsEmit(a.ctx, ev, data)
		})
		runtime.EventsEmit(a.ctx, "service", false)
		sleep(a.ctx, time.Second)
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// call runs one API method, (re)connecting to the service as needed.
func (a *App) call(timeout time.Duration, method string, params, out any) error {
	a.mu.Lock()
	cl := a.cl
	if cl != nil {
		select {
		case <-cl.Done():
			cl = nil
		default:
		}
	}
	if cl == nil {
		conn, err := api.Dial(a.ctx)
		if err != nil {
			a.mu.Unlock()
			return errors.New("the Pingo service is not running. Reinstall Pingo or start the service from Windows Services.")
		}
		cl = api.NewClient(conn)
		a.cl = cl
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(a.ctx, timeout)
	defer cancel()
	return cl.Call(ctx, method, params, out)
}

// State returns the full state (status, servers, subscriptions, settings).
func (a *App) State() (json.RawMessage, error) {
	var raw json.RawMessage
	err := a.call(5*time.Second, "state", nil, &raw)
	return raw, err
}

func (a *App) Connect(id string) error {
	return a.call(60*time.Second, "connect", map[string]string{"id": id}, nil)
}

func (a *App) Disconnect() error { return a.call(20*time.Second, "disconnect", nil, nil) }

func (a *App) Select(id string) error {
	return a.call(5*time.Second, "select", map[string]string{"id": id}, nil)
}

// Add takes whatever was pasted: a subscription URL, or one or more share links.
func (a *App) Add(text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", errors.New("paste a link or a subscription address first")
	}
	if isSubscriptionURL(text) {
		if err := a.call(60*time.Second, "addSubscription", map[string]string{"url": text}, nil); err != nil {
			return "", err
		}
		return "Subscription added", nil
	}
	var r struct {
		Added   int      `json:"added"`
		Skipped []string `json:"skipped"`
	}
	if err := a.call(10*time.Second, "addLinks", map[string]string{"text": text}, &r); err != nil {
		return "", err
	}
	msg := "Added 1 server"
	if r.Added != 1 {
		msg = fmt.Sprintf("Added %d servers", r.Added)
	}
	if len(r.Skipped) > 0 {
		msg += fmt.Sprintf(", skipped %d that could not be read", len(r.Skipped))
	}
	return msg, nil
}

func isSubscriptionURL(text string) bool {
	if strings.ContainsAny(text, "\n ") {
		return false
	}
	u, err := url.Parse(text)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func (a *App) Refresh(id string) error {
	return a.call(90*time.Second, "refreshSubscription", map[string]string{"id": id}, nil)
}

func (a *App) Delete(id string) error {
	return a.call(10*time.Second, "delete", map[string]string{"id": id}, nil)
}

func (a *App) TestAll() error { return a.call(90*time.Second, "testLatency", nil, nil) }

func (a *App) SetMux(on bool) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"mux": on}, nil)
}

func (a *App) SetAutoConnect(on bool) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"autoConnect": on}, nil)
}

func (a *App) SetDoH(u string) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"doh": u}, nil)
}

// SetMode switches routing: "global" or "bypass-iran". A live connection reconnects.
func (a *App) SetMode(mode string) error {
	return a.call(10*time.Second, "updateSettings", map[string]any{"mode": mode}, nil)
}

func (a *App) SetAutoSwitch(on bool) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"autoSwitch": on}, nil)
}

// SetIranDNS takes resolvers separated by commas or spaces; empty restores the defaults.
func (a *App) SetIranDNS(text string) error {
	list := strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' })
	if list == nil {
		list = []string{}
	}
	return a.call(5*time.Second, "updateSettings", map[string]any{"iranDns": list}, nil)
}

func (a *App) UpdateRules() error { return a.call(3*time.Minute, "updateRules", nil, nil) }

// Logs returns the end of the service log, oldest line first.
func (a *App) Logs() ([]string, error) {
	var lines []string
	err := a.call(5*time.Second, "logs", nil, &lines)
	return lines, err
}

// SetLang keeps the window's language ("en" or "fa") with the service's settings.
func (a *App) SetLang(lang string) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"lang": lang}, nil)
}

// SetSeenVersion records that the news of version v was shown.
func (a *App) SetSeenVersion(v string) error {
	return a.call(5*time.Second, "updateSettings", map[string]any{"seenVersion": v}, nil)
}

func (a *App) SetKillSwitch(on bool) error {
	return a.call(10*time.Second, "updateSettings", map[string]any{"killSwitch": on}, nil)
}

// InstallUpdate installs the downloaded update. The service restarts during it, so the
// call may end with the connection dropping; that is expected.
func (a *App) InstallUpdate() error { return a.call(30*time.Second, "installUpdate", nil, nil) }

// CheckUpdate looks for a newer Pingo now (and downloads it).
func (a *App) CheckUpdate() error { return a.call(10*time.Minute, "checkUpdate", nil, nil) }

// Usage is data use per program over the last days (today included; 0 = since the last
// reset), as usage.Report.
func (a *App) Usage(days int) (json.RawMessage, error) {
	var raw json.RawMessage
	err := a.call(5*time.Second, "usage", map[string]int{"days": days}, &raw)
	return raw, err
}

func (a *App) ResetUsage() error { return a.call(5*time.Second, "resetUsage", nil, nil) }

// Version is the Pingo version this window was built as.
func (a *App) Version() string { return version.Version }
