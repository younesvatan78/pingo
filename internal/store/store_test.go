package store

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"pingo/internal/profile"
	"pingo/internal/subscription"
)

const uuid = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

var pbk = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

func link(name, host string) string {
	return "vless://" + uuid + "@" + host + ":443?security=reality&pbk=" + pbk + "#" + name
}

func mustParse(t *testing.T, l string) *profile.Profile {
	t.Helper()
	p, err := profile.Parse(l)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAddSelectPersist(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Snapshot().Settings.Mux {
		t.Error("mux should default to on")
	}
	n, errs, err := s.AddLinks(link("A", "a.com") + "\nnot a link\nvless://broken\n" + link("B", "b.com"))
	if err != nil || n != 2 || len(errs) != 1 {
		t.Fatalf("n=%d errs=%v err=%v", n, errs, err)
	}
	d := s.Snapshot()
	if d.Settings.SelectedID != d.Servers[0].ID {
		t.Error("first server should be selected")
	}
	if err := s.Select(d.Servers[1].ID); err != nil {
		t.Fatal(err)
	}

	s2, err := Open(dir) // reload from disk
	if err != nil {
		t.Fatal(err)
	}
	d2 := s2.Snapshot()
	if len(d2.Servers) != 2 || d2.Settings.SelectedID != d.Servers[1].ID {
		t.Fatalf("not persisted: %+v", d2)
	}
	if err := s2.Delete(d.Servers[1].ID); err != nil {
		t.Fatal(err)
	}
	if got := s2.Snapshot().Settings.SelectedID; got != d.Servers[0].ID {
		t.Errorf("selection should move to remaining server, got %q", got)
	}
}

func TestSubscriptionRefreshKeepsIDs(t *testing.T) {
	s, _ := Open(t.TempDir())
	sub, err := s.AddSubscription("https://example.com/sub", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddSubscription("https://example.com/sub", ""); err == nil {
		t.Error("duplicate subscription accepted")
	}
	r1 := &subscription.Result{Title: "example-sub", Profiles: []*profile.Profile{
		mustParse(t, link("First", "a.com")), mustParse(t, link("Next", "b.com"))}}
	if err := s.ApplySubscription(sub.ID, r1, nil); err != nil {
		t.Fatal(err)
	}
	d := s.Snapshot()
	firstID, nextID := d.Servers[0].ID, d.Servers[1].ID
	s.Select(nextID)
	s.SetLatency(firstID, 120)

	// Refresh: First unchanged, Next moved host (same name), Third new.
	r2 := &subscription.Result{Profiles: []*profile.Profile{
		mustParse(t, link("First", "a.com")), mustParse(t, link("Next", "b2.com")), mustParse(t, link("Third", "c.com"))}}
	s.ApplySubscription(sub.ID, r2, nil)
	d = s.Snapshot()
	if len(d.Servers) != 3 || d.Servers[0].ID != firstID || d.Servers[0].LatencyMs != 120 {
		t.Fatalf("first lost: %+v", d.Servers[0])
	}
	if d.Servers[1].ID != nextID || d.Servers[1].LatencyMs != 0 || d.Settings.SelectedID != nextID {
		t.Fatalf("next should keep id+selection, lose latency: %+v sel=%s", d.Servers[1], d.Settings.SelectedID)
	}
	if d.Subs[0].Name != "example-sub" {
		t.Errorf("sub name %q", d.Subs[0].Name)
	}

	// A failed refresh keeps the servers and records the error.
	s.ApplySubscription(sub.ID, nil, os.ErrDeadlineExceeded)
	if d = s.Snapshot(); len(d.Servers) != 3 || d.Subs[0].LastError == "" {
		t.Fatal("failed refresh should keep servers and set LastError")
	}
	// Deleting the subscription deletes its servers.
	s.Delete(sub.ID)
	if d = s.Snapshot(); len(d.Servers) != 0 || len(d.Subs) != 0 || d.Settings.SelectedID != "" {
		t.Fatalf("delete sub: %+v", d)
	}
}

func TestCorruptFileIsSetAside(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pingo.json"), []byte("{not json"), 0o600)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Snapshot().Servers) != 0 {
		t.Error("expected empty store")
	}
	m, _ := filepath.Glob(filepath.Join(dir, "pingo.json.broken-*"))
	if len(m) != 1 {
		t.Error("broken file should be kept aside")
	}
}
