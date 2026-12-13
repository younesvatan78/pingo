//go:build linux

package procinfo

import (
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"testing"
)

func TestLookupFromProc(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		os.WriteFile(filepath.Join(root, p), []byte(s), 0o644)
	}
	// 198.18.0.1:51000 (0x0112C6 little-endian words) -> inode 777; a wildcard UDP socket on 5353.
	write("net/tcp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"+
		"   0: 010012C6:C738 0101A8C0:01BB 01 00000000:00000000 00:00000000 00000000  1000        0 777 1 0000000000000000 20 4 30 10 -1\n")
	write("net/tcp6", "  sl  local_address remote_address st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n")
	write("net/udp", "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops\n"+
		"   1: 00000000:14E9 00000000:0000 07 00000000:00000000 00:00000000 00000000  1000        0 888 2 0000000000000000 0\n")
	write("net/udp6", "header\n")
	os.MkdirAll(filepath.Join(root, "1234", "fd"), 0o755)
	os.Symlink("socket:[777]", filepath.Join(root, "1234", "fd", "5"))
	os.Symlink("/usr/bin/curl", filepath.Join(root, "1234", "exe"))
	os.MkdirAll(filepath.Join(root, "99", "fd"), 0o755)
	os.Symlink("socket:[888]", filepath.Join(root, "99", "fd", "3"))
	write("99/comm", "avahi-daemon\n")

	old := procRoot
	procRoot = root
	defer func() { procRoot = old }()

	a := Lookup("tcp", netip.MustParseAddrPort("198.18.0.1:51000"))
	if a.Name != "curl" || a.Path != "/usr/bin/curl" {
		t.Fatalf("tcp: %+v", a)
	}
	if u := Lookup("udp", netip.MustParseAddrPort("198.18.0.1:5353")); u.Name != "avahi-daemon" {
		t.Fatalf("udp wildcard: %+v", u)
	}
	if n := Lookup("tcp", netip.MustParseAddrPort("198.18.0.1:1")); n != Unknown {
		t.Fatalf("missing socket: %+v", n)
	}
}

// A real socket of this test process is found in the real /proc.
func TestLookupSelf(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	src := netip.MustParseAddrPort(c.LocalAddr().String())
	// The test runs in the same process as the lookup, which is how Pingo's own
	// connections are recognised.
	if a := Lookup("tcp", src); a != Self {
		t.Fatalf("got %+v, want Pingo itself", a)
	}
	pid, ok := findPID("tcp", src)
	exe, _ := os.Executable()
	if a := describe(pid); !ok || a.Key != exe {
		t.Fatalf("got %+v, want key %q", a, exe)
	}
}
