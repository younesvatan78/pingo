package profile

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/xtls/xray-core/infra/conf"
)

// Synthetic but well-formed values: xray's config builder checks key lengths and encodings.
var (
	uuid   = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	pbk    = base64.RawURLEncoding.EncodeToString(make32(1)) // reality public key
	wgPriv = base64.StdEncoding.EncodeToString(make32(2))
	wgPub  = base64.StdEncoding.EncodeToString(make32(3))
	ss2022 = base64.StdEncoding.EncodeToString(make32(4)[:16])
)

func make32(seed byte) []byte {
	b := make([]byte, 32)
	for i := range b {
		b[i] = seed + byte(i)
	}
	return b
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

// buildWithXray compiles the outbound with xray's own config loader, exactly as the tunnel
// would at startup: a wrong field name, type or value fails here instead of on the user's PC.
func buildWithXray(t *testing.T, ob map[string]any) {
	t.Helper()
	raw, err := json.Marshal(ob)
	if err != nil {
		t.Fatal(err)
	}
	var c conf.OutboundDetourConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("xray rejects JSON: %v\n%s", err, raw)
	}
	if _, err := c.Build(); err != nil {
		t.Fatalf("xray rejects outbound: %v\n%s", err, raw)
	}
}

func TestParseAndBuild(t *testing.T) {
	vmessJSON := func(m map[string]any) string {
		b, _ := json.Marshal(m)
		return "vmess://" + b64(string(b))
	}
	cases := []struct {
		name  string
		link  string
		check func(t *testing.T, p *Profile)
	}{
		{"vless reality vision", "vless://" + uuid + "@example.com:443?type=tcp&security=reality&sni=www.intel.com&fp=chrome&pbk=" + pbk + "&sid=0123456789abcdef&flow=xtls-rprx-vision#Example%20-%20%F0%9F%87%A9%F0%9F%87%AA%20Server",
			func(t *testing.T, p *Profile) {
				eq(t, p.Name, "Example - 🇩🇪 Server")
				eq(t, p.Security, "reality")
				eq(t, p.Flow, "xtls-rprx-vision")
				eq(t, p.SNI, "www.intel.com")
			}},
		{"vless reality no sid, raw ipv6", "vless://" + uuid + "@[2001:db8::1]:8443?security=reality&pbk=" + pbk + "#v6", func(t *testing.T, p *Profile) {
			eq(t, p.Address, "2001:db8::1")
			eq(t, p.Network, "tcp")
		}},
		{"vless ws tls", "vless://" + uuid + "@1.2.3.4:443?type=ws&security=tls&host=cdn.example.com&path=%2Fws%3Fed%3D2048&alpn=h2,http/1.1#ws", func(t *testing.T, p *Profile) {
			eq(t, p.Path, "/ws?ed=2048")
			eq(t, p.serverName(), "cdn.example.com")
		}},
		{"vless xhttp with extra", "vless://" + uuid + "@example.com:443?type=xhttp&security=tls&path=%2Fx&mode=packet-up&extra=" + url.QueryEscape(`{"xPaddingBytes":"100-1000"}`) + "#xhttp", nil},
		{"vless grpc", "vless://" + uuid + "@example.com:443?type=grpc&security=tls&serviceName=svc&mode=multi#grpc", func(t *testing.T, p *Profile) {
			eq(t, p.ServiceName, "svc")
		}},
		{"vless httpupgrade", "vless://" + uuid + "@example.com:80?type=httpupgrade&path=%2Fup&host=h.example.com#hu", nil},
		{"vless tcp http header", "vless://" + uuid + "@example.com:80?type=tcp&headerType=http&host=a.com,b.com&path=%2F#hdr", nil},
		{"vless kcp", "vless://" + uuid + "@example.com:4000?type=kcp&headerType=wechat-video&seed=abc#kcp", nil},
		{"vless insecure tls warns", "vless://" + uuid + "@example.com:443?security=tls&allowInsecure=1#ins", func(t *testing.T, p *Profile) {
			if len(p.Warnings) == 0 {
				t.Error("expected a warning for allowInsecure")
			}
		}},
		{"trojan default tls", "trojan://secret@example.com:443?sni=t.example.com#tro", func(t *testing.T, p *Profile) {
			eq(t, p.Security, "tls")
			eq(t, p.Password, "secret")
		}},
		{"vmess ws tls (string port)", vmessJSON(map[string]any{"v": "2", "ps": "vm", "add": "example.com", "port": "443", "id": uuid, "aid": "0", "net": "ws", "type": "none", "host": "h.com", "path": "/p", "tls": "tls", "sni": "h.com"}), func(t *testing.T, p *Profile) {
			eq(t, p.Name, "vm")
			eq(t, p.Network, "ws")
		}},
		{"vmess grpc (number port)", vmessJSON(map[string]any{"v": 2, "ps": "g", "add": "example.com", "port": 443, "id": uuid, "aid": 0, "net": "grpc", "type": "multi", "path": "svc", "tls": "tls"}), func(t *testing.T, p *Profile) {
			eq(t, p.ServiceName, "svc")
			eq(t, p.Mode, "multi")
		}},
		{"ss sip002 base64", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("chacha20-ietf-poly1305:pass")) + "@example.com:8388#ss", func(t *testing.T, p *Profile) {
			eq(t, p.Method, "chacha20-ietf-poly1305")
			eq(t, p.Password, "pass")
		}},
		{"ss 2022 percent-encoded", "ss://2022-blake3-aes-128-gcm:" + url.QueryEscape(ss2022) + "@example.com:8388#ss22", func(t *testing.T, p *Profile) {
			eq(t, p.Password, ss2022)
		}},
		{"ss legacy whole-base64", "ss://" + b64("aes-256-gcm:pw@1.2.3.4:8388") + "#legacy", func(t *testing.T, p *Profile) {
			eq(t, p.Address, "1.2.3.4")
		}},
		{"hysteria2 obfs + hopping", "hysteria2://pw@example.com:443/?sni=example.com&obfs=salamander&obfs-password=ob&mport=20000-30000#hy", func(t *testing.T, p *Profile) {
			eq(t, p.ObfsPassword, "ob")
			eq(t, p.HopPorts, "20000-30000")
		}},
		{"hy2 range in port", "hy2://pw@example.com:20000-30000?sni=example.com#hy", func(t *testing.T, p *Profile) {
			eq(t, p.Port, 20000)
			eq(t, p.HopPorts, "20000-30000")
		}},
		{"hysteria2 brutal bandwidth", "hysteria2://pw@example.com:443?sni=example.com&upmbps=50&downmbps=200#bw", func(t *testing.T, p *Profile) {
			eq(t, p.DownMbps, 200)
		}},
		{"wireguard", "wireguard://" + url.QueryEscape(wgPriv) + "@1.2.3.4:51820?publickey=" + url.QueryEscape(wgPub) + "&address=10.0.0.2/32,fd00::2/128&reserved=1,2,3&mtu=1280#wg", func(t *testing.T, p *Profile) {
			eq(t, len(p.Reserved), 3)
		}},
		{"socks base64 auth", "socks://" + b64("u:p") + "@1.2.3.4:1080#s", func(t *testing.T, p *Profile) {
			eq(t, p.Username, "u")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := Parse(tc.link)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			if tc.check != nil {
				tc.check(t, p)
			}
			for _, mux := range []bool{false, true} {
				ob, err := p.Outbound(OutboundOptions{Mux: mux})
				if err != nil {
					t.Fatalf("outbound: %v", err)
				}
				buildWithXray(t, ob)
			}
		})
	}
}

