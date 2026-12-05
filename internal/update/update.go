// Package update finds, downloads and verifies new Pingo releases.
//
// A release carries SHA256SUMS.txt (one "hash  file name" line per file) and
// SHA256SUMS.txt.sig, an Ed25519 signature of it, made in CI with a key that never leaves the
// maintainer's control. Pingo trusts only files whose hash appears in a list signed with
// PublicKey, so a tampered download or a hijacked release page cannot push an update.
//
// The check reads github.com/<Repo>/releases/latest/download/..., which redirects to the
// newest release's own download URL; that redirect names the version. No GitHub API call is
// made, so there is no rate limit to hit.
package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Repo is the GitHub repository releases come from.
const Repo = "younesvatan78/pingo"

// PublicKey verifies SHA256SUMS.txt.sig (base64 Ed25519 public key).
var PublicKey = mustKey("SqDdtPsoHLubI+FzbZJN09m/sSQf9Qj6g41tMm40rs8=")

func mustKey(b64 string) ed25519.PublicKey {
	k, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(k) != ed25519.PublicKeySize {
		panic("update: bad public key")
	}
	return k
}

// Release is a newer version than the one running.
type Release struct {
	Version string `json:"version"`
	Page    string `json:"page"`  // the release's web page
	Asset   string `json:"asset"` // the file for this computer; "" = no automatic install
	Ready   bool   `json:"ready"` // downloaded and verified, ready to install

	url, sha256, path string
}

// Path is the downloaded file, once Ready.
func (r *Release) Path() string { return r.path }

// Kinds of installation, which decide the file to fetch.
const (
	KindWindows = "windows" // PingoSetup-<v>.exe
	KindDeb     = "deb"     // pingo_<v>-1_amd64.deb
	KindRPM     = "rpm"     // pingo-<v>-1.x86_64.rpm
	KindArch    = "arch"    // pingo-<v>-1-x86_64.pkg.tar.zst
)

func assetName(kind, v string) string {
	switch kind {
	case KindWindows:
		return "PingoSetup-" + v + ".exe"
	case KindDeb:
		return "pingo_" + v + "-1_amd64.deb"
	case KindRPM:
		return "pingo-" + v + "-1.x86_64.rpm"
	case KindArch:
		return "pingo-" + v + "-1-x86_64.pkg.tar.zst"
	}
	return ""
}

// Checker talks to the release server. Base is "https://github.com" outside tests.
type Checker struct {
	Client *http.Client
	Base   string
	Key    ed25519.PublicKey
}

// New returns a Checker for the real releases. $PINGO_UPDATE_URL (in the service's
// environment) points it at a test server laid out like github.com; files must still be
// signed with PublicKey.
func New(c *http.Client) *Checker {
	base := "https://github.com"
	if u := strings.TrimRight(os.Getenv("PINGO_UPDATE_URL"), "/"); u != "" {
		base = u
	}
	return &Checker{Client: c, Base: base, Key: PublicKey}
}

// Check returns the latest release if it is newer than current, or nil. kind picks the file
// for this computer ("" when Pingo cannot install it itself).
func (c *Checker) Check(ctx context.Context, current, kind string) (*Release, error) {
	if !isRelease(current) {
		return nil, nil // development build
	}
	sums, tag, err := c.latestSums(ctx)
	if err != nil {
		return nil, err
	}
	sig, err := c.get(ctx, c.Base+"/"+Repo+"/releases/download/"+tag+"/SHA256SUMS.txt.sig", 1<<10)
	if err != nil {
		return nil, fmt.Errorf("signature: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if err != nil || !ed25519.Verify(c.Key, sums, raw) {
		return nil, errors.New("the release's checksum list is not signed by Pingo's key")
	}
	v := strings.TrimPrefix(tag, "v")
	if !isRelease(v) || !newer(v, current) {
		return nil, nil
	}
	r := &Release{Version: v, Page: c.Base + "/" + Repo + "/releases/tag/" + tag}
	if name := assetName(kind, v); name != "" {
		if h := lookup(sums, name); h != "" {
			r.Asset, r.sha256 = name, h
			r.url = c.Base + "/" + Repo + "/releases/download/" + tag + "/" + name
		}
	}
	return r, nil
}

// latestSums fetches the newest release's SHA256SUMS.txt and its tag, taken from the
// redirect .../releases/latest/download/... -> .../releases/download/<tag>/...
func (c *Checker) latestSums(ctx context.Context) ([]byte, string, error) {
	var tag string
	cl := *c.Client
	cl.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 10 {
			return errors.New("too many redirects")
		}
		if t := tagFromPath(req.URL.Path); t != "" && tag == "" {
			tag = t
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/"+Repo+"/releases/latest/download/SHA256SUMS.txt", nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := cl.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("checksum list: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, "", err
	}
	if tag == "" {
		return nil, "", errors.New("could not tell which version is the latest")
	}
	return body, tag, nil
}

func tagFromPath(p string) string {
	_, rest, ok := strings.Cut(p, "/releases/download/")
	if !ok {
		return ""
	}
	t, _, _ := strings.Cut(rest, "/")
	return t
}

func (c *Checker) get(ctx context.Context, url string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, max))
}

// Download fetches r's file into dir and checks it against the signed hash. Done once,
// it marks r Ready. A file already downloaded and intact is reused.
func (c *Checker) Download(ctx context.Context, r *Release, dir string) error {
	if r.url == "" {
		return errors.New("no file to download for this computer")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	final := filepath.Join(dir, r.Asset)
	if h, err := fileHash(final); err == nil && h == r.sha256 {
		r.path, r.Ready = final, true
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url, nil)
	if err != nil {
		return err
	}
	resp, err := c.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 300<<20))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != r.sha256 {
		return errors.New("the download does not match the signed checksum")
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return err
	}
	os.Chmod(final, 0o700) // the Windows installer is run directly
	r.path, r.Ready = final, true
	return nil
}

// Clean removes downloaded files other than keep (a file name, or "").
func Clean(dir, keep string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.Name() != keep {
			os.RemoveAll(filepath.Join(dir, e.Name()))
		}
	}
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// lookup finds name's hash in a sha256sum listing.
func lookup(sums []byte, name string) string {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0])
		}
	}
	return ""
}

// isRelease reports whether v looks like x.y.z (development builds do not).
func isRelease(v string) bool {
	_, ok := parse(v)
	return ok
}

func parse(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// newer reports whether version a is later than b.
func newer(a, b string) bool {
	x, _ := parse(a)
	y, _ := parse(b)
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
