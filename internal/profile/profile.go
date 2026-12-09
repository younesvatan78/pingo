// Package profile turns share links (vless://, vmess://, trojan://, ss://, hysteria2://,
// wireguard://, socks://) into Profiles, and Profiles into xray outbound configs.
package profile

import (
	"errors"
	"fmt"
	"strings"
)

// Profile is one server, normalised from whatever link format it came from.
type Profile struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"` // vless vmess trojan shadowsocks hysteria2 wireguard socks
	Address  string `json:"address"`
	Port     int    `json:"port"`

	// Credentials.
	UUID          string `json:"uuid,omitempty"`       // vless, vmess
	Flow          string `json:"flow,omitempty"`       // vless
	Encryption    string `json:"encryption,omitempty"` // vless ("none" or VLESS encryption string)
	VMessSecurity string `json:"vmessSecurity,omitempty"`
	AlterID       int    `json:"alterId,omitempty"`
	Password      string `json:"password,omitempty"` // trojan, shadowsocks, hysteria2 auth, socks
	Method        string `json:"method,omitempty"`   // shadowsocks
	Username      string `json:"username,omitempty"` // socks

	// Transport.
	Network     string `json:"network,omitempty"` // tcp ws grpc httpupgrade xhttp kcp
	HeaderType  string `json:"headerType,omitempty"`
	Host        string `json:"host,omitempty"`
	Path        string `json:"path,omitempty"`
	ServiceName string `json:"serviceName,omitempty"` // grpc
	Authority   string `json:"authority,omitempty"`   // grpc
	Mode        string `json:"mode,omitempty"`        // grpc: gun|multi; xhttp: auto|packet-up|stream-up|stream-one
	Seed        string `json:"seed,omitempty"`        // kcp
	XHTTPExtra  string `json:"xhttpExtra,omitempty"`  // raw JSON from the link's "extra"

	// Security.
	Security      string   `json:"security,omitempty"` // none tls reality
	SNI           string   `json:"sni,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"`
	ALPN          []string `json:"alpn,omitempty"`
	PinnedCertSHA string   `json:"pinnedCertSha256,omitempty"`
	ECHConfigList string   `json:"echConfigList,omitempty"`
	PublicKey     string   `json:"publicKey,omitempty"` // reality
	ShortID       string   `json:"shortId,omitempty"`
	SpiderX       string   `json:"spiderX,omitempty"`
	MLDSA65Verify string   `json:"mldsa65Verify,omitempty"`

	// Hysteria2.
	ObfsPassword string `json:"obfsPassword,omitempty"` // salamander
	HopPorts     string `json:"hopPorts,omitempty"`     // e.g. "20000-30000"
	UpMbps       int    `json:"upMbps,omitempty"`
	DownMbps     int    `json:"downMbps,omitempty"`

	// WireGuard.
	PrivateKey   string   `json:"privateKey,omitempty"`
	PeerPublic   string   `json:"peerPublicKey,omitempty"`
	PreSharedKey string   `json:"preSharedKey,omitempty"`
	LocalAddress []string `json:"localAddress,omitempty"`
	Reserved     []int    `json:"reserved,omitempty"`
	MTU          int      `json:"mtu,omitempty"`

	// Warnings are problems that do not stop the profile from being imported but that the
	// user should see (for example "server uses an insecure certificate").
	Warnings []string `json:"warnings,omitempty"`
	// Link is the original share link, kept for export and re-parsing.
	Link string `json:"link,omitempty"`
}

var ErrUnsupported = errors.New("unsupported link")

// Parse parses one share link.
func Parse(link string) (*Profile, error) {
	link = strings.TrimSpace(link)
	scheme, _, ok := strings.Cut(link, "://")
	if !ok {
		return nil, fmt.Errorf("%w: not a link", ErrUnsupported)
	}
	var (
		p   *Profile
		err error
	)
	switch strings.ToLower(scheme) {
	case "vless":
		p, err = parseVLESSLike(link, "vless")
	case "trojan":
		p, err = parseVLESSLike(link, "trojan")
	case "vmess":
		p, err = parseVMess(link)
	case "ss":
		p, err = parseShadowsocks(link)
	case "hysteria2", "hy2":
		p, err = parseHysteria2(link)
	case "wireguard", "wg":
		p, err = parseWireGuard(link)
	case "socks", "socks5":
		p, err = parseSocks(link)
	default:
		return nil, fmt.Errorf("%w: %s://", ErrUnsupported, scheme)
	}
	if err != nil {
		return nil, fmt.Errorf("%s link: %w", strings.ToLower(scheme), err)
	}
	if err := p.validate(); err != nil {
		return nil, fmt.Errorf("%s link: %w", strings.ToLower(scheme), err)
	}
	p.Link = link
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s:%d", p.Address, p.Port)
	}
	return p, nil
}

// ParseMany parses every link in text (one per line). Lines that are not links are skipped;
// links that fail to parse are returned as errors alongside the good profiles.
func ParseMany(text string) ([]*Profile, []error) {
	if IsXrayJSON([]byte(text)) {
		return ParseXrayJSON([]byte(text))
	}
	var (
		out  []*Profile
		errs []error
	)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, "://") {
			continue
		}
		p, err := Parse(line)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		out = append(out, p)
	}
	return out, errs
}

func (p *Profile) validate() error {
	if p.Address == "" {
		return errors.New("missing server address")
	}
	if p.Port <= 0 || p.Port > 65535 {
		return fmt.Errorf("bad port %d", p.Port)
	}
	switch p.Protocol {
	case "vless", "vmess":
		if p.UUID == "" {
			return errors.New("missing user id")
		}
	case "trojan", "hysteria2":
		if p.Password == "" {
			return errors.New("missing password")
		}
	case "shadowsocks":
		if p.Method == "" || p.Password == "" {
			return errors.New("missing method or password")
		}
	case "wireguard":
		if p.PrivateKey == "" || p.PeerPublic == "" {
			return errors.New("missing private or peer public key")
		}
	}
	if p.Security == "reality" && p.PublicKey == "" {
		return errors.New("reality without public key (pbk)")
	}
	return nil
}

func (p *Profile) warn(format string, args ...any) {
	p.Warnings = append(p.Warnings, fmt.Sprintf(format, args...))
}
