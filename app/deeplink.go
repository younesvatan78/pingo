package main

import (
	"net/url"
	"strings"
)

// pingo:// links let a website or a chat hand Pingo a subscription or a server in one click.
// They only fill in the Add page: the user still presses Add, since any page can open them.
//
//	pingo://import/<url or share link>          (as Hiddify; the rest may be percent-encoded)
//	pingo://install-config?url=<encoded url>    (as Clash and v2rayNG)
//	pingo://add?url=<encoded url>
//
// In the import form everything after "import/" is the payload, #name included (share
// links carry their server's name there). In the query forms a #fragment is ignored.
const linkScheme = "pingo://"

// linkPayloads are the kinds of text a link may carry: a subscription address or share links.
var linkPayloads = []string{"https://", "http://", "vless://", "vmess://", "trojan://", "ss://",
	"hysteria2://", "hy2://", "wireguard://", "wg://", "socks://"}

// parseLink returns what a pingo:// link carries, or "" when arg is not one Pingo accepts.
func parseLink(arg string) string {
	arg = strings.TrimSpace(arg)
	if len(arg) < len(linkScheme) || !strings.EqualFold(arg[:len(linkScheme)], linkScheme) {
		return ""
	}
	rest := arg[len(linkScheme):]
	var payload string
	if p, ok := cutFold(rest, "import/"); ok {
		payload = p
		if u, err := url.PathUnescape(p); err == nil && !hasPayloadPrefix(p) {
			payload = u
		}
	} else {
		u, err := url.Parse(arg)
		if err != nil {
			return ""
		}
		switch strings.ToLower(u.Host) {
		case "install-config", "add", "import":
			payload = u.Query().Get("url")
		default:
			return ""
		}
	}
	payload = strings.TrimSpace(payload)
	if !hasPayloadPrefix(payload) || strings.ContainsAny(payload, "\r\n") || len(payload) > 8<<10 {
		return ""
	}
	return payload
}

// linkFromArgs finds a pingo:// link among command-line arguments.
func linkFromArgs(args []string) string {
	for _, a := range args {
		if p := parseLink(a); p != "" {
			return p
		}
	}
	return ""
}

func hasPayloadPrefix(s string) bool {
	for _, p := range linkPayloads {
		if len(s) > len(p) && strings.EqualFold(s[:len(p)], p) {
			return true
		}
	}
	return false
}

func cutFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return "", false
}
