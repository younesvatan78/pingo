package profile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Some panels (Marzban and others, depending on their settings and the client's User-Agent)
// serve a subscription as full Xray client configs instead of share links: a JSON array of
// objects, or a single object, each with "remarks" (the server's name) and "outbounds".
// ParseXrayJSON reads the proxy outbound of each config into a Profile. Everything else in
// those configs (their DNS, routing, inbounds) is Pingo's own job and is ignored.

// IsXrayJSON reports whether a subscription body looks like Xray JSON configs.
func IsXrayJSON(body []byte) bool {
	b := bytes.TrimSpace(body)
	return len(b) > 0 && (b[0] == '[' || b[0] == '{') && bytes.Contains(b, []byte(`"outbounds"`))
}

// ParseXrayJSON returns a profile per config, and why each config it skipped was skipped.
func ParseXrayJSON(body []byte) ([]*Profile, []error) {
	b := bytes.TrimSpace(body)
	var configs []json.RawMessage
	if len(b) > 0 && b[0] == '{' {
		configs = []json.RawMessage{b}
	} else if err := json.Unmarshal(b, &configs); err != nil {
		return nil, []error{fmt.Errorf("unreadable Xray JSON subscription: %v", err)}
	}
	var (
		out  []*Profile
		errs []error
	)
	for i, raw := range configs {
		var c struct {
			Remarks   string            `json:"remarks"`
			Outbounds []json.RawMessage `json:"outbounds"`
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			errs = append(errs, fmt.Errorf("config %d: %v", i+1, err))
			continue
		}
		name := strings.TrimSpace(c.Remarks)
		if name == "" {
			name = fmt.Sprintf("Server %d", i+1)
		}
		ob, err := pickOutbound(c.Outbounds)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", name, err))
			continue
		}
		p, err := fromOutbound(ob)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %v", name, err))
			continue
		}
		p.Name = name
		// No share link exists; a hash of the outbound stands in for it, so refreshing the
		// subscription recognises the same server (and keeps its ID and ping).
		sum := sha256.Sum256(ob.raw)
		p.Link = "xray-json:" + hex.EncodeToString(sum[:12])
		out = append(out, p)
	}
	return out, errs
}

// xOutbound is the part of an Xray outbound Pingo reads.
type xOutbound struct {
	Tag      string          `json:"tag"`
	Protocol string          `json:"protocol"`
	Settings json.RawMessage `json:"settings"`
	Stream   *xStream        `json:"streamSettings"`
	raw      []byte
}

var proxyProtocols = map[string]bool{"vless": true, "vmess": true, "trojan": true, "shadowsocks": true,
	"socks": true, "hysteria": true, "hysteria2": true, "wireguard": true}

// pickOutbound takes the outbound tagged "proxy" (the convention), else the first proxy one.
func pickOutbound(list []json.RawMessage) (*xOutbound, error) {
	var first *xOutbound
	for _, raw := range list {
		ob := &xOutbound{raw: raw}
		if json.Unmarshal(raw, ob) != nil || !proxyProtocols[ob.Protocol] {
			continue
		}
		if ob.Tag == "proxy" {
			return ob, nil
		}
		if first == nil {
			first = ob
		}
	}
	if first == nil {
		return nil, errors.New("no server in this config")
	}
	return first, nil
}

// xServer covers both settings layouts: the classic one (vnext/servers lists, users inside)
// and the flat one newer Xray also accepts.
type xServer struct {
	Address  string  `json:"address"`
	Port     xPort   `json:"port"`
	ID       string  `json:"id"`
	Flow     string  `json:"flow"`
	Enc      string  `json:"encryption"`
	Security string  `json:"security"`
	AlterID  int     `json:"alterId"`
	Password string  `json:"password"`
	Method   string  `json:"method"`
	User     string  `json:"user"`
	Pass     string  `json:"pass"`
	Users    []xUser `json:"users"`
}

type xUser struct {
	ID       string `json:"id"`
	Flow     string `json:"flow"`
	Enc      string `json:"encryption"`
	Security string `json:"security"`
	AlterID  int    `json:"alterId"`
	User     string `json:"user"`
	Pass     string `json:"pass"`
	Password string `json:"password"`
}

// xPort accepts a number or a numeric string.
type xPort int

func (p *xPort) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		return nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return fmt.Errorf("bad port %s", b)
	}
	*p = xPort(n)
	return nil
}

