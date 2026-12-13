//go:build windows

package procinfo

import (
	"fmt"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTable = iphlpapi.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTable = iphlpapi.NewProc("GetExtendedUdpTable")
)

const (
	tcpTableOwnerPIDAll = 5 // TCP_TABLE_OWNER_PID_ALL
	udpTableOwnerPID    = 1 // UDP_TABLE_OWNER_PID
)

// findPID reads the system's TCP or UDP table (with owning process ids) for the socket
// bound to src.
func findPID(network string, src netip.AddrPort) (uint32, bool) {
	addr := src.Addr().Unmap()
	family := uint32(windows.AF_INET)
	if addr.Is6() {
		family = windows.AF_INET6
	}
	proc, class := procGetExtendedTcpTable, uintptr(tcpTableOwnerPIDAll)
	if network == "udp" {
		proc, class = procGetExtendedUdpTable, udpTableOwnerPID
	}
	tbl, err := table(proc, family, class)
	if err != nil || len(tbl) < 4 {
		return 0, false
	}
	return scanTableFor(tbl, network, addr.Is6(), addr, src.Port())
}

func table(proc *windows.LazyProc, family uint32, class uintptr) ([]byte, error) {
	size := uint32(16 << 10)
	for range 4 {
		buf := make([]byte, size)
		r, _, _ := proc.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0,
			uintptr(family), class, 0)
		switch windows.Errno(r) {
		case 0:
			return buf[:size], nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4 << 10 // the table can grow between the two calls
			continue
		default:
			return nil, windows.Errno(r)
		}
	}
	return nil, fmt.Errorf("socket table keeps growing")
}

func describe(pid uint32) App {
	switch pid {
	case 0:
		return Unknown
	case 4:
		return App{Key: "system", Name: "Windows (System)", Kind: KindService}
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return Unknown
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_LONG_PATH)
	size := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &size) != nil {
		return Unknown
	}
	path := windows.UTF16ToString(buf[:size])
	base := strings.ToLower(baseName(path))
	if base == "svchost" {
		// One svchost per service on most machines: name it after what it runs, so
		// "Windows Update" or "Delivery Optimization" shows up instead of svchost.
		if names, keys := servicesIn(pid); len(names) > 0 {
			return serviceApp(keys, names, path)
		}
		return App{Key: strings.ToLower(path), Name: "Windows services", Path: path, Kind: KindService}
	}
	name := fileDescription(path)
	if name == "" {
		name = baseName(path)
	}
	return App{Key: strings.ToLower(path), Name: name, Path: path}
}

// fileDescription is the program's own name from its version resource ("Google Chrome").
func fileDescription(path string) string {
	var zero windows.Handle
	n, err := windows.GetFileVersionInfoSize(path, &zero)
	if err != nil || n == 0 {
		return ""
	}
	data := make([]byte, n)
	if windows.GetFileVersionInfo(path, 0, n, unsafe.Pointer(&data[0])) != nil {
		return ""
	}
	var tr *[2]uint16
	var trLen uint32
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), `\VarFileInfo\Translation`, unsafe.Pointer(&tr), &trLen) != nil || trLen < 4 {
		return ""
	}
	var desc *uint16
	var descLen uint32
	key := fmt.Sprintf(`\StringFileInfo\%04x%04x\FileDescription`, tr[0], tr[1])
	if windows.VerQueryValue(unsafe.Pointer(&data[0]), key, unsafe.Pointer(&desc), &descLen) != nil || descLen == 0 {
		return ""
	}
	return strings.TrimSpace(windows.UTF16PtrToString(desc))
}

// servicesIn lists the display names (and service names, sorted) of the services running
// in process pid. The service list is cached briefly: lookups come in bursts.
func servicesIn(pid uint32) (names, keys []string) {
	byPID := servicePIDs()
	for _, s := range byPID[pid] {
		names = append(names, s.display)
		keys = append(keys, strings.ToLower(s.name))
	}
	sort.Strings(keys)
	return names, keys
}

type service struct{ name, display string }

var (
	svcMu   sync.Mutex
	svcAt   time.Time
	svcByID map[uint32][]service
)

func servicePIDs() map[uint32][]service {
	svcMu.Lock()
	defer svcMu.Unlock()
	if svcByID != nil && time.Since(svcAt) < 15*time.Second {
		return svcByID
	}
	m, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return svcByID
	}
	defer windows.CloseServiceHandle(m)
	var needed, count, resume uint32
	size := uint32(64 << 10)
	for range 4 {
		buf := make([]byte, size)
		err = windows.EnumServicesStatusEx(m, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32,
			windows.SERVICE_ACTIVE, &buf[0], size, &needed, &count, &resume, nil)
		if err == windows.ERROR_MORE_DATA {
			size, resume = needed+4<<10, 0
			continue
		}
		if err != nil {
			return svcByID
		}
		out := map[uint32][]service{}
		rows := unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&buf[0])), count)
		for _, r := range rows {
			pid := r.ServiceStatusProcess.ProcessId
			if pid == 0 {
				continue
			}
			out[pid] = append(out[pid], service{windows.UTF16PtrToString(r.ServiceName), windows.UTF16PtrToString(r.DisplayName)})
		}
		svcByID, svcAt = out, time.Now()
		return out
	}
	return svcByID
}
