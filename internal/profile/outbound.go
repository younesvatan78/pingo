package profile

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// OutboundOptions are client-side choices that are not part of the share link.
type OutboundOptions struct {
	Tag string
	// Mux multiplexes TCP flows over a few server connections and UDP over XUDP. It cuts the
	// number of connections to the server (one REALITY handshake per flow without it).
	// Ignored where it does not apply (Vision flow, hysteria2, wireguard, socks, xhttp).
	Mux bool
}

// Outbound returns the xray outbound object for p.
func (p *Profile) Outbound(o OutboundOptions) (map[string]any, error) {
	if o.Tag == "" {
		o.Tag = "proxy"
	}
	ob := map[string]any{"tag": o.Tag}
	var settings map[string]any
	switch p.Protocol {
	case "vless":
		settings = map[string]any{"address": p.Address, "port": p.Port, "id": p.UUID,
			"encryption": p.Encryption, "flow": p.Flow}
	case "vmess":
		sec := p.VMessSecurity
		if sec == "" {
			sec = "auto"
		}
		settings = map[string]any{"address": p.Address, "port": p.Port, "id": p.UUID, "security": sec}
	case "trojan":
		settings = map[string]any{"address": p.Address, "port": p.Port, "password": p.Password}
	case "shadowsocks":
		settings = map[string]any{"address": p.Address, "port": p.Port, "method": p.Method, "password": p.Password}
	case "socks":
		settings = map[string]any{"address": p.Address, "port": p.Port}
		if p.Username != "" {
			settings["user"], settings["pass"] = p.Username, p.Password
		}
	case "hysteria2":
		ob["protocol"] = "hysteria"
		ob["settings"] = map[string]any{"version": 2, "address": p.Address, "port": p.Port}
		ob["streamSettings"] = p.hysteriaStream()
		return ob, nil
	case "wireguard":
		ob["protocol"] = "wireguard"
		peer := map[string]any{"publicKey": p.PeerPublic,
			"endpoint": net.JoinHostPort(p.Address, strconv.Itoa(p.Port))}
		if p.PreSharedKey != "" {
			peer["preSharedKey"] = p.PreSharedKey
		}
		s := map[string]any{"secretKey": p.PrivateKey, "address": p.LocalAddress, "peers": []any{peer}}
		if p.MTU > 0 {
			s["mtu"] = p.MTU
		}
		if len(p.Reserved) > 0 {
			s["reserved"] = p.Reserved
		}
		ob["settings"] = s
		return ob, nil
	default:
		return nil, fmt.Errorf("protocol %q has no outbound builder", p.Protocol)
	}
	ob["protocol"] = p.Protocol
	ob["settings"] = settings
	if p.Protocol != "socks" {
		stream, err := p.stream()
		if err != nil {
			return nil, err
		}
		ob["streamSettings"] = stream
	}
	if o.Mux && p.muxAllowed() {
		ob["mux"] = map[string]any{"enabled": true, "concurrency": 8,
			"xudpConcurrency": 16, "xudpProxyUDP443": "reject"}
	}
	return ob, nil
}

// muxAllowed: Vision (xtls-rprx-vision) needs raw TLS per connection, xhttp has its own
// multiplexing (xmux), and shadowsocks/socks have no mux.cool support.
func (p *Profile) muxAllowed() bool {
	switch p.Protocol {
	case "vless", "vmess", "trojan":
	default:
		return false
	}
	return p.Flow == "" && p.Network != "xhttp"
}

