// Package store keeps servers, subscriptions and settings in one JSON file. Writes are
// atomic (temp file + rename), so a crash or power loss cannot leave a half-written file.
package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"pingo/internal/profile"
	"pingo/internal/subscription"
)

// Server is one entry in the server list.
type Server struct {
	ID      string           `json:"id"`
	SubID   string           `json:"subId,omitempty"` // empty: added by hand
	Profile *profile.Profile `json:"profile"`
	// LatencyMs is the last measured delay through the server; 0 = not tested, -1 = failed.
	LatencyMs int       `json:"latencyMs,omitempty"`
	TestedAt  time.Time `json:"testedAt,omitempty"`
}

// Subscription is one subscription URL and what it last returned.
type Subscription struct {
	ID             string             `json:"id"`
	Name           string             `json:"name"`
	URL            string             `json:"url"`
	UpdatedAt      time.Time          `json:"updatedAt,omitempty"`
	UpdateInterval time.Duration      `json:"updateInterval,omitempty"`
	Info           *subscription.Info `json:"info,omitempty"`
	SupportURL     string             `json:"supportUrl,omitempty"`
	LastError      string             `json:"lastError,omitempty"`
	Skipped        []string           `json:"skipped,omitempty"`
}

// Settings are the user's choices.
type Settings struct {
	SelectedID  string `json:"selectedId,omitempty"`
	Mux         bool   `json:"mux"`
	DoH         string `json:"doh,omitempty"`
	AutoConnect bool   `json:"autoConnect"` // reconnect at boot if it was connected
	WasOn       bool   `json:"wasOn"`       // connected when the service last stopped

	Mode       string   `json:"mode,omitempty"`    // "global" (default) or "bypass-iran"
	IranDNS    []string `json:"iranDns,omitempty"` // Bypass Iran resolvers; empty = defaults
	AutoSwitch bool     `json:"autoSwitch"`        // move to the fastest working server if this one dies
	KillSwitch bool     `json:"killSwitch"`        // block internet while Pingo should be on but is not

	// The window's: kept here so they survive upgrades and reinstalls.
	Lang        string `json:"lang,omitempty"`        // "en" or "fa"; empty = from the system
	SeenVersion string `json:"seenVersion,omitempty"` // the last version whose news was shown
}

// Data is the whole file.
type Data struct {
	Version  int             `json:"version"`
	Servers  []*Server       `json:"servers"`
	Subs     []*Subscription `json:"subscriptions"`
	Settings Settings        `json:"settings"`
}

// Store is safe for concurrent use. Readers get deep copies.
type Store struct {
	mu   sync.Mutex
	path string
	d    Data
}

var ErrNotFound = errors.New("not found")

