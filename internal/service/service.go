// Package service is the Pingo background service: it owns the tunnel engine and the data
// store, keeps subscriptions fresh, and answers the window over the local API.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"pingo/internal/api"
	"pingo/internal/engine"
	"pingo/internal/geo"
	"pingo/internal/killswitch"
	"pingo/internal/store"
	"pingo/internal/subscription"
	"pingo/internal/update"
	"pingo/internal/usage"
	"pingo/internal/version"
)

// UpgradeMarker, in the data folder, tells the next start that the service was stopped
// for an upgrade, so it reconnects if it was connected.
const UpgradeMarker = "upgrading"

const (
	defaultSubInterval = 12 * time.Hour
	subCheckEvery      = 15 * time.Minute

	healthEvery = 15 * time.Second // while connected, check the server this often
	healthFails = 3                // consecutive failures before switching servers
)

// Service wires the engine, the store and the API together.
type Service struct {
	log   *slog.Logger
	store *store.Store
	eng   *engine.Engine
	api   *api.Server

	dataDir string
	geoDir  string // Iran rules for Bypass Iran mode
	logPath string

	connectMu sync.Mutex // one connect/disconnect at a time
	subMu     sync.Mutex // one subscription refresh at a time
	testMu    sync.Mutex // one latency sweep at a time
	geoMu     sync.Mutex // one rules download at a time

	currentMu sync.Mutex
	current   string // server ID of the live connection

	// wantOn is the user's intent: connected. It stays true through server switches,
	// failovers and crashes, and only an explicit disconnect (or a failed connect the user
	// started) clears it. The kill switch blocks while wantOn and the tunnel is down.
	wantOn      atomic.Bool
	blocking    atomic.Bool
	lastAttempt atomic.Int64 // unix seconds of the last automatic reconnect attempt

	checkMu sync.Mutex // one update check at a time
	updMu   sync.Mutex
	upd     *update.Release // a newer version, once found; Ready once downloaded
	updDir  string

	usage *usage.Tracker // data use per program
}

// State is what the window renders: the tunnel status plus servers, subscriptions, settings.
type State struct {
	Status engine.Status `json:"status"`
	Data   store.Data    `json:"data"`
	Rules  time.Time     `json:"rulesUpdatedAt"` // Iran rules download time; zero if none yet
	// Blocking: the kill switch is holding internet access until Pingo reconnects.
	Blocking bool `json:"blocking"`
	// Update: a newer Pingo, if one was found.
	Update *update.Release `json:"update,omitempty"`
}

func New(dataDir string, log *slog.Logger) (*Service, error) {
	st, err := store.Open(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open data: %w", err)
	}
	s := &Service{log: log, store: st, api: api.NewServer(), dataDir: dataDir,
		geoDir: filepath.Join(dataDir, "geo"), logPath: filepath.Join(dataDir, "logs", "service.log"),
		updDir: filepath.Join(dataDir, "updates")}
	// xray looks up geosite.dat / geoip.dat here.
	os.Setenv("xray.location.asset", s.geoDir)
	s.eng = engine.New(log, func(es engine.Status) { s.api.Publish("status", es) })
	s.usage = usage.Open(filepath.Join(dataDir, "usage.json"))
	s.eng.SetUsage(s.usage)
	s.routes()
	return s, nil
}

