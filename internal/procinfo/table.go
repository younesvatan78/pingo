package procinfo

import (
	"encoding/binary"
	"net/netip"
)

// scanTable walks a MIB_{TCP,UDP}{,6}TABLE_OWNER_PID: a DWORD count, then fixed-size rows.
// Ports are stored in network byte order in the low two bytes of a DWORD.
func scanTableFor(tbl []byte, network string, v6 bool, addr netip.Addr, port uint16) (uint32, bool) {
	var rowSize, addrOff, portOff, pidOff, addrLen int
	switch {
	case network == "tcp" && !v6: // state, localAddr, localPort, remoteAddr, remotePort, pid
		rowSize, addrOff, portOff, pidOff, addrLen = 24, 4, 8, 20, 4
	case network == "tcp" && v6: // localAddr[16], scope, localPort, remoteAddr[16], scope, remotePort, state, pid
		rowSize, addrOff, portOff, pidOff, addrLen = 56, 0, 20, 52, 16
	case !v6: // localAddr, localPort, pid
		rowSize, addrOff, portOff, pidOff, addrLen = 12, 0, 4, 8, 4
	default: // localAddr[16], scope, localPort, pid
		rowSize, addrOff, portOff, pidOff, addrLen = 28, 0, 20, 24, 16
	}
	n := int(binary.LittleEndian.Uint32(tbl))
	rows := tbl[4:]
	if n*rowSize > len(rows) {
		n = len(rows) / rowSize
	}
	var wildcard uint32
	found := false
	for i := range n {
		r := rows[i*rowSize : (i+1)*rowSize]
		if uint16(r[portOff])<<8|uint16(r[portOff+1]) != port {
			continue
		}
		a, _ := netip.AddrFromSlice(r[addrOff : addrOff+addrLen])
		pid := binary.LittleEndian.Uint32(r[pidOff:])
		if a == addr {
			return pid, true
		}
		if a.IsUnspecified() && !found { // UDP sockets are often bound to 0.0.0.0
			wildcard, found = pid, true
		}
	}
	return wildcard, found
}
