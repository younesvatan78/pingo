package profile

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// splitLink separates "scheme://rest#name" into rest and the decoded name. The fragment is
// cut by hand because real-world names contain characters url.Parse rejects.
func splitLink(link string) (rest, name string) {
	_, rest, _ = strings.Cut(link, "://")
	if i := strings.IndexByte(rest, '#'); i >= 0 {
		name = rest[i+1:]
		rest = rest[:i]
		if n, err := url.PathUnescape(name); err == nil {
			name = n
		}
	}
	return rest, strings.TrimSpace(name)
}

// hostPort parses "host:port" (with [ipv6] support).
func hostPort(s string) (string, int, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return "", 0, fmt.Errorf("bad address %q", s)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return "", 0, fmt.Errorf("bad port %q", port)
	}
	return host, n, nil
}

// decodeB64 accepts standard and URL alphabets, padded or not, with stray whitespace.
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

func truthy(s string) bool {
	s = strings.ToLower(s)
	return s == "1" || s == "true" || s == "yes"
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// applyStream reads the transport and security parameters shared by vless and trojan links
// (and by vmess, after its JSON is mapped onto the same names).
func (p *Profile) applyStream(q url.Values, defaultSecurity string) error {
	p.Network = strings.ToLower(q.Get("type"))
	switch p.Network {
	case "", "raw":
		p.Network = "tcp"
	case "tcp", "ws", "grpc", "httpupgrade", "xhttp", "kcp":
	case "websocket":
		p.Network = "ws"
	case "splithttp":
		p.Network = "xhttp"
	case "mkcp":
		p.Network = "kcp"
	case "h2", "http", "quic":
		return fmt.Errorf("transport %q was removed from xray; ask your provider for an xhttp link", p.Network)
	default:
		return fmt.Errorf("unknown transport %q", p.Network)
	}
	p.HeaderType = q.Get("headerType")
	p.Host = q.Get("host")
	p.Path = q.Get("path")
	p.ServiceName = q.Get("serviceName")
	p.Authority = q.Get("authority")
	p.Mode = q.Get("mode")
	p.Seed = q.Get("seed")
	p.XHTTPExtra = q.Get("extra")
	if p.XHTTPExtra != "" && !json.Valid([]byte(p.XHTTPExtra)) {
		p.warn("ignored invalid xhttp extra settings")
		p.XHTTPExtra = ""
	}

	p.Security = strings.ToLower(q.Get("security"))
	if p.Security == "" {
		p.Security = defaultSecurity
	}
	switch p.Security {
	case "none", "tls", "reality":
	case "xtls":
		return errors.New(`security "xtls" was removed from xray`)
	default:
		return fmt.Errorf("unknown security %q", p.Security)
	}
	p.SNI = q.Get("sni")
	if p.SNI == "" {
		p.SNI = q.Get("peer") // older trojan links
	}
	p.Fingerprint = q.Get("fp")
	p.ALPN = splitList(q.Get("alpn"))
	p.PinnedCertSHA = q.Get("pcs")
	p.ECHConfigList = q.Get("ech")
	p.PublicKey = q.Get("pbk")
	p.ShortID = q.Get("sid")
	p.SpiderX = q.Get("spx")
	p.MLDSA65Verify = q.Get("pqv")
	if p.Security == "tls" && (truthy(q.Get("allowInsecure")) || truthy(q.Get("insecure"))) && p.PinnedCertSHA == "" {
		// xray removed allowInsecure on 2026-06-01: a config with it does not start at all.
		p.warn("the link asks to skip certificate checks, which xray no longer allows; if the server uses a self-signed certificate this server will not connect (ask your provider for a link with pcs=)")
	}
	return nil
}

// vless://uuid@host:port?params#name and trojan://password@host:port?params#name
func parseVLESSLike(link, proto string) (*Profile, error) {
	rest, name := splitLink(link)
	u, err := url.Parse(proto + "://" + rest)
	if err != nil {
		return nil, err
	}
	if u.User == nil {
		return nil, errors.New("missing user part")
	}
	host, port, err := hostPort(u.Host)
	if err != nil {
		return nil, err
	}
	p := &Profile{Name: name, Protocol: proto, Address: host, Port: port}
	q := u.Query()
	if proto == "vless" {
		p.UUID = u.User.Username()
		p.Flow = q.Get("flow")
		p.Encryption = q.Get("encryption")
		if p.Encryption == "" {
			p.Encryption = "none"
		}
		return p, p.applyStream(q, "none")
	}
	p.Password = u.User.Username()
	if pw, ok := u.User.Password(); ok { // "user:pass" style trojan passwords
		p.Password += ":" + pw
	}
	return p, p.applyStream(q, "tls")
}

// vmess://base64(json). Ports and alterId appear as numbers or strings in the wild.
func parseVMess(link string) (*Profile, error) {
	rest, _ := splitLink(link)
	raw, err := decodeB64(rest)
	if err != nil {
		return nil, errors.New("not base64 JSON")
	}
	var v map[string]any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("bad JSON: %v", err)
	}
	str := func(k string) string {
		switch x := v[k].(type) {
		case string:
			return x
		case float64:
			return strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			return strconv.FormatBool(x)
		}
		return ""
	}
	port, err := strconv.Atoi(str("port"))
	if err != nil {
		return nil, fmt.Errorf("bad port %q", str("port"))
	}
	p := &Profile{
		Name: str("ps"), Protocol: "vmess", Address: str("add"), Port: port,
		UUID: str("id"), VMessSecurity: str("scy"),
	}
	p.AlterID, _ = strconv.Atoi(str("aid"))
	if p.AlterID > 0 {
		p.warn("alterId %d (legacy VMess MD5 auth) is not supported by xray; the server must accept alterId 0", p.AlterID)
	}
	q := url.Values{}
	set := func(k, val string) {
		if val != "" {
			q.Set(k, val)
		}
	}
	set("type", str("net"))
	set("headerType", str("type"))
	set("host", str("host"))
	set("path", str("path"))
	set("security", str("tls"))
	set("sni", str("sni"))
	set("alpn", str("alpn"))
	set("fp", str("fp"))
	set("pbk", str("pbk"))
	set("sid", str("sid"))
	set("spx", str("spx"))
	set("allowInsecure", str("allowInsecure"))
	if p.Network = str("net"); p.Network == "grpc" {
		set("serviceName", str("path"))
		set("mode", str("type")) // grpc links put gun/multi in "type"
		q.Del("headerType")
		q.Del("path")
	}
	if p.Network == "kcp" {
		set("seed", str("path"))
		q.Del("path")
	}
	return p, p.applyStream(q, "none")
}

