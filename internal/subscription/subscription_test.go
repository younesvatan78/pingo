package subscription

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

var pbk = base64.RawURLEncoding.EncodeToString(make([]byte, 32))

const uuid = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"

func links() string {
	return strings.Join([]string{
		"vless://" + uuid + "@example.com:443?security=reality&pbk=" + pbk + "&sni=a.com#First",
		"trojan://pw@example.com:443#Next",
		"ssr://unsupported",
	}, "\n")
}

func serve(t *testing.T, body string, headers map[string]string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != UserAgent {
			t.Errorf("user agent %q", r.UserAgent())
		}
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/sub/abc"
}

func TestFetchBase64WithHeaders(t *testing.T) {
	u := serve(t, base64.StdEncoding.EncodeToString([]byte(links())), map[string]string{
		"Subscription-Userinfo":   "upload=5969833106; download=81186846671; total=214748364800; expire=1797320322",
		"Profile-Title":           "base64:" + base64.StdEncoding.EncodeToString([]byte("پینگو test")),
		"Profile-Update-Interval": "12",
	})
	r, err := Fetch(context.Background(), nil, u)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Profiles) != 2 || len(r.Skipped) != 1 {
		t.Fatalf("profiles=%d skipped=%v", len(r.Profiles), r.Skipped)
	}
	if r.Profiles[0].Name != "First" {
		t.Errorf("name %q", r.Profiles[0].Name)
	}
	if r.Title != "پینگو test" {
		t.Errorf("title %q", r.Title)
	}
	if r.UpdateInterval != 12*time.Hour {
		t.Errorf("interval %v", r.UpdateInterval)
	}
	if r.Info == nil || r.Info.Total != 214748364800 || r.Info.Used() != 5969833106+81186846671 ||
		r.Info.Expire.Unix() != 1797320322 {
		t.Errorf("info %+v", r.Info)
	}
}

func TestFetchPlainAndURLSafeBase64(t *testing.T) {
	for name, body := range map[string]string{
		"plain":           links(),
		"url-safe base64": base64.RawURLEncoding.EncodeToString([]byte(links())),
		"wrapped base64":  wrap(base64.StdEncoding.EncodeToString([]byte(links())), 76),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := Fetch(context.Background(), nil, serve(t, body, nil))
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Profiles) != 2 || r.Info != nil {
				t.Fatalf("profiles=%d info=%v", len(r.Profiles), r.Info)
			}
		})
	}
}

func TestSIP008(t *testing.T) {
	body := `{"version":1,"servers":[
		{"server":"1.2.3.4","server_port":8388,"password":"p/w+","method":"aes-256-gcm","remarks":"one"},
		{"server":"2001:db8::1","server_port":8388,"password":"pw","method":"chacha20-ietf-poly1305","remarks":"two"},
		{"server":"1.2.3.5","server_port":8388,"password":"pw","method":"aes-256-gcm","remarks":"plug","plugin":"obfs-local"}]}`
	ps, skipped := Decode([]byte(body))
	if len(ps) != 2 || len(skipped) != 1 {
		t.Fatalf("profiles=%d skipped=%v", len(ps), skipped)
	}
	if ps[0].Password != "p/w+" || ps[1].Address != "2001:db8::1" {
		t.Errorf("%+v %+v", ps[0], ps[1])
	}
}

func TestFetchErrors(t *testing.T) {
	if _, err := Fetch(context.Background(), nil, "vless://x"); err == nil {
		t.Error("non-http URL accepted")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusForbidden)
	}))
	defer srv.Close()
	if _, err := Fetch(context.Background(), nil, srv.URL); err == nil {
		t.Error("403 accepted")
	}
	if _, err := Fetch(context.Background(), nil, serve(t, "hello world", nil)); err == nil {
		t.Error("empty subscription accepted")
	}
}

func TestParseUserInfo(t *testing.T) {
	i, err := ParseUserInfo("upload=1.5e+3; download=2;total=0; expire=0")
	if err != nil || i.Upload != 1500 || i.Total != 0 || !i.Expire.IsZero() {
		t.Fatalf("%+v %v", i, err)
	}
	if _, err := ParseUserInfo("garbage"); err == nil {
		t.Error("garbage accepted")
	}
}

// TestRealSubscription fetches a real subscription when PINGO_TEST_SUB is set; it is skipped
// otherwise, so real credentials never live in the repo.
func TestRealSubscription(t *testing.T) {
	u := os.Getenv("PINGO_TEST_SUB")
	if u == "" {
		t.Skip("PINGO_TEST_SUB not set")
	}
	r, err := Fetch(context.Background(), nil, u)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("title=%q interval=%v info=%+v skipped=%v", r.Title, r.UpdateInterval, r.Info, r.Skipped)
	for _, p := range r.Profiles {
		t.Logf("%s %s:%d %s/%s warnings=%v", p.Protocol, p.Address, p.Port, p.Network, p.Security, p.Warnings)
	}
}

func wrap(s string, n int) string {
	var b strings.Builder
	for len(s) > n {
		b.WriteString(s[:n] + "\n")
		s = s[n:]
	}
	b.WriteString(s)
	return b.String()
}
