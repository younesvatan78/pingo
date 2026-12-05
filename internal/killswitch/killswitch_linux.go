//go:build linux

// Package killswitch blocks internet access outside the Pingo tunnel with an nftables table
// of its own (inet pingo_killswitch). The table stays in place if the service crashes, so
// nothing leaks until Pingo reconnects; it is removed only by Disable (the user
// disconnecting, or uninstalling). nftables rules do not survive a reboot: the service puts
// them back when it starts, before reconnecting.
//
// While enabled, these still work: loopback, the local network (private and link-local
// ranges, DHCP), traffic through or from the tunnel, and everything the Pingo service itself
// sends (it has to reach the VPN server), matched by the service's cgroup. Inbound
// connections, such as SSH from the LAN, are not touched: only outgoing packets are filtered.
package killswitch

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const table = "pingo_killswitch"

type Options struct {
	ServiceExe string // unused on Linux: the service is matched by its cgroup
	Interface  string // the tunnel interface
	TunnelV4   netip.Prefix
	TunnelV6   netip.Prefix
	AllowLAN   bool
	ExtraAllow []netip.Prefix
}

func nft(script string) error {
	path, err := exec.LookPath("nft")
	if err != nil {
		return errors.New("the kill switch needs nftables (the nft command); install the nftables package")
	}
	cmd := exec.Command(path, "-f", "-")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("nft: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// Enabled reports whether the kill switch table is in place.
func Enabled() bool {
	path, err := exec.LookPath("nft")
	if err != nil {
		return false
	}
	return exec.Command(path, "list", "table", "inet", table).Run() == nil
}

// Disable removes the kill switch table.
func Disable() error {
	if !Enabled() {
		return nil
	}
	return nft("delete table inet " + table + "\n")
}

// Enable installs (or replaces) the kill switch table in one atomic nft transaction.
func Enable(o Options) error {
	self, err := selfRule()
	if err != nil {
		return err
	}
	return nft(script(o, self))
}

func script(o Options, self string) string {
	var b strings.Builder
	// "add" then "delete" makes the delete safe when the table does not exist yet.
	fmt.Fprintf(&b, "add table inet %s\ndelete table inet %s\n", table, table)
	fmt.Fprintf(&b, "table inet %s {\n\tchain output {\n", table)
	b.WriteString("\t\ttype filter hook output priority filter - 10; policy accept;\n")
	b.WriteString("\t\toifname \"lo\" accept\n")
	if o.Interface != "" {
		fmt.Fprintf(&b, "\t\toifname %q accept\n", o.Interface)
	}
	if o.TunnelV4.IsValid() {
		fmt.Fprintf(&b, "\t\tip saddr %s accept\n", o.TunnelV4.Masked())
	}
	if o.TunnelV6.IsValid() {
		fmt.Fprintf(&b, "\t\tip6 saddr %s accept\n", o.TunnelV6.Masked())
	}
	fmt.Fprintf(&b, "\t\t%s accept\n", self)
	b.WriteString("\t\tudp sport 68 udp dport 67 accept\n") // DHCPv4
	b.WriteString("\t\tudp sport 546 udp dport 547 accept\n")
	b.WriteString("\t\ticmpv6 type { nd-router-solicit, nd-neighbor-solicit, nd-neighbor-advert } accept\n")
	if o.AllowLAN {
		b.WriteString("\t\tip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, 224.0.0.0/4, 255.255.255.255 } accept\n")
		b.WriteString("\t\tip6 daddr { fe80::/10, fc00::/7, ff00::/8 } accept\n")
	}
	for _, p := range o.ExtraAllow {
		if p.Addr().Is4() {
			fmt.Fprintf(&b, "\t\tip daddr %s accept\n", p.Masked())
		} else {
			fmt.Fprintf(&b, "\t\tip6 daddr %s accept\n", p.Masked())
		}
	}
	b.WriteString("\t\treject\n\t}\n}\n")
	return b.String()
}

// selfRule matches this process's own traffic: by its cgroup (v2), which every process
// systemd starts for pingo.service shares, or else, on systems still on cgroup v1, by
// running as root.
func selfRule() (string, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return "", err
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		path, ok := strings.CutPrefix(sc.Text(), "0::")
		if !ok {
			continue
		}
		path = strings.Trim(path, "/")
		if path == "" {
			break // the root cgroup would match everything
		}
		level := strings.Count(path, "/") + 1
		return "socket cgroupv2 level " + strconv.Itoa(level) + " " + strconv.Quote(path), nil
	}
	return "meta skuid 0", nil
}