// Open loads dir/pingo.json, or starts empty with defaults.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{path: filepath.Join(dir, "pingo.json"),
		d: Data{Version: 1, Settings: Settings{Mux: true}}}
	raw, err := os.ReadFile(s.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return s, nil
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.d); err != nil {
		// Keep the broken file for inspection and start clean rather than refusing to run.
		os.Rename(s.path, s.path+".broken-"+time.Now().Format("20060102-150405"))
		s.d = Data{Version: 1, Settings: Settings{Mux: true}}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.d, "", " ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// Snapshot returns a deep copy of everything.
func (s *Store) Snapshot() Data {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, _ := json.Marshal(s.d)
	var d Data
	json.Unmarshal(raw, &d)
	return d
}

// Server returns a copy of one server.
func (s *Store) Server(id string) (*Server, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sv := range s.d.Servers {
		if sv.ID == id {
			cp := *sv
			p := *sv.Profile
			cp.Profile = &p
			return &cp, nil
		}
	}
	return nil, ErrNotFound
}

// AddLinks adds every valid share link in text as a manual server. The first new server
// becomes selected if nothing was.
func (s *Store) AddLinks(text string) (added int, errs []error, err error) {
	ps, errs := profile.ParseMany(text)
	if len(ps) == 0 {
		if len(errs) == 0 {
			errs = append(errs, errors.New("no links found"))
		}
		return 0, errs, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range ps {
		sv := &Server{ID: newID(), Profile: p}
		s.d.Servers = append(s.d.Servers, sv)
		if s.d.Settings.SelectedID == "" {
			s.d.Settings.SelectedID = sv.ID
		}
	}
	return len(ps), errs, s.saveLocked()
}

// AddSubscription registers a subscription URL (fetched later with ApplySubscription).
func (s *Store) AddSubscription(url, name string) (*Subscription, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.d.Subs {
		if sub.URL == url {
			return nil, errors.New("this subscription is already added")
		}
	}
	sub := &Subscription{ID: newID(), URL: url, Name: name}
	s.d.Subs = append(s.d.Subs, sub)
	cp := *sub
	return &cp, s.saveLocked()
}

// ApplySubscription stores a fetch result: the subscription's servers are replaced, but a
// server that is still in the list (same link, else same name) keeps its ID, so the
// selection and latency results survive refreshes.
func (s *Store) ApplySubscription(subID string, r *subscription.Result, fetchErr error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var sub *Subscription
	for _, x := range s.d.Subs {
		if x.ID == subID {
			sub = x
		}
	}
	if sub == nil {
		return ErrNotFound
	}
	if fetchErr != nil {
		sub.LastError = fetchErr.Error()
		return s.saveLocked()
	}
	sub.LastError = ""
	sub.UpdatedAt = time.Now().UTC()
	sub.Info, sub.UpdateInterval, sub.SupportURL, sub.Skipped = r.Info, r.UpdateInterval, r.SupportURL, r.Skipped
	if sub.Name == "" {
		sub.Name = r.Title
	}

	old := map[string]*Server{}
	var keep []*Server
	for _, sv := range s.d.Servers {
		if sv.SubID == subID {
			old["link:"+sv.Profile.Link] = sv
			old["name:"+sv.Profile.Name] = sv
		} else {
			keep = append(keep, sv)
		}
	}
	for _, p := range r.Profiles {
		sv := &Server{SubID: subID, Profile: p}
		if prev := old["link:"+p.Link]; prev != nil {
			sv.ID, sv.LatencyMs, sv.TestedAt = prev.ID, prev.LatencyMs, prev.TestedAt
			delete(old, "name:"+prev.Profile.Name)
		} else if prev := old["name:"+p.Name]; prev != nil {
			sv.ID = prev.ID // same server, changed details: keep the ID, drop stale latency
		} else {
			sv.ID = newID()
		}
		keep = append(keep, sv)
	}
	s.d.Servers = keep
	s.fixSelectionLocked()
	return s.saveLocked()
}

// Delete removes a server or a subscription (with its servers).
func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.d.Servers) + len(s.d.Subs)
	s.d.Subs = slices.DeleteFunc(s.d.Subs, func(x *Subscription) bool { return x.ID == id })
	s.d.Servers = slices.DeleteFunc(s.d.Servers, func(x *Server) bool { return x.ID == id || x.SubID == id })
	if len(s.d.Servers)+len(s.d.Subs) == n {
		return ErrNotFound
	}
	s.fixSelectionLocked()
	return s.saveLocked()
}

// Select makes a server the one Connect uses.
// AutoID is the selection meaning "the fastest server at connect time".
const AutoID = "auto"

func (s *Store) Select(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == AutoID {
		s.d.Settings.SelectedID = id
		return s.saveLocked()
	}
	for _, sv := range s.d.Servers {
		if sv.ID == id {
			s.d.Settings.SelectedID = id
			return s.saveLocked()
		}
	}
	return ErrNotFound
}

// SetLatency records a latency test result (ms, or -1 for failure).
func (s *Store) SetLatency(id string, ms int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sv := range s.d.Servers {
		if sv.ID == id {
			sv.LatencyMs, sv.TestedAt = ms, time.Now().UTC()
		}
	}
	s.saveLocked()
}

// UpdateSettings applies f to the settings and saves.
func (s *Store) UpdateSettings(f func(*Settings)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.d.Settings)
	return s.saveLocked()
}

// fixSelectionLocked keeps SelectedID pointing at an existing server.
func (s *Store) fixSelectionLocked() {
	for _, sv := range s.d.Servers {
		if sv.ID == s.d.Settings.SelectedID {
			return
		}
	}
	s.d.Settings.SelectedID = ""
	if len(s.d.Servers) > 0 {
		s.d.Settings.SelectedID = s.d.Servers[0].ID
	}
}

func newID() string {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		panic(fmt.Sprint("crypto/rand: ", err))
	}
	return hex.EncodeToString(b)
}