// Run serves until ctx ends, then disconnects cleanly.
func (s *Service) Run(ctx context.Context) error {
	ln, err := api.Listen()
	if err != nil {
		return fmt.Errorf("listen: %w", err)
	}
	go func() { <-ctx.Done(); ln.Close() }()
	go s.statsLoop(ctx)
	go s.subscriptionLoop(ctx)
	go s.healthLoop(ctx)
	go s.updateLoop(ctx)
	go s.usageSaveLoop(ctx)

	// A marker that exists only while the service runs: finding it at start means the last
	// run crashed. Then reconnect if it was connected, whatever the start-up setting says:
	// the user never asked to disconnect.
	marker := filepath.Join(s.dataDir, "running")
	_, statErr := os.Stat(marker)
	crashed := statErr == nil
	upgradeMarker := filepath.Join(s.dataDir, UpgradeMarker)
	upgraded := false
	if _, err := os.Stat(upgradeMarker); err == nil {
		upgraded = true // stopped only to be replaced: carry on as before
		os.Remove(upgradeMarker)
	}
	os.WriteFile(marker, nil, 0o600)
	defer os.Remove(marker)
	if upgraded {
		update.RestoreUserApps() // the installer closed the tray to replace it
	}

	// With the kill switch on, being connected at shutdown means "stay connected": the
	// filters are still in place, so reconnect rather than leave the computer offline.
	set := s.store.Snapshot().Settings
	if set.WasOn && (set.AutoConnect || crashed || upgraded || set.KillSwitch) {
		switch {
		case crashed:
			s.log.Warn("previous run ended unexpectedly; reconnecting")
		case upgraded:
			s.log.Info("restarted after an upgrade; reconnecting")
		}
		s.wantOn.Store(true)
		s.guard()
		go func() {
			s.connectMu.Lock()
			defer s.connectMu.Unlock()
			if err := s.connectLocked(ctx, "", ""); err != nil {
				s.log.Warn("reconnect at start failed; will retry", "err", err)
			}
		}()
	} else {
		s.guard() // removes filters left from an earlier run, if any
	}
	err = s.api.Serve(ctx, ln)
	// Shutdown: remember whether we were connected (for auto-connect), then disconnect.
	on := s.eng.Status().State == engine.Connected
	s.store.UpdateSettings(func(set *store.Settings) { set.WasOn = on })
	s.eng.Stop()
	s.usage.Save() // after Stop, which counts what the last connection carried
	return err
}

func (s *Service) state() State {
	s.updMu.Lock()
	upd := s.upd
	s.updMu.Unlock()
	return State{Status: s.eng.Status(), Data: s.store.Snapshot(), Rules: geo.UpdatedAt(s.geoDir),
		Blocking: s.blocking.Load() && s.eng.Status().State != engine.Connected, Update: upd}
}

const (
	updateFirstCheck = 2 * time.Minute // not during start-up
	updateEvery      = 24 * time.Hour
)

// updateLoop looks for a newer Pingo once a day and downloads it in the background, so the
// window can offer a one-click update. Installing waits for the user.
func (s *Service) updateLoop(ctx context.Context) {
	if !strings.Contains(version.Version, ".") {
		return // development build
	}
	t := time.NewTimer(updateFirstCheck)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.checkUpdate(ctx); err != nil {
			s.log.Warn("update check failed", "err", err)
			t.Reset(time.Hour)
			continue
		}
		t.Reset(updateEvery)
	}
}

func (s *Service) checkUpdate(ctx context.Context) error {
	s.checkMu.Lock()
	defer s.checkMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	ch := update.New(&http.Client{Timeout: 5 * time.Minute})
	r, err := ch.Check(ctx, version.Version, update.Kind())
	if err != nil {
		return err
	}
	if r == nil {
		update.Clean(s.updDir, "")
		return nil
	}
	if r.Asset != "" {
		if err := ch.Download(ctx, r, s.updDir); err != nil {
			return fmt.Errorf("download %s: %w", r.Asset, err)
		}
		update.Clean(s.updDir, r.Asset)
	}
	s.updMu.Lock()
	changed := s.upd == nil || s.upd.Version != r.Version || s.upd.Ready != r.Ready
	s.upd = r
	s.updMu.Unlock()
	if changed {
		s.log.Info("update available", "version", r.Version, "ready", r.Ready)
		s.api.Publish("state", s.state())
	}
	return nil
}

func (s *Service) publishData() { s.api.Publish("data", s.store.Snapshot()) }

// statsLoop pushes live counters once a second, only while connected and a window watches.
func (s *Service) statsLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if s.api.Watchers() > 0 {
				if st := s.eng.Status(); st.State == engine.Connected {
					s.api.Publish("status", st)
				}
			}
		}
	}
}