func fromOutbound(ob *xOutbound) (*Profile, error) {
	if ob.Protocol == "wireguard" {
		return fromWireGuard(ob)
	}
	var st struct {
		xServer
		Vnext   []xServer `json:"vnext"`
		Servers []xServer `json:"servers"`
		Version int       `json:"version"`
	}
	if len(ob.Settings) > 0 {
		if err := json.Unmarshal(ob.Settings, &st); err != nil {
			return nil, fmt.Errorf("settings: %v", err)
		}
	}
	srv := st.xServer
	if len(st.Vnext) > 0 {
		srv = st.Vnext[0]
	} else if len(st.Servers) > 0 {
		srv = st.Servers[0]
	}
	if len(srv.Users) > 0 {
		u := srv.Users[0]
		srv.ID, srv.Flow, srv.Enc, srv.Security, srv.AlterID = u.ID, u.Flow, u.Enc, u.Security, u.AlterID
		if u.User != "" {
			srv.User, srv.Pass = u.User, u.Pass
		}
		if u.Password != "" && srv.Password == "" {
			srv.Password = u.Password
		}
	}
	p := &Profile{Protocol: ob.Protocol, Address: srv.Address, Port: int(srv.Port)}
	switch ob.Protocol {
	case "vless":
		p.UUID, p.Flow, p.Encryption = srv.ID, srv.Flow, orDefault(srv.Enc, "none")
	case "vmess":
		p.UUID, p.VMessSecurity, p.AlterID = srv.ID, srv.Security, srv.AlterID
	case "trojan":
		p.Password = srv.Password
	case "shadowsocks":
		p.Password, p.Method = srv.Password, srv.Method
	case "socks":
		p.Username, p.Password = srv.User, srv.Pass
	case "hysteria", "hysteria2":
		p.Protocol = "hysteria2"
	}
	if p.Address == "" || p.Port <= 0 || p.Port > 65535 {
		return nil, errors.New("server address or port missing")
	}
	if (p.Protocol == "vless" || p.Protocol == "vmess") && p.UUID == "" {
		return nil, errors.New("user id missing")
	}
	if ob.Stream != nil {
		if err := ob.Stream.apply(p); err != nil {
			return nil, err
		}
	}
	if p.Protocol == "hysteria2" && p.Security == "" {
		p.Security = "tls"
	}
	return p, nil
}

