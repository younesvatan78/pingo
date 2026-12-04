// Package geo keeps the Iran routing data that Bypass Iran mode needs: geosite.dat
// (geosite:ir, Iranian domains) and geoip.dat (geoip:ir, geoip:private). It uses the "lite"
// builds of Chocolate4U/Iran-v2ray-rules (GPL-3.0), rebuilt daily, which hold only the Iran
// categories: about 2 MB on disk and far less memory than the full files.
package geo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MaxAge is how old the files may get before Update fetches them again.
const MaxAge = 3 * 24 * time.Hour

// mirrors are tried in order; each serves the latest release of the rules.
var mirrors = []string{
	"https://raw.githubusercontent.com/Chocolate4U/Iran-v2ray-rules/release/",
	"https://cdn.jsdelivr.net/gh/chocolate4u/Iran-v2ray-rules@release/",
}

// files maps the name xray looks for to the upstream name.
var files = map[string]string{
	"geosite.dat": "geosite-lite.dat",
	"geoip.dat":   "geoip-lite.dat",
}

const maxSize = 32 << 20

// Ready reports whether both files exist in dir.
func Ready(dir string) bool {
	for name := range files {
		if fi, err := os.Stat(filepath.Join(dir, name)); err != nil || fi.Size() == 0 {
			return false
		}
	}
	return true
}

// UpdatedAt is the time of the oldest file, or zero if any is missing.
func UpdatedAt(dir string) time.Time {
	var oldest time.Time
	for name := range files {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			return time.Time{}
		}
		if oldest.IsZero() || fi.ModTime().Before(oldest) {
			oldest = fi.ModTime()
		}
	}
	return oldest
}

// Update downloads the files into dir if they are missing or older than MaxAge (or always,
// with force). Each file is checked against its published SHA-256 and replaced atomically,
// so a failed update leaves the previous files in place.
func Update(ctx context.Context, client *http.Client, dir string, force bool) (bool, error) {
	if !force && Ready(dir) && time.Since(UpdatedAt(dir)) < MaxAge {
		return false, nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, err
	}
	for local, remote := range files {
		var errs []error
		ok := false
		for _, base := range mirrors {
			if err := fetch(ctx, client, base+remote, filepath.Join(dir, local)); err != nil {
				errs = append(errs, err)
				continue
			}
			ok = true
			break
		}
		if !ok {
			return false, fmt.Errorf("download Iran rules (%s): %w", remote, errors.Join(errs...))
		}
	}
	return true, nil
}

func fetch(ctx context.Context, client *http.Client, url, dst string) error {
	want, err := get(ctx, client, url+".sha256sum", 4096)
	if err != nil {
		return err
	}
	sum, _, _ := strings.Cut(strings.TrimSpace(string(want)), " ")
	if len(sum) != 64 {
		return fmt.Errorf("%s.sha256sum: unexpected content", url)
	}
	body, err := get(ctx, client, url, maxSize)
	if err != nil {
		return err
	}
	got := sha256.Sum256(body)
	if !strings.EqualFold(hex.EncodeToString(got[:]), sum) {
		// The checksum and the file can come from different builds if a release lands
		// between the two requests; the next attempt or mirror sorts it out.
		return fmt.Errorf("%s: checksum mismatch", url)
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func get(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Pingo")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", url, resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s: too large", url)
	}
	return b, nil
}
