//go:build linux

package procinfo

import (
	"bufio"
	"encoding/hex"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// procRoot is /proc, replaceable in tests.
var procRoot = "/proc"

// findPID finds the socket's inode in /proc/net/{tcp,udp}{,6}, then the process holding it.
func findPID(network string, src netip.AddrPort) (uint32, bool) {
	addr := src.Addr().Unmap()
	files := []string{network, network + "6"} // v4 sockets can also sit in the v6 table
	if addr.Is6() {
		files = []string{network + "6"}
	}
	for _, f := range files {
		if inode, ok := findInode(filepath.Join(procRoot, "net", f), addr, src.Port()); ok {
			return pidForInode(inode)
		}
	}
	return 0, false
}

// findInode scans a /proc/net table: "sl local_address rem_address st ... uid timeout inode".
// Addresses are hex in host (little-endian) byte order per 32-bit word; ports are hex.
func findInode(path string, addr netip.Addr, port uint16) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Scan() // header
	var wildcard uint64
	found := false
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 10 {
			continue
		}
		a, p, ok := parseHexAddr(fields[1])
		if !ok || p != port {
			continue
		}
		inode, err := strconv.ParseUint(fields[9], 10, 64)
		if err != nil || inode == 0 {
			continue
		}
		if a.Unmap() == addr {
			return inode, true
		}
		if a.IsUnspecified() && !found {
			wildcard, found = inode, true
		}
	}
	return wildcard, found
}

func parseHexAddr(s string) (netip.Addr, uint16, bool) {
	h, ps, ok := strings.Cut(s, ":")
	if !ok {
		return netip.Addr{}, 0, false
	}
	port, err := strconv.ParseUint(ps, 16, 16)
	if err != nil {
		return netip.Addr{}, 0, false
	}
	raw, err := hex.DecodeString(h)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return netip.Addr{}, 0, false
	}
	for i := 0; i < len(raw); i += 4 { // each 32-bit word is little-endian
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	a, _ := netip.AddrFromSlice(raw)
	return a, uint16(port), true
}

// Which process holds a socket is only in /proc/<pid>/fd. A full scan costs tens of
// milliseconds on a desktop, so the few programs that made recent connections are checked
// first (that finds almost every socket in well under a millisecond), and a full scan is
// done only when they don't have it, at most twice a second.
var (
	inodeMu   sync.Mutex
	inodePID  map[uint64]uint32
	inodeScan time.Time
	recent    []uint32 // owners of recent connections, newest first
)

const (
	fullScanEvery = 500 * time.Millisecond
	recentMax     = 16
)

func pidForInode(inode uint64) (uint32, bool) {
	inodeMu.Lock()
	defer inodeMu.Unlock()
	if pid, ok := inodePID[inode]; ok {
		return pid, true
	}
	for _, pid := range recent {
		if pidHasInode(pid, inode) {
			noteRecent(pid)
			return pid, true
		}
	}
	if wait := fullScanEvery - time.Since(inodeScan); wait > 0 {
		time.Sleep(wait)
	}
	inodePID, inodeScan = scanSockets(), time.Now()
	pid, ok := inodePID[inode]
	if ok {
		noteRecent(pid)
	}
	return pid, ok
}

func noteRecent(pid uint32) {
	for i, p := range recent {
		if p == pid {
			copy(recent[1:i+1], recent[:i])
			recent[0] = pid
			return
		}
	}
	if len(recent) < recentMax {
		recent = append(recent, 0)
	}
	copy(recent[1:], recent)
	recent[0] = pid
}

func pidHasInode(pid uint32, inode uint64) bool {
	found := false
	scanFDs(strconv.FormatUint(uint64(pid), 10), func(i uint64) bool {
		found = i == inode
		return !found
	})
	return found
}

func scanSockets() map[uint64]uint32 {
	out := map[uint64]uint32{}
	procs, _ := os.ReadDir(procRoot)
	for _, p := range procs {
		pid, err := strconv.ParseUint(p.Name(), 10, 32)
		if err != nil {
			continue
		}
		scanFDs(p.Name(), func(inode uint64) bool {
			out[inode] = uint32(pid)
			return true
		})
	}
	return out
}

// scanFDs calls f with the inode of each socket process pid holds, until f returns false.
func scanFDs(pid string, f func(inode uint64) bool) {
	dir := filepath.Join(procRoot, pid, "fd")
	fds, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, fd := range fds {
		l, err := os.Readlink(filepath.Join(dir, fd.Name()))
		if err != nil || !strings.HasPrefix(l, "socket:[") {
			continue
		}
		if inode, err := strconv.ParseUint(strings.TrimSuffix(l[8:], "]"), 10, 64); err == nil && !f(inode) {
			return
		}
	}
}

func describe(pid uint32) App {
	dir := filepath.Join(procRoot, strconv.FormatUint(uint64(pid), 10))
	path, err := os.Readlink(filepath.Join(dir, "exe"))
	path = strings.TrimSuffix(path, " (deleted)") // the program was upgraded while running
	if err != nil || path == "" {
		comm, err := os.ReadFile(filepath.Join(dir, "comm"))
		if err != nil {
			return Unknown
		}
		c := strings.TrimSpace(string(comm))
		return App{Key: "comm:" + c, Name: c}
	}
	return App{Key: path, Name: baseName(path), Path: path}
}
