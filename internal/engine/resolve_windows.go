//go:build windows

package engine

import (
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

// adapterDNSServers lists the IPv4 DNS servers configured on connected adapters other
// than Pingo's own.
func adapterDNSServers() []string {
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_INET, windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		var out []string
		seen := map[string]bool{}
		for a := first; a != nil; a = a.Next {
			if a.OperStatus != windows.IfOperStatusUp || windows.UTF16PtrToString(a.FriendlyName) == AdapterName {
				continue
			}
			for d := a.FirstDnsServerAddress; d != nil; d = d.Next {
				ip, ok := netip.AddrFromSlice(d.Address.IP())
				if !ok || !ip.Unmap().Is4() {
					continue
				}
				s := ip.Unmap().String()
				if !seen[s] {
					seen[s] = true
					out = append(out, s)
				}
			}
		}
		return out
	}
	return nil
}