// ss://base64url(method:password)@host:port#name  (SIP002)
// ss://method:password@host:port#name              (SIP002 with percent-encoded userinfo, used for 2022 keys)
// ss://base64(method:password@host:port)#name      (legacy)
func parseShadowsocks(link string) (*Profile, error) {
	rest, name := splitLink(link)
	rest, query, _ := strings.Cut(rest, "?")
	rest = strings.TrimSuffix(rest, "/")
	if !strings.Contains(rest, "@") {
		raw, err := decodeB64(rest)
		if err != nil {
			return nil, errors.New("bad legacy base64")
		}
		rest = string(raw)
	}
	at := strings.LastIndexByte(rest, '@')
	if at < 0 {
		return nil, errors.New("missing @host:port")
	}
	userinfo, addr := rest[:at], rest[at+1:]
	host, port, err := hostPort(addr)
	if err != nil {
		return nil, err
	}
	if ui, err := url.PathUnescape(userinfo); err == nil {
		userinfo = ui
	}
	method, password, ok := strings.Cut(userinfo, ":")
	if !ok {
		raw, err := decodeB64(userinfo)
		if err != nil {
			return nil, errors.New("bad userinfo")
		}
		method, password, ok = strings.Cut(string(raw), ":")
		if !ok {
			return nil, errors.New("userinfo is not method:password")
		}
	}
	p := &Profile{Name: name, Protocol: "shadowsocks", Address: host, Port: port,
		Method: strings.ToLower(method), Password: password}
	if q, _ := url.ParseQuery(query); q.Get("plugin") != "" {
		return nil, fmt.Errorf("shadowsocks plugin %q is not supported", strings.SplitN(q.Get("plugin"), ";", 2)[0])
	}
	switch p.Method {
	case "aes-128-gcm", "aes-256-gcm", "chacha20-poly1305", "chacha20-ietf-poly1305",
		"xchacha20-poly1305", "xchacha20-ietf-poly1305", "none", "plain",
		"2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
	default:
		return nil, fmt.Errorf("cipher %q is not supported by xray", p.Method)
	}
	return p, nil
}