func (p *Profile) stream() (map[string]any, error) {
	s := map[string]any{"network": p.Network}
	if p.Network == "" {
		s["network"] = "tcp"
	}
	switch p.Network {
	case "", "tcp":
		if p.HeaderType == "http" {
			req := map[string]any{"path": []string{orDefault(p.Path, "/")}}
			if p.Host != "" {
				req["headers"] = map[string]any{"Host": splitList(p.Host)}
			}
			s["rawSettings"] = map[string]any{"header": map[string]any{"type": "http", "request": req}}
		}
	case "ws":
		s["wsSettings"] = map[string]any{"path": orDefault(p.Path, "/"), "host": p.Host}
	case "httpupgrade":
		s["httpupgradeSettings"] = map[string]any{"path": orDefault(p.Path, "/"), "host": p.Host}
	case "grpc":
		s["grpcSettings"] = map[string]any{"serviceName": p.ServiceName, "authority": p.Authority,
			"multiMode": p.Mode == "multi"}
	case "xhttp":
		x := map[string]any{"path": orDefault(p.Path, "/"), "host": p.Host, "mode": orDefault(p.Mode, "auto")}
		if p.XHTTPExtra != "" {
			x["extra"] = json.RawMessage(p.XHTTPExtra)
		}
		s["xhttpSettings"] = x
	case "kcp":
		// xray removed kcpSettings.header/seed: the same wire format is now a finalmask
		// chain, outermost first: the obfuscation header, then mKCP's own packet crypto
		// (AES-128-GCM keyed by the seed, or the original seedless checksum).
		var masks []any
		if h := kcpHeaderMask(p.HeaderType); h != "" {
			masks = append(masks, map[string]any{"type": h})
		}
		if p.Seed != "" {
			masks = append(masks, map[string]any{"type": "mkcp-aes128gcm", "settings": map[string]any{"password": p.Seed}})
		} else {
			masks = append(masks, map[string]any{"type": "mkcp-original"})
		}
		s["kcpSettings"] = map[string]any{}
		s["finalmask"] = map[string]any{"udp": masks}
	}

	switch p.Security {
	case "tls":
		s["security"] = "tls"
		s["tlsSettings"] = p.tlsSettings()
	case "reality":
		s["security"] = "reality"
		r := map[string]any{"serverName": p.serverName(), "fingerprint": orDefault(p.Fingerprint, "chrome"),
			"publicKey": p.PublicKey, "shortId": p.ShortID, "spiderX": p.SpiderX}
		if p.MLDSA65Verify != "" {
			r["mldsa65Verify"] = p.MLDSA65Verify
		}
		s["realitySettings"] = r
	default:
		s["security"] = "none"
	}
	return s, nil
}

func (p *Profile) tlsSettings() map[string]any {
	t := map[string]any{"serverName": p.serverName(), "fingerprint": orDefault(p.Fingerprint, "chrome")}
	if len(p.ALPN) > 0 {
		t["alpn"] = p.ALPN
	}
	if p.PinnedCertSHA != "" {
		t["pinnedPeerCertSha256"] = p.PinnedCertSHA
	}
	if p.ECHConfigList != "" {
		t["echConfigList"] = p.ECHConfigList
	}
	return t
}

func (p *Profile) hysteriaStream() map[string]any {
	h := map[string]any{"version": 2, "auth": p.Password}
	// Bandwidth and port hopping live in finalmask.quicParams now; xray ignores them (with
	// only a warning) when left in hysteriaSettings.
	qp := map[string]any{}
	if p.UpMbps > 0 && p.DownMbps > 0 {
		qp["congestion"] = "brutal"
		qp["brutalUp"] = fmt.Sprintf("%d mbps", p.UpMbps)
		qp["brutalDown"] = fmt.Sprintf("%d mbps", p.DownMbps)
	}
	if p.HopPorts != "" {
		qp["udpHop"] = map[string]any{"ports": p.HopPorts}
	}
	t := p.tlsSettings()
	delete(t, "fingerprint") // QUIC: uTLS fingerprints do not apply
	if len(p.ALPN) == 0 {
		t["alpn"] = []string{"h3"}
	}
	s := map[string]any{"network": "hysteria", "hysteriaSettings": h, "security": "tls", "tlsSettings": t}
	fm := map[string]any{}
	if p.ObfsPassword != "" {
		fm["udp"] = []any{map[string]any{"type": "salamander", "settings": map[string]any{"password": p.ObfsPassword}}}
	}
	if len(qp) > 0 {
		fm["quicParams"] = qp
	}
	if len(fm) > 0 {
		s["finalmask"] = fm
	}
	return s
}

// serverName is the SNI to send: the link's sni, else the ws/xhttp host, else the address
// when it is a domain.
func (p *Profile) serverName() string {
	if p.SNI != "" {
		return p.SNI
	}
	if h := strings.Split(p.Host, ",")[0]; h != "" && (p.Network == "ws" || p.Network == "httpupgrade" || p.Network == "xhttp") {
		return h
	}
	if net.ParseIP(p.Address) == nil {
		return p.Address
	}
	return ""
}

// kcpHeaderMask maps a legacy mKCP headerType to its finalmask name.
func kcpHeaderMask(t string) string {
	switch t {
	case "srtp", "utp", "dtls", "wireguard":
		return "header-" + t
	case "wechat-video", "wechat":
		return "header-wechat"
	}
	return "" // "none", "", and "dns" (needs a domain the link does not carry)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