func TestRejects(t *testing.T) {
	for _, link := range []string{
		"vless://@example.com:443#no-uuid",
		"vless://" + uuid + "@example.com:443?security=reality#no-pbk",
		"vless://" + uuid + "@example.com:443?type=h2#removed-transport",
		"vless://" + uuid + "@example.com:99999#bad-port",
		"ss://" + b64("rc4-md5:pw") + "@1.2.3.4:8388#bad-cipher",
		"ss://" + b64("aes-256-gcm:pw") + "@1.2.3.4:8388?plugin=obfs-local%3Bobfs%3Dhttp#plugin",
		"wireguard://k@1.2.3.4:51820?publickey=x#no-address",
		"https://example.com/sub",
		"ssr://abc",
	} {
		if p, err := Parse(link); err == nil {
			t.Errorf("expected error for %s, got %+v", link, p)
		}
	}
}

func TestParseMany(t *testing.T) {
	text := strings.Join([]string{
		"vless://" + uuid + "@example.com:443?security=reality&pbk=" + pbk + "#a",
		"",
		"some comment line",
		"vless://broken",
		"trojan://pw@example.com:443#b",
	}, "\r\n")
	ps, errs := ParseMany(text)
	if len(ps) != 2 || len(errs) != 1 {
		t.Fatalf("got %d profiles, %d errors: %v", len(ps), len(errs), errs)
	}
}

func eq[T comparable](t *testing.T, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("got %v, want %v", got, want)
	}
}

// TestRealLinks parses and xray-builds real links from PINGO_TEST_LINKS (newline separated);
// skipped when unset, so real credentials never live in the repo.
func TestRealLinks(t *testing.T) {
	env := os.Getenv("PINGO_TEST_LINKS")
	if env == "" {
		t.Skip("PINGO_TEST_LINKS not set")
	}
	ps, errs := ParseMany(env)
	for _, e := range errs {
		t.Error(e)
	}
	for _, p := range ps {
		ob, err := p.Outbound(OutboundOptions{Mux: true})
		if err != nil {
			t.Fatalf("%s: %v", p.Name, err)
		}
		buildWithXray(t, ob)
		t.Logf("OK %-28q %s %s:%d net=%s sec=%s mux=%v warnings=%v", p.Name, p.Protocol, p.Address, p.Port, p.Network, p.Security, ob["mux"] != nil, p.Warnings)
	}
}