// hysteria2://auth@host:port/?sni=&insecure=&obfs=salamander&obfs-password=&pinSHA256=&mport=#name
func parseHysteria2(link string) (*Profile, error) {
	rest, name := splitLink(link)
	// Port-hopping links may put a range in the port (host:20000-30000), which url.Parse
	// rejects: take the first port and keep the range for udpHop.
	var hopRange string
	authority, tail := rest, ""
	if end := strings.IndexAny(rest, "/?"); end >= 0 {
		authority, tail = rest[:end], rest[end:]
	}
	if i := strings.LastIndexByte(authority, ':'); i >= 0 && strings.ContainsAny(authority[i+1:], "-,") {
		hopRange = authority[i+1:]
		first := strings.FieldsFunc(hopRange, func(r rune) bool { return r == '-' || r == ',' })
		if len(first) == 0 {
			return nil, fmt.Errorf("bad port range %q", hopRange)
		}
		rest = authority[:i+1] + first[0] + tail
	}
	u, err := url.Parse("hysteria2://" + rest)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	if hopRange != "" && q.Get("mport") == "" {
		q.Set("mport", hopRange)
	}
	host, port, err := hostPort(u.Host)
	if err != nil {
		return nil, err
	}
	p := &Profile{Name: name, Protocol: "hysteria2", Address: host, Port: port,
		Network: "hysteria", Security: "tls"}
	if u.User != nil {
		p.Password = u.User.Username()
		if pw, ok := u.User.Password(); ok {
			p.Password += ":" + pw
		}
	}
	p.SNI = q.Get("sni")
	p.ALPN = splitList(q.Get("alpn"))
	p.PinnedCertSHA = strings.ReplaceAll(q.Get("pinSHA256"), ":", "")
	if obfs := q.Get("obfs"); obfs != "" {
		if obfs != "salamander" {
			return nil, fmt.Errorf("hysteria2 obfs %q is not supported", obfs)
		}
		p.ObfsPassword = q.Get("obfs-password")
	}
	p.HopPorts = q.Get("mport")
	p.UpMbps, _ = strconv.Atoi(strings.TrimSuffix(q.Get("upmbps"), "mbps"))
	p.DownMbps, _ = strconv.Atoi(strings.TrimSuffix(q.Get("downmbps"), "mbps"))
	if truthy(q.Get("insecure")) && p.PinnedCertSHA == "" {
		p.warn("the link asks to skip certificate checks, which xray no longer allows; if the server uses a self-signed certificate this server will not connect")
	}
	return p, nil
}

// wireguard://privatekey@host:port?publickey=&presharedkey=&address=&reserved=1,2,3&mtu=#name
func parseWireGuard(link string) (*Profile, error) {
	rest, name := splitLink(link)
	u, err := url.Parse("wireguard://" + rest)
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u.Host)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	p := &Profile{Name: name, Protocol: "wireguard", Address: host, Port: port,
		PeerPublic: q.Get("publickey"), PreSharedKey: q.Get("presharedkey"),
		LocalAddress: splitList(q.Get("address"))}
	if u.User != nil {
		p.PrivateKey = u.User.Username()
	}
	if p.PrivateKey == "" {
		p.PrivateKey = q.Get("privatekey")
	}
	for _, r := range splitList(q.Get("reserved")) {
		n, err := strconv.Atoi(r)
		if err != nil || n < 0 || n > 255 {
			return nil, fmt.Errorf("bad reserved byte %q", r)
		}
		p.Reserved = append(p.Reserved, n)
	}
	p.MTU, _ = strconv.Atoi(q.Get("mtu"))
	if len(p.LocalAddress) == 0 {
		return nil, errors.New("missing address= (the interface address)")
	}
	return p, nil
}

// socks://base64(user:pass)@host:port#name, or socks5://user:pass@host:port#name
func parseSocks(link string) (*Profile, error) {
	rest, name := splitLink(link)
	u, err := url.Parse("socks://" + rest)
	if err != nil {
		return nil, err
	}
	host, port, err := hostPort(u.Host)
	if err != nil {
		return nil, err
	}
	p := &Profile{Name: name, Protocol: "socks", Address: host, Port: port}
	if u.User != nil {
		if pw, ok := u.User.Password(); ok {
			p.Username, p.Password = u.User.Username(), pw
		} else if raw, err := decodeB64(u.User.Username()); err == nil {
			p.Username, p.Password, _ = strings.Cut(string(raw), ":")
		}
	}
	return p, nil
}
