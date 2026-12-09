package profile

import (
	"encoding/json"
	"strings"
	"testing"
)

// Shaped like a Marzban "v2ray-json" subscription: one full client config per server.
const xraySub = `[
 {"remarks": "🇩🇪 Germany", "dns": {"tag": "dns-module", "servers": ["https://8.8.8.8/dns-query"]},
  "inbounds": [{"tag": "socks", "port": 10808, "protocol": "socks"}],
  "outbounds": [
   {"tag": "proxy", "protocol": "vless",
    "settings": {"vnext": [{"address": "203.0.113.7", "port": 443,
      "users": [{"id": "11111111-2222-3333-4444-555555555555", "flow": "xtls-rprx-vision", "encryption": "none"}]}]},
    "streamSettings": {"network": "tcp", "security": "reality",
      "realitySettings": {"serverName": "www.example.com", "fingerprint": "chrome",
        "publicKey": "PUBKEY", "shortId": "ab12", "spiderX": "/"}}},
   {"tag": "direct", "protocol": "freedom"}, {"tag": "block", "protocol": "blackhole"}],
  "routing": {"rules": []}},
 {"remarks": "WS TLS", "outbounds": [
   {"tag": "proxy", "protocol": "vmess",
    "settings": {"vnext": [{"address": "cdn.example.com", "port": "8443",
      "users": [{"id": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee", "security": "auto", "alterId": 0}]}]},
    "streamSettings": {"network": "ws", "security": "tls",
      "wsSettings": {"path": "/ws", "headers": {"Host": "cdn.example.com"}},
      "tlsSettings": {"serverName": "cdn.example.com", "alpn": ["h2", "http/1.1"], "fingerprint": "chrome"}}}]},
 {"remarks": "Trojan gRPC", "outbounds": [
   {"tag": "fragment", "protocol": "freedom", "settings": {"fragment": {"packets": "tlshello"}}},
   {"tag": "proxy", "protocol": "trojan",
    "settings": {"servers": [{"address": "t.example.com", "port": 2083, "password": "secret"}]},
    "streamSettings": {"network": "grpc", "security": "tls", "grpcSettings": {"serviceName": "tg", "multiMode": true},
      "tlsSettings": {"serverName": "t.example.com"}, "sockopt": {"dialerProxy": "fragment"}}}]},
 {"remarks": "XHTTP", "outbounds": [
   {"protocol": "vless", "settings": {"address": "x.example.com", "port": 443, "id": "99999999-8888-7777-6666-555555555555", "encryption": "none"},
    "streamSettings": {"network": "xhttp", "security": "tls", "xhttpSettings": {"path": "/x", "host": "x.example.com", "mode": "packet-up", "extra": {"xPaddingBytes": "100-1000"}},
      "tlsSettings": {"serverName": "x.example.com"}}}]},
 {"remarks": "Only direct", "outbounds": [{"protocol": "freedom"}]},
 {"remarks": "Old h2", "outbounds": [{"tag": "proxy", "protocol": "vless",
    "settings": {"vnext": [{"address": "h.example.com", "port": 443, "users": [{"id": "u"}]}]},
    "streamSettings": {"network": "h2"}}]}
]`

func TestParseXrayJSON(t *testing.T) {
	if !IsXrayJSON([]byte(xraySub)) || IsXrayJSON([]byte(`{"servers": []}`)) || IsXrayJSON([]byte("vless://x")) {
		t.Fatal("IsXrayJSON detection is wrong")
	}
	ps, errs := ParseXrayJSON([]byte(xraySub))
	if len(ps) != 4 || len(errs) != 2 {
		t.Fatalf("got %d profiles, errors %v", len(ps), errs)
	}
	if !strings.Contains(errs[0].Error(), "Only direct: no server") || !strings.Contains(errs[1].Error(), `"h2" is not supported`) {
		t.Fatalf("errors: %v", errs)
	}

	v := ps[0]
	if v.Name != "🇩🇪 Germany" || v.Protocol != "vless" || v.Address != "203.0.113.7" || v.Port != 443 ||
		v.UUID != "11111111-2222-3333-4444-555555555555" || v.Flow != "xtls-rprx-vision" || v.Network != "tcp" ||
		v.Security != "reality" || v.SNI != "www.example.com" || v.PublicKey != "PUBKEY" || v.ShortID != "ab12" {
		t.Fatalf("vless reality: %+v", v)
	}
	m := ps[1]
	if m.Protocol != "vmess" || m.Port != 8443 || m.Network != "ws" || m.Path != "/ws" || m.Host != "cdn.example.com" ||
		m.Security != "tls" || len(m.ALPN) != 2 {
		t.Fatalf("vmess ws: %+v", m)
	}
	tr := ps[2]
	if tr.Protocol != "trojan" || tr.Password != "secret" || tr.Network != "grpc" || tr.ServiceName != "tg" ||
		tr.Mode != "multi" || len(tr.Warnings) != 1 {
		t.Fatalf("trojan grpc: %+v", tr)
	}
	x := ps[3]
	if x.Network != "xhttp" || x.Mode != "packet-up" || x.XHTTPExtra != `{"xPaddingBytes": "100-1000"}` || x.Encryption != "none" {
		t.Fatalf("xhttp flat settings: %+v", x)
	}

	// Each server gets its own stable stand-in link, the same on every refresh.
	again, _ := ParseXrayJSON([]byte(xraySub))
	seen := map[string]bool{}
	for i, p := range ps {
		if !strings.HasPrefix(p.Link, "xray-json:") || seen[p.Link] || again[i].Link != p.Link {
			t.Fatalf("link %d: %q", i, p.Link)
		}
		seen[p.Link] = true
		// And every one builds back into a working outbound.
		ob, err := p.Outbound(OutboundOptions{})
		if err != nil {
			t.Fatalf("%s: %v", p.Name, err)
		}
		if _, err := json.Marshal(ob); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseXrayJSONSingleObject(t *testing.T) {
	one := `{"remarks": "Solo", "outbounds": [{"protocol": "shadowsocks",
	  "settings": {"servers": [{"address": "s.example.com", "port": 8388, "method": "2022-blake3-aes-128-gcm", "password": "pw"}]}}]}`
	ps, errs := ParseXrayJSON([]byte(one))
	if len(ps) != 1 || len(errs) != 0 || ps[0].Method != "2022-blake3-aes-128-gcm" || ps[0].Name != "Solo" {
		t.Fatalf("%+v %v", ps, errs)
	}
}