func (s *Service) subscriptionLoop(ctx context.Context) {
	t := time.NewTicker(subCheckEvery)
	defer t.Stop()
	for {
		// Keep the Iran rules fresh once they are in use (they apply from the next connect).
		if s.store.Snapshot().Settings.Mode == engine.ModeBypassIran || geo.Ready(s.geoDir) {
			if err := s.updateRules(ctx, false); err != nil {
				s.log.Warn("Iran rules update failed", "err", err)
			}
		}
		for _, sub := range s.store.Snapshot().Subs {
			every := sub.UpdateInterval
			if every <= 0 {
				every = defaultSubInterval
			}
			if time.Since(sub.UpdatedAt) >= every {
				if err := s.refresh(ctx, sub.ID); err != nil {
					s.log.Warn("subscription update failed", "sub", sub.Name, "err", err)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// refresh fetches one subscription. While connected the fetch goes through the tunnel,
// which matters when the subscription host is filtered.
func (s *Service) refresh(ctx context.Context, subID string) error {
	s.subMu.Lock()
	defer s.subMu.Unlock()
	var url string
	for _, sub := range s.store.Snapshot().Subs {
		if sub.ID == subID {
			url = sub.URL
		}
	}
	if url == "" {
		return store.ErrNotFound
	}
	fctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	r, ferr := subscription.Fetch(fctx, nil, url)
	if ferr != nil && s.eng.Status().State != engine.Connected {
		// Not connected, and the direct fetch failed: the subscription host may be
		// filtered here. Try again through one of the servers we already have.
		if r2, err2 := s.fetchViaServer(ctx, url); err2 == nil {
			r, ferr = r2, nil
		} else {
			s.log.Warn("subscription fetch through a server failed too", "err", err2)
		}
	}
	err := s.store.ApplySubscription(subID, r, ferr)
	s.publishData()
	if ferr != nil {
		return ferr
	}
	return err
}

// connect is a connect the user asked for. If it fails, the user is told and nothing
// stays blocked: Pingo is simply not connected.
func (s *Service) connect(ctx context.Context, id string) error {
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	s.wantOn.Store(true)
	s.guard()
	err := s.connectLocked(ctx, id, "")
	if err != nil {
		s.wantOn.Store(false)
		s.guard()
	}
	return err
}

// disconnect is the user turning Pingo off: the only way the kill switch lets go.
func (s *Service) disconnect() {
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	s.wantOn.Store(false)
	s.eng.Stop()
	s.guard()
	s.store.UpdateSettings(func(set *store.Settings) { set.WasOn = false })
}

// guard makes the kill switch filters match the situation: installed while the user wants
// to be connected and the kill switch is on, removed otherwise.
func (s *Service) guard() {
	want := s.wantOn.Load() && s.store.Snapshot().Settings.KillSwitch
	if want {
		exe, _ := os.Executable()
		v4, v6 := engine.TunnelPrefixes()
		if err := killswitch.Enable(killswitch.Options{ServiceExe: exe, Interface: engine.AdapterName, TunnelV4: v4, TunnelV6: v6, AllowLAN: true}); err != nil {
			s.log.Error("kill switch: could not block", "err", err)
			return
		}
	} else if killswitch.Enabled() {
		if err := killswitch.Disable(); err != nil {
			s.log.Error("kill switch: could not unblock", "err", err)
			return
		}
	}
	if s.blocking.Swap(want) != want {
		s.log.Info("kill switch", "on", want)
		s.api.Publish("state", s.state())
	}
}

// connectLocked connects to id ("" = the selection, store.AutoID = the fastest server,
// not counting avoid). Switching servers while connected disconnects first.
func (s *Service) connectLocked(ctx context.Context, id, avoid string) error {
	d := s.store.Snapshot()
	if id == "" {
		id = d.Settings.SelectedID
	}
	if id == "" {
		if len(d.Servers) == 0 {
			return errors.New("add a server or subscription first")
		}
		id = store.AutoID
	}
	if id != d.Settings.SelectedID {
		if err := s.store.Select(id); err != nil {
			return errors.New("that server no longer exists")
		}
		s.publishData()
	}
	if id == store.AutoID {
		best, err := s.fastest(ctx, avoid)
		if err != nil {
			return err
		}
		id = best
	}
	sv, err := s.store.Server(id)
	if err != nil {
		return errors.New("that server no longer exists")
	}
	set := d.Settings
	if set.Mode == engine.ModeBypassIran {
		if err := s.updateRules(ctx, false); err != nil && !geo.Ready(s.geoDir) {
			return fmt.Errorf("Bypass Iran needs the Iran rules, and they could not be downloaded: %w", err)
		}
	}
	if s.eng.Status().State != engine.Disconnected {
		s.eng.Stop()
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = s.eng.Start(cctx, engine.Options{Profile: sv.Profile, Mux: set.Mux, DoH: set.DoH,
		Mode: set.Mode, DomesticDNS: set.IranDNS})
	s.currentMu.Lock()
	s.current = ""
	if err == nil {
		s.current = id
	}
	s.currentMu.Unlock()
	s.store.UpdateSettings(func(set *store.Settings) { set.WasOn = err == nil })
	if err == nil {
		go s.refreshFailed(context.Background())
	}
	return err
}

// refreshFailed retries, through the fresh tunnel, subscriptions whose last update failed.
func (s *Service) refreshFailed(ctx context.Context) {
	for _, sub := range s.store.Snapshot().Subs {
		if sub.LastError != "" {
			if err := s.refresh(ctx, sub.ID); err != nil {
				s.log.Warn("subscription update failed", "sub", sub.Name, "err", err)
			}
		}
	}
}

// fetchViaServer fetches a subscription through the selected server, or else the two
// servers with the best latency on record.
func (s *Service) fetchViaServer(ctx context.Context, url string) (*subscription.Result, error) {
	d := s.store.Snapshot()
	var order []*store.Server
	for _, sv := range d.Servers {
		if sv.ID == d.Settings.SelectedID {
			order = append(order, sv)
		}
	}
	rest := slices.Clone(d.Servers)
	slices.SortStableFunc(rest, func(a, b *store.Server) int {
		la, lb := a.LatencyMs, b.LatencyMs
		if la <= 0 {
			la = 1 << 30
		}
		if lb <= 0 {
			lb = 1 << 30
		}
		return la - lb
	})
	for _, sv := range rest {
		if len(order) >= 2 {
			break
		}
		if sv.ID != d.Settings.SelectedID {
			order = append(order, sv)
		}
	}
	if len(order) == 0 {
		return nil, errors.New("no server to fetch through")
	}
	var lastErr error
	for _, sv := range order {
		client, closeFn, err := s.eng.ProxiedClient(ctx, sv.Profile)
		if err != nil {
			lastErr = err
			continue
		}
		fctx, cancel := context.WithTimeout(ctx, 40*time.Second)
		r, err := subscription.Fetch(fctx, client, url)
		cancel()
		closeFn()
		if err == nil {
			s.log.Info("subscription fetched through a server", "server", sv.Profile.Name)
			return r, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

// fastest tests every server and returns the quickest one that works.
func (s *Service) fastest(ctx context.Context, avoid string) (string, error) {
	if err := s.testLatency(ctx, nil); err != nil {
		return "", err
	}
	best, bestMs := "", 0
	for _, sv := range s.store.Snapshot().Servers {
		if sv.ID == avoid || sv.LatencyMs <= 0 {
			continue
		}
		if best == "" || sv.LatencyMs < bestMs {
			best, bestMs = sv.ID, sv.LatencyMs
		}
	}
	if best == "" {
		return "", errors.New("no server answered the speed test; check your internet connection")
	}
	return best, nil
}

// retryIfWanted reconnects, at most every 20 seconds, when the user wants to be connected
// but the tunnel is down (a failed automatic switch or reconnect, or a crash).
func (s *Service) retryIfWanted(ctx context.Context) {
	if !s.wantOn.Load() || time.Now().Unix()-s.lastAttempt.Load() < 20 {
		return
	}
	if !s.connectMu.TryLock() {
		return
	}
	defer s.connectMu.Unlock()
	if !s.wantOn.Load() || s.eng.Status().State != engine.Disconnected {
		return
	}
	s.lastAttempt.Store(time.Now().Unix())
	if err := s.connectLocked(ctx, "", ""); err != nil {
		s.log.Warn("automatic reconnect failed; will retry", "err", err)
	}
}

// healthLoop watches the live connection. On repeated failed checks it first rebuilds the
// server connections; after healthFails in a row it moves to the fastest working server,
// if the user chose Fastest or turned on automatic switching.
// When no other server works either (the internet itself is down), it stays put.
func (s *Service) healthLoop(ctx context.Context) {
	t := time.NewTicker(healthEvery)
	defer t.Stop()
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if s.eng.Status().State != engine.Connected {
			fails = 0
			s.retryIfWanted(ctx)
			continue
		}
		cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		ok := s.eng.Check(cctx)
		cancel()
		if ok {
			fails = 0
			continue
		}
		fails++
		s.log.Warn("server check failed", "count", fails)
		if fails < healthFails {
			// First try fresh connections to the same server: often enough after a network
			// hiccup left the old ones stuck.
			if fails == healthFails-1 {
				s.eng.Refresh()
			}
			continue
		}
		fails = 0
		set := s.store.Snapshot().Settings
		if set.AutoSwitch || set.SelectedID == store.AutoID {
			s.failover(ctx)
		} else {
			s.eng.Refresh()
		}
	}
}

func (s *Service) failover(ctx context.Context) {
	if !s.connectMu.TryLock() {
		return // the user is connecting or disconnecting right now
	}
	defer s.connectMu.Unlock()
	if s.eng.Status().State != engine.Connected {
		return
	}
	s.currentMu.Lock()
	cur := s.current
	s.currentMu.Unlock()
	best, err := s.fastest(ctx, cur)
	if err != nil {
		s.log.Warn("no other server works; staying", "err", err)
		return
	}
	s.log.Info("server stopped working; switching", "from", cur, "to", best)
	if s.store.Snapshot().Settings.SelectedID == store.AutoID {
		err = s.connectAuto(ctx, best) // keep "Fastest" selected
	} else {
		err = s.connectLocked(ctx, best, "") // the new server becomes the selection
	}
	if err != nil {
		s.log.Error("switch failed", "err", err)
	}
}

// connectAuto connects to id while keeping the Fastest selection.
func (s *Service) connectAuto(ctx context.Context, id string) error {
	sv, err := s.store.Server(id)
	if err != nil {
		return err
	}
	set := s.store.Snapshot().Settings
	s.eng.Stop()
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = s.eng.Start(cctx, engine.Options{Profile: sv.Profile, Mux: set.Mux, DoH: set.DoH,
		Mode: set.Mode, DomesticDNS: set.IranDNS})
	s.currentMu.Lock()
	s.current = ""
	if err == nil {
		s.current = id
	}
	s.currentMu.Unlock()
	return err
}

// reconnect applies changed settings (mode, DNS) to a live connection.
func (s *Service) reconnect(ctx context.Context) {
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	if s.eng.Status().State != engine.Connected {
		return
	}
	s.currentMu.Lock()
	cur := s.current
	s.currentMu.Unlock()
	var err error
	if s.store.Snapshot().Settings.SelectedID == store.AutoID {
		err = s.connectAuto(ctx, cur)
	} else {
		err = s.connectLocked(ctx, cur, "")
	}
	if err != nil {
		s.log.Error("reconnect after settings change failed", "err", err)
	}
}

func (s *Service) updateRules(ctx context.Context, force bool) error {
	s.geoMu.Lock()
	defer s.geoMu.Unlock()
	changed, err := geo.Update(ctx, http.DefaultClient, s.geoDir, force)
	if changed {
		s.log.Info("Iran rules updated")
		s.api.Publish("state", s.state())
	}
	return err
}

// tailLog returns up to n lines from the end of the service log.
func (s *Service) tailLog(n int) []string {
	f, err := os.Open(s.logPath)
	if err != nil {
		return nil
	}
	defer f.Close()
	const chunk = 96 << 10
	if fi, err := f.Stat(); err == nil && fi.Size() > chunk {
		f.Seek(fi.Size()-chunk, 0)
	}
	b := make([]byte, chunk)
	m, _ := f.Read(b)
	lines := strings.Split(strings.TrimRight(string(b[:m]), "\n"), "\n")
	if m == chunk && len(lines) > 1 {
		lines = lines[1:] // first line is probably cut
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return slices.Clip(lines)
}

func (s *Service) testLatency(ctx context.Context, ids []string) error {
	s.testMu.Lock()
	defer s.testMu.Unlock()
	if len(ids) == 0 {
		for _, sv := range s.store.Snapshot().Servers {
			ids = append(ids, sv.ID)
		}
	}
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, id := range ids {
		sv, err := s.store.Server(id)
		if err != nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			d, err := s.eng.TestLatency(tctx, sv.Profile)
			ms := -1
			if err == nil {
				ms = max(1, int(d.Milliseconds()))
			}
			s.store.SetLatency(id, ms)
			s.publishData()
		}()
	}
	wg.Wait()
	// Each test ran a throwaway xray instance; hand that memory back to Windows now
	// rather than holding it until the Go runtime gets around to it.
	go debug.FreeOSMemory()
	return nil
}

func (s *Service) routes() {
	h := s.api.Handle
	h("state", func(context.Context, json.RawMessage) (any, error) { return s.state(), nil })
	h("usage", func(_ context.Context, p json.RawMessage) (any, error) {
		var q struct {
			Days int `json:"days"` // the last n days, today included; 0 = since the reset
		}
		if len(p) > 0 {
			if err := json.Unmarshal(p, &q); err != nil {
				return nil, err
			}
		}
		return s.usage.Report(q.Days), nil
	})
	h("resetUsage", func(context.Context, json.RawMessage) (any, error) { return nil, s.usage.Reset() })
	h("checkUpdate", func(ctx context.Context, _ json.RawMessage) (any, error) {
		return nil, s.checkUpdate(ctx)
	})
	h("installUpdate", func(context.Context, json.RawMessage) (any, error) {
		s.updMu.Lock()
		r := s.upd
		s.updMu.Unlock()
		if r == nil || !r.Ready {
			return nil, errors.New("no update is ready to install")
		}
		s.log.Info("installing update", "version", r.Version)
		return nil, update.Install(r.Path())
	})
	h("connect", func(ctx context.Context, p json.RawMessage) (any, error) {
		var a struct{ ID string }
		json.Unmarshal(p, &a)
		err := s.connect(ctx, a.ID)
		return s.eng.Status(), err
	})
	h("disconnect", func(context.Context, json.RawMessage) (any, error) {
		s.disconnect()
		go debug.FreeOSMemory()
		return s.eng.Status(), nil
	})
	h("select", func(_ context.Context, p json.RawMessage) (any, error) {
		var a struct{ ID string }
		json.Unmarshal(p, &a)
		err := s.store.Select(a.ID)
		s.publishData()
		return nil, err
	})
	h("addLinks", func(_ context.Context, p json.RawMessage) (any, error) {
		var a struct{ Text string }
		json.Unmarshal(p, &a)
		n, errs, err := s.store.AddLinks(a.Text)
		if err != nil {
			return nil, err
		}
		s.publishData()
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		if n == 0 {
			return nil, errors.New(strings.Join(msgs, "; "))
		}
		return map[string]any{"added": n, "skipped": msgs}, nil
	})
	h("addSubscription", func(ctx context.Context, p json.RawMessage) (any, error) {
		var a struct{ URL, Name string }
		json.Unmarshal(p, &a)
		sub, err := s.store.AddSubscription(strings.TrimSpace(a.URL), a.Name)
		if err != nil {
			return nil, err
		}
		if err := s.refresh(ctx, sub.ID); err != nil {
			s.store.Delete(sub.ID) // a subscription that never worked is not worth keeping
			s.publishData()
			return nil, err
		}
		return sub.ID, nil
	})
	h("refreshSubscription", func(ctx context.Context, p json.RawMessage) (any, error) {
		var a struct{ ID string }
		json.Unmarshal(p, &a)
		if a.ID == "" { // all
			var errs []string
			for _, sub := range s.store.Snapshot().Subs {
				if err := s.refresh(ctx, sub.ID); err != nil {
					errs = append(errs, sub.Name+": "+err.Error())
				}
			}
			if len(errs) > 0 {
				return nil, errors.New(strings.Join(errs, "; "))
			}
			return nil, nil
		}
		return nil, s.refresh(ctx, a.ID)
	})
	h("delete", func(_ context.Context, p json.RawMessage) (any, error) {
		var a struct{ ID string }
		json.Unmarshal(p, &a)
		err := s.store.Delete(a.ID)
		s.publishData()
		return nil, err
	})
	h("logs", func(context.Context, json.RawMessage) (any, error) { return s.tailLog(400), nil })
	h("updateRules", func(ctx context.Context, _ json.RawMessage) (any, error) {
		return nil, s.updateRules(ctx, true)
	})
	h("testLatency", func(ctx context.Context, p json.RawMessage) (any, error) {
		var a struct{ IDs []string }
		json.Unmarshal(p, &a)
		return nil, s.testLatency(ctx, a.IDs)
	})
	h("updateSettings", func(_ context.Context, p json.RawMessage) (any, error) {
		var a struct {
			Mux         *bool
			AutoConnect *bool
			DoH         *string
			Mode        *string
			IranDNS     *[]string
			AutoSwitch  *bool
			KillSwitch  *bool
			Lang        *string
			SeenVersion *string
		}
		if err := json.Unmarshal(p, &a); err != nil {
			return nil, err
		}
		if a.Lang != nil && *a.Lang != "en" && *a.Lang != "fa" {
			return nil, fmt.Errorf("unknown language %q", *a.Lang)
		}
		err := s.store.UpdateSettings(func(set *store.Settings) {
			if a.Mux != nil {
				set.Mux = *a.Mux
			}
			if a.AutoConnect != nil {
				set.AutoConnect = *a.AutoConnect
			}
			if a.DoH != nil {
				set.DoH = strings.TrimSpace(*a.DoH)
			}
			if a.Mode != nil {
				set.Mode = *a.Mode
			}
			if a.IranDNS != nil {
				set.IranDNS = nil
				for _, d := range *a.IranDNS {
					if d = strings.TrimSpace(d); d != "" {
						set.IranDNS = append(set.IranDNS, d)
					}
				}
			}
			if a.AutoSwitch != nil {
				set.AutoSwitch = *a.AutoSwitch
			}
			if a.KillSwitch != nil {
				set.KillSwitch = *a.KillSwitch
			}
			if a.Lang != nil {
				set.Lang = *a.Lang
			}
			if a.SeenVersion != nil {
				set.SeenVersion = *a.SeenVersion
			}
		})
		s.publishData()
		if a.KillSwitch != nil {
			s.guard()
		}
		// Routing, DNS and mux changes need a new session to take effect.
		if err == nil && (a.Mode != nil || a.IranDNS != nil || a.DoH != nil || a.Mux != nil) {
			go s.reconnect(context.Background())
		}
		return nil, err
	})
}

// usageSaveLoop keeps data use on disk every minute.
func (s *Service) usageSaveLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return // Run saves once the tunnel is down
		case <-t.C:
			if err := s.usage.Save(); err != nil {
				s.log.Warn("save data use", "err", err)
			}
		}
	}
}