func fromWireGuard(ob *xOutbound) (*Profile, error) {
	var s struct {
		SecretKey string   `json:"secretKey"`
		Address   []string `json:"address"`
		MTU       int      `json:"mtu"`
		Reserved  []int    `json:"reserved"`
		Peers     []struct {
			PublicKey    string `json:"publicKey"`
			PreSharedKey string `json:"preSharedKey"`
			Endpoint     string `json:"endpoint"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(ob.Settings, &s); err != nil {
		return nil, fmt.Errorf("settings: %v", err)
	}
	if len(s.Peers) == 0 || s.SecretKey == "" {
		return nil, errors.New("wireguard peer or key missing")
	}
	host, port, err := net.SplitHostPort(s.Peers[0].Endpoint)
	if err != nil {
		return nil, fmt.Errorf("wireguard endpoint: %v", err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return nil, fmt.Errorf("wireguard endpoint port: %v", err)
	}
	return &Profile{Protocol: "wireguard", Address: host, Port: n, PrivateKey: s.SecretKey,
		PeerPublic: s.Peers[0].PublicKey, PreSharedKey: s.Peers[0].PreSharedKey,
		LocalAddress: s.Address, MTU: s.MTU, Reserved: s.Reserved}, nil
}

type xStream struct {
	Network  string `json:"network"`
	Security string `json:"security"`
	TLS      *struct {
		ServerName    string   `json:"serverName"`
		Fingerprint   string   `json:"fingerprint"`
		ALPN          []string `json:"alpn"`
		AllowInsecure bool     `json:"allowInsecure"`
		Pinned        string   `json:"pinnedPeerCertSha256"`
		ECH           string   `json:"echConfigList"`
	} `json:"tlsSettings"`
	Reality *struct {
		ServerName  string `json:"serverName"`
		Fingerprint string `json:"fingerprint"`
		PublicKey   string `json:"publicKey"`
		Password    string `json:"password"` // newer name for publicKey
		ShortID     string `json:"shortId"`
		SpiderX     string `json:"spiderX"`
		MLDSA65     string `json:"mldsa65Verify"`
	} `json:"realitySettings"`
	Raw         *xRaw  `json:"rawSettings"`
	TCP         *xRaw  `json:"tcpSettings"`
	WS          *xHTTP `json:"wsSettings"`
	HTTPUpgrade *xHTTP `json:"httpupgradeSettings"`
	XHTTP       *xHTTP `json:"xhttpSettings"`
	SplitHTTP   *xHTTP `json:"splithttpSettings"`
	GRPC        *struct {
		ServiceName string `json:"serviceName"`
		Authority   string `json:"authority"`
		MultiMode   bool   `json:"multiMode"`
	} `json:"grpcSettings"`
	KCP *struct {
		Seed   string `json:"seed"`
		Header struct {
			Type string `json:"type"`
		} `json:"header"`
	} `json:"kcpSettings"`
	Hysteria *struct {
		Auth string `json:"auth"`
	} `json:"hysteriaSettings"`
	FinalMask *struct {
		UDP []struct {
			Type     string `json:"type"`
			Settings struct {
				Password string `json:"password"`
			} `json:"settings"`
		} `json:"udp"`
		QUIC *struct {
			UDPHop *struct {
				Ports string `json:"ports"`
			} `json:"udpHop"`
		} `json:"quicParams"`
	} `json:"finalmask"`
	Sockopt *struct {
		DialerProxy string `json:"dialerProxy"`
	} `json:"sockopt"`
}

type xRaw struct {
	Header struct {
		Type    string `json:"type"`
		Request struct {
			Path    []string            `json:"path"`
			Headers map[string][]string `json:"headers"`
		} `json:"request"`
	} `json:"header"`
}

type xHTTP struct {
	Path    string            `json:"path"`
	Host    string            `json:"host"`
	Mode    string            `json:"mode"`
	Headers map[string]string `json:"headers"`
	Extra   json.RawMessage   `json:"extra"`
}

func (s *xStream) apply(p *Profile) error {
	if s.Sockopt != nil && s.Sockopt.DialerProxy != "" {
		// Chained through another outbound (often a "fragment" one); the server itself is
		// usually still reachable directly, so import it and say so.
		p.Warnings = append(p.Warnings, "the panel chains this server through "+s.Sockopt.DialerProxy+", which Pingo ignores")
	}
	net := strings.ToLower(s.Network)
	switch net {
	case "", "tcp", "raw":
		p.Network = "tcp"
		r := s.Raw
		if r == nil {
			r = s.TCP
		}
		if r != nil && r.Header.Type == "http" {
			p.HeaderType = "http"
			if len(r.Header.Request.Path) > 0 {
				p.Path = r.Header.Request.Path[0]
			}
			p.Host = strings.Join(r.Header.Request.Headers["Host"], ",")
		}
	case "ws", "websocket":
		p.Network = "ws"
		p.Path, p.Host = s.WS.get()
	case "httpupgrade":
		p.Network = "httpupgrade"
		p.Path, p.Host = s.HTTPUpgrade.get()
	case "xhttp", "splithttp":
		p.Network = "xhttp"
		x := s.XHTTP
		if x == nil {
			x = s.SplitHTTP
		}
		p.Path, p.Host = x.get()
		if x != nil {
			p.Mode = x.Mode
			if len(x.Extra) > 0 && string(x.Extra) != "null" {
				p.XHTTPExtra = string(x.Extra)
			}
		}
	case "grpc", "gun":
		p.Network = "grpc"
		if s.GRPC != nil {
			p.ServiceName, p.Authority = s.GRPC.ServiceName, s.GRPC.Authority
			if s.GRPC.MultiMode {
				p.Mode = "multi"
			}
		}
	case "kcp", "mkcp":
		p.Network = "kcp"
		if s.KCP != nil {
			p.Seed, p.HeaderType = s.KCP.Seed, s.KCP.Header.Type
		}
	case "hysteria":
		if s.Hysteria != nil {
			p.Password = s.Hysteria.Auth
		}
		p.Network = ""
	default:
		return fmt.Errorf("transport %q is not supported", s.Network)
	}
	if s.FinalMask != nil {
		for _, m := range s.FinalMask.UDP {
			if m.Type == "salamander" {
				p.ObfsPassword = m.Settings.Password
			}
		}
		if s.FinalMask.QUIC != nil && s.FinalMask.QUIC.UDPHop != nil {
			p.HopPorts = s.FinalMask.QUIC.UDPHop.Ports
		}
	}

	switch strings.ToLower(s.Security) {
	case "", "none":
	case "tls":
		p.Security = "tls"
		if t := s.TLS; t != nil {
			p.SNI, p.Fingerprint, p.ALPN, p.PinnedCertSHA, p.ECHConfigList = t.ServerName, t.Fingerprint, t.ALPN, t.Pinned, t.ECH
			if t.AllowInsecure && t.Pinned == "" {
				p.Warnings = append(p.Warnings, "server uses an insecure certificate")
			}
		}
	case "reality":
		p.Security = "reality"
		if r := s.Reality; r != nil {
			p.SNI, p.Fingerprint, p.ShortID, p.SpiderX, p.MLDSA65Verify = r.ServerName, r.Fingerprint, r.ShortID, r.SpiderX, r.MLDSA65
			p.PublicKey = orDefault(r.PublicKey, r.Password)
		}
		if p.PublicKey == "" {
			return errors.New("reality public key missing")
		}
	default:
		return fmt.Errorf("security %q is not supported", s.Security)
	}
	return nil
}

func (h *xHTTP) get() (path, host string) {
	if h == nil {
		return "", ""
	}
	host = h.Host
	if host == "" {
		host = h.Headers["Host"]
	}
	return h.Path, host
}
