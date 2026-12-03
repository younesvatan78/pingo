// Package service is the Paya background service: it owns the tunnel engine and the data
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
	"time"

	"paya/internal/api"
	"paya/internal/engine"
	"paya/internal/geo"
	"paya/internal/store"
	"paya/internal/subscription"
)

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

	geoDir  string // Iran rules for Bypass Iran mode
	logPath string

	connectMu sync.Mutex // one connect/disconnect at a time
	subMu     sync.Mutex // one subscription refresh at a time
	testMu    sync.Mutex // one latency sweep at a time
	geoMu     sync.Mutex // one rules download at a time

	currentMu sync.Mutex
	current   string // server ID of the live connection
}

// State is what the window renders: the tunnel status plus servers, subscriptions, settings.
type State struct {
	Status engine.Status `json:"status"`
	Data   store.Data    `json:"data"`
	Rules  time.Time     `json:"rulesUpdatedAt"` // Iran rules download time; zero if none yet
}

func New(dataDir string, log *slog.Logger) (*Service, error) {
	st, err := store.Open(dataDir)
	if err != nil {
		return nil, fmt.Errorf("open data: %w", err)
	}
	s := &Service{log: log, store: st, api: api.NewServer(),
		geoDir: filepath.Join(dataDir, "geo"), logPath: filepath.Join(dataDir, "logs", "service.log")}
	// xray looks up geosite.dat / geoip.dat here.
	os.Setenv("xray.location.asset", s.geoDir)
	s.eng = engine.New(log, func(es engine.Status) { s.api.Publish("status", es) })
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

	if set := s.store.Snapshot().Settings; set.AutoConnect && set.WasOn {
		go func() {
			if err := s.connect(ctx, ""); err != nil {
				s.log.Warn("auto-connect failed", "err", err)
			}
		}()
	}
	err = s.api.Serve(ctx, ln)
	// Shutdown: remember whether we were connected (for auto-connect), then disconnect.
	on := s.eng.Status().State == engine.Connected
	s.store.UpdateSettings(func(set *store.Settings) { set.WasOn = on })
	s.eng.Stop()
	return err
}

func (s *Service) state() State {
	return State{Status: s.eng.Status(), Data: s.store.Snapshot(), Rules: geo.UpdatedAt(s.geoDir)}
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
	err := s.store.ApplySubscription(subID, r, ferr)
	s.publishData()
	if ferr != nil {
		return ferr
	}
	return err
}

func (s *Service) connect(ctx context.Context, id string) error {
	s.connectMu.Lock()
	defer s.connectMu.Unlock()
	return s.connectLocked(ctx, id, "")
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
	return err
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

// healthLoop watches the live connection. After healthFails failed checks in a row it moves
// to the fastest working server, if the user chose Fastest or turned on automatic switching.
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
		set := s.store.Snapshot().Settings
		if fails < healthFails || !(set.AutoSwitch || set.SelectedID == store.AutoID) {
			continue
		}
		fails = 0
		s.failover(ctx)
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
	h("connect", func(ctx context.Context, p json.RawMessage) (any, error) {
		var a struct{ ID string }
		json.Unmarshal(p, &a)
		err := s.connect(ctx, a.ID)
		return s.eng.Status(), err
	})
	h("disconnect", func(context.Context, json.RawMessage) (any, error) {
		s.connectMu.Lock()
		defer s.connectMu.Unlock()
		s.eng.Stop()
		s.store.UpdateSettings(func(set *store.Settings) { set.WasOn = false })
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
		}
		if err := json.Unmarshal(p, &a); err != nil {
			return nil, err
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
		})
		s.publishData()
		// Routing, DNS and mux changes need a new session to take effect.
		if err == nil && (a.Mode != nil || a.IranDNS != nil || a.DoH != nil || a.Mux != nil) {
			go s.reconnect(context.Background())
		}
		return nil, err
	})
}
