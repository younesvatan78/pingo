// Package subscription fetches and decodes subscription links: the body (base64 or plain
// list of share links, or SIP008 JSON) and the metadata headers panels such as 3x-ui and
// Marzban send (quota, expiry, title, update interval).
package subscription

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"pingo/internal/profile"
)

// UserAgent is sent with every fetch. Panels pick the response format from it; an unknown
// agent gets the universal base64 link list, which is what we want.
const UserAgent = "Pingo/0.1"

const maxBody = 4 << 20

// Info is the account usage from the subscription-userinfo header. Zero Total means
// unlimited; zero Expire means no expiry.
type Info struct {
	Upload   int64     `json:"upload"`
	Download int64     `json:"download"`
	Total    int64     `json:"total"`
	Expire   time.Time `json:"expire"`
}

// Used is upload+download in bytes.
func (i Info) Used() int64 { return i.Upload + i.Download }

// Result is one fetched subscription.
type Result struct {
	Title          string             `json:"title,omitempty"`
	UpdateInterval time.Duration      `json:"updateInterval,omitempty"`
	SupportURL     string             `json:"supportUrl,omitempty"`
	WebPageURL     string             `json:"webPageUrl,omitempty"`
	Info           *Info              `json:"info,omitempty"`
	Profiles       []*profile.Profile `json:"profiles"`
	// Skipped holds links that could not be imported, with the reason.
	Skipped []string `json:"skipped,omitempty"`
}

// Fetch downloads and decodes a subscription. client may be nil.
func Fetch(ctx context.Context, client *http.Client, subURL string) (*Result, error) {
	u, err := url.Parse(strings.TrimSpace(subURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("not an http(s) subscription URL")
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("server answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, errors.New("subscription is larger than 4 MiB")
	}

	r := &Result{}
	r.Profiles, r.Skipped = Decode(body)
	if len(r.Profiles) == 0 {
		if len(r.Skipped) > 0 {
			return nil, fmt.Errorf("no usable servers: %s", r.Skipped[0])
		}
		return nil, errors.New("no servers found in the subscription")
	}
	h := resp.Header
	if v := h.Get("Subscription-Userinfo"); v != "" {
		if info, err := ParseUserInfo(v); err == nil {
			r.Info = info
		}
	}
	r.Title = decodeTitle(h.Get("Profile-Title"))
	if hrs, err := strconv.ParseFloat(strings.TrimSpace(h.Get("Profile-Update-Interval")), 64); err == nil && hrs > 0 {
		r.UpdateInterval = time.Duration(hrs * float64(time.Hour))
	}
	r.SupportURL = h.Get("Support-Url")
	r.WebPageURL = h.Get("Profile-Web-Page-Url")
	return r, nil
}

// Decode turns a subscription body into profiles. It accepts Xray JSON configs, SIP008
// JSON, a base64-encoded link list, or a plain link list.
func Decode(body []byte) ([]*profile.Profile, []string) {
	body = bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if profile.IsXrayJSON(body) {
		ps, errs := profile.ParseXrayJSON(body)
		skipped := make([]string, len(errs))
		for i, e := range errs {
			skipped[i] = e.Error()
		}
		return ps, skipped
	}
	if len(body) > 0 && body[0] == '{' {
		return decodeSIP008(body)
	}
	text := string(body)
	if !strings.Contains(text, "://") {
		if raw, err := decodeB64(text); err == nil {
			text = string(raw)
		}
	}
	ps, errs := profile.ParseMany(text)
	skipped := make([]string, len(errs))
	for i, e := range errs {
		skipped[i] = e.Error()
	}
	return ps, skipped
}

// decodeSIP008 reads the Shadowsocks SIP008 JSON format.
func decodeSIP008(body []byte) ([]*profile.Profile, []string) {
	var doc struct {
		Servers []struct {
			Server     string `json:"server"`
			ServerPort int    `json:"server_port"`
			Password   string `json:"password"`
			Method     string `json:"method"`
			Remarks    string `json:"remarks"`
			Plugin     string `json:"plugin"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, []string{"unrecognised JSON subscription: " + err.Error()}
	}
	var (
		out     []*profile.Profile
		skipped []string
	)
	for _, s := range doc.Servers {
		link := fmt.Sprintf("ss://%s:%s@%s#%s", url.PathEscape(s.Method), url.PathEscape(s.Password),
			hostport(s.Server, s.ServerPort), url.PathEscape(s.Remarks))
		if s.Plugin != "" {
			skipped = append(skipped, fmt.Sprintf("%s: shadowsocks plugin %q is not supported", s.Remarks, s.Plugin))
			continue
		}
		p, err := profile.Parse(link)
		if err != nil {
			skipped = append(skipped, err.Error())
			continue
		}
		out = append(out, p)
	}
	return out, skipped
}

func hostport(host string, port int) string {
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(port)
}

// ParseUserInfo parses "upload=1; download=2; total=3; expire=1700000000".
func ParseUserInfo(v string) (*Info, error) {
	info := &Info{}
	found := false
	for _, part := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		n, err := strconv.ParseFloat(strings.TrimSpace(val), 64) // some panels send 1.5e+11
		if err != nil {
			continue
		}
		found = true
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "upload":
			info.Upload = int64(n)
		case "download":
			info.Download = int64(n)
		case "total":
			info.Total = int64(n)
		case "expire":
			if n > 0 {
				info.Expire = time.Unix(int64(n), 0).UTC()
			}
		}
	}
	if !found {
		return nil, errors.New("empty subscription-userinfo")
	}
	return info, nil
}

// decodeTitle handles plain titles and the "base64:..." form panels use for non-ASCII names.
func decodeTitle(t string) string {
	t = strings.TrimSpace(t)
	if rest, ok := strings.CutPrefix(t, "base64:"); ok {
		if raw, err := decodeB64(rest); err == nil {
			return string(raw)
		}
	}
	return t
}

func decodeB64(s string) ([]byte, error) {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	s = strings.TrimRight(s, "=")
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawURLEncoding.DecodeString(s)
}
