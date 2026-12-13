package procinfo

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

// The Windows table layout is plain bytes, so it can be checked anywhere.
func TestScanTCP4Table(t *testing.T) {
	row := func(addr [4]byte, port uint16, pid uint32) []byte {
		r := make([]byte, 24)
		copy(r[4:8], addr[:])
		r[8], r[9] = byte(port>>8), byte(port)
		binary.LittleEndian.PutUint32(r[20:], pid)
		return r
	}
	tbl := binary.LittleEndian.AppendUint32(nil, 2)
	tbl = append(tbl, row([4]byte{172, 18, 0, 1}, 50000, 111)...)
	tbl = append(tbl, row([4]byte{172, 18, 0, 1}, 50001, 222)...)
	pid, ok := scanTableFor(tbl, "tcp", false, netip.MustParseAddr("172.18.0.1"), 50001)
	if !ok || pid != 222 {
		t.Fatalf("got %d %v", pid, ok)
	}
}
