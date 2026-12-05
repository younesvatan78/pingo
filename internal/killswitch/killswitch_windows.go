//go:build windows

// Package killswitch blocks internet access outside the Pingo tunnel with persistent Windows
// Filtering Platform (WFP) filters. Persistent filters survive a crash of the service and a
// reboot, so nothing leaks between "the tunnel went away" and "Pingo reconnected"; they are
// removed only by Disable (the user disconnecting, or uninstalling).
//
// While enabled, these still work: loopback, the local network (private and link-local
// ranges, DHCP), traffic sent from the tunnel's own addresses, and everything the Pingo
// service itself sends (it has to reach the VPN server). Inbound connections, such as
// remote desktop or SSH from the LAN, are not touched: only outbound connects are filtered.
package killswitch

import (
	"errors"
	"fmt"
	"net/netip"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	fwpuclnt                 = windows.NewLazySystemDLL("fwpuclnt.dll")
	procEngineOpen           = fwpuclnt.NewProc("FwpmEngineOpen0")
	procEngineClose          = fwpuclnt.NewProc("FwpmEngineClose0")
	procTransactionBegin     = fwpuclnt.NewProc("FwpmTransactionBegin0")
	procTransactionCommit    = fwpuclnt.NewProc("FwpmTransactionCommit0")
	procTransactionAbort     = fwpuclnt.NewProc("FwpmTransactionAbort0")
	procSubLayerAdd          = fwpuclnt.NewProc("FwpmSubLayerAdd0")
	procSubLayerDeleteByKey  = fwpuclnt.NewProc("FwpmSubLayerDeleteByKey0")
	procSubLayerGetByKey     = fwpuclnt.NewProc("FwpmSubLayerGetByKey0")
	procFilterAdd            = fwpuclnt.NewProc("FwpmFilterAdd0")
	procFilterDeleteByKey    = fwpuclnt.NewProc("FwpmFilterDeleteByKey0")
	procGetAppIDFromFileName = fwpuclnt.NewProc("FwpmGetAppIdFromFileName0")
	procFreeMemory           = fwpuclnt.NewProc("FwpmFreeMemory0")
)

// ---- WFP types (layouts as in fwptypes.h / fwpmtypes.h, amd64 and arm64) ----

type displayData struct {
	name        *uint16
	description *uint16
}

type byteBlob struct {
	size uint32
	data *uint8
}

type subLayer struct {
	key          windows.GUID
	displayData  displayData
	flags        uint32
	providerKey  *windows.GUID
	providerData byteBlob
	weight       uint16
}

// value is FWP_VALUE0 / FWP_CONDITION_VALUE0: a type tag and an 8-byte union that holds
// either a small integer or a pointer.
type value struct {
	typ uint32
	val uintptr
}

type condition struct {
	fieldKey  windows.GUID
	matchType uint32
	value     value
}

type action struct {
	typ uint32
	key windows.GUID
}

type filter struct {
	key                 windows.GUID
	displayData         displayData
	flags               uint32
	providerKey         *windows.GUID
	providerData        byteBlob
	layerKey            windows.GUID
	subLayerKey         windows.GUID
	weight              value
	numFilterConditions uint32
	filterCondition     *condition
	action              action
	_                   [4]byte // union providerContextKey is 8-aligned
	providerContextKey  windows.GUID
	reserved            *windows.GUID
	filterID            uint64
	effectiveWeight     value
}

type v4AddrAndMask struct {
	addr uint32 // host byte order
	mask uint32
}

type v6AddrAndMask struct {
	addr         [16]byte
	prefixLength uint8
}

const (
	rpcCAuthnDefault = 0xFFFFFFFF

	fwpUint8         = 1
	fwpUint16        = 2
	fwpUint32        = 3
	fwpByteBlobType  = 12
	fwpV4AddrMask    = 0x100
	fwpV6AddrMask    = 0x101
	fwpMatchEqual    = 0
	fwpMatchFlagsAll = 6 // FWP_MATCH_FLAGS_ALL_SET

	actionBlock  = 0x1 | 0x1000
	actionPermit = 0x2 | 0x1000

	filterFlagPersistent       = 0x1
	filterFlagClearActionRight = 0x8 // a block nothing below can override
	subLayerFlagPersistent     = 0x1

	conditionFlagIsLoopback = 0x1

	errFilterNotFound   = 0x80320003
	errSubLayerNotFound = 0x80320007
)

var (
	layerConnectV4 = windows.GUID{Data1: 0xc38d57d1, Data2: 0x05a7, Data3: 0x4c33, Data4: [8]byte{0x90, 0x4f, 0x7f, 0xbc, 0xee, 0xe6, 0x0e, 0x82}}
	layerConnectV6 = windows.GUID{Data1: 0x4a72393b, Data2: 0x319f, Data3: 0x44bc, Data4: [8]byte{0x84, 0xc3, 0xba, 0x54, 0xdc, 0xb3, 0xb6, 0xb4}}

	condAppID       = windows.GUID{Data1: 0xd78e1e87, Data2: 0x8644, Data3: 0x4ea5, Data4: [8]byte{0x94, 0x37, 0xd8, 0x09, 0xec, 0xef, 0xc9, 0x71}}
	condFlags       = windows.GUID{Data1: 0x632ce23b, Data2: 0x5167, Data3: 0x435c, Data4: [8]byte{0x86, 0xd7, 0xe9, 0x03, 0x68, 0x4a, 0xa8, 0x0c}}
	condRemoteAddr  = windows.GUID{Data1: 0xb235ae9a, Data2: 0x1d64, Data3: 0x49b8, Data4: [8]byte{0xa4, 0x4c, 0x5f, 0xf3, 0xd9, 0x09, 0x50, 0x45}}
	condLocalAddr   = windows.GUID{Data1: 0xd9ee00de, Data2: 0xc1ef, Data3: 0x4617, Data4: [8]byte{0xbf, 0xe3, 0xff, 0xd8, 0xf5, 0xa0, 0x89, 0x57}}
	condRemotePort  = windows.GUID{Data1: 0xc35a604d, Data2: 0xd22b, Data3: 0x4e1a, Data4: [8]byte{0x91, 0xb4, 0x68, 0xf6, 0x74, 0xee, 0x67, 0x4b}}
	condIPProtocol  = windows.GUID{Data1: 0x3971ef2b, Data2: 0x623e, Data3: 0x4f9a, Data4: [8]byte{0x8c, 0xb1, 0x6e, 0x79, 0xb8, 0x06, 0xb9, 0xa7}}
	subLayerKey     = windows.GUID{Data1: 0x7061_7961, Data2: 0x6b73, Data3: 0x0001, Data4: [8]byte{0x8e, 0x2a, 0x51, 0x3c, 0x6d, 0x0b, 0x44, 0x00}}
	filterKeyPrefix = windows.GUID{Data1: 0x7061_7961, Data2: 0x6b73, Data3: 0x0002, Data4: [8]byte{0x8e, 0x2a, 0x51, 0x3c, 0x6d, 0x0b, 0x44, 0x00}}
)

// maxFilters bounds the fixed filter keys, so Disable can remove every filter by key
// without enumerating.
const maxFilters = 64

func filterKey(i int) windows.GUID {
	k := filterKeyPrefix
	k.Data4[7] = byte(i)
	return k
}

func call(p *windows.LazyProc, args ...uintptr) error {
	r, _, _ := p.Call(args...)
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

func isNotFound(err error) bool {
	var e syscall.Errno
	return errors.As(err, &e) && (uint32(e) == errFilterNotFound || uint32(e) == errSubLayerNotFound)
}

func openEngine() (uintptr, error) {
	if err := procEngineOpen.Find(); err != nil {
		return 0, err
	}
	var h uintptr
	// No session: objects added are not tied to this handle, and persistent ones stay.
	if err := call(procEngineOpen, 0, rpcCAuthnDefault, 0, 0, uintptr(unsafe.Pointer(&h))); err != nil {
		return 0, fmt.Errorf("open firewall engine: %w", err)
	}
	return h, nil
}

func inTransaction(f func(engine uintptr) error) error {
	h, err := openEngine()
	if err != nil {
		return err
	}
	defer call(procEngineClose, h)
	if err := call(procTransactionBegin, h, 0); err != nil {
		return fmt.Errorf("firewall transaction: %w", err)
	}
	if err := f(h); err != nil {
		call(procTransactionAbort, h)
		return err
	}
	if err := call(procTransactionCommit, h); err != nil {
		return fmt.Errorf("firewall commit: %w", err)
	}
	return nil
}

func removeAll(h uintptr) error {
	for i := range maxFilters {
		k := filterKey(i)
		if err := call(procFilterDeleteByKey, h, uintptr(unsafe.Pointer(&k))); err != nil && !isNotFound(err) {
			return fmt.Errorf("remove firewall filter: %w", err)
		}
	}
	k := subLayerKey
	if err := call(procSubLayerDeleteByKey, h, uintptr(unsafe.Pointer(&k))); err != nil && !isNotFound(err) {
		return fmt.Errorf("remove firewall sublayer: %w", err)
	}
	return nil
}

// Enabled reports whether the kill switch filters are installed.
func Enabled() bool {
	h, err := openEngine()
	if err != nil {
		return false
	}
	defer call(procEngineClose, h)
	k := subLayerKey
	var out uintptr
	if call(procSubLayerGetByKey, h, uintptr(unsafe.Pointer(&k)), uintptr(unsafe.Pointer(&out))) != nil {
		return false
	}
	call(procFreeMemory, uintptr(unsafe.Pointer(&out)))
	return true
}

// Disable removes every kill switch filter. It is safe to call when none are installed.
func Disable() error { return inTransaction(removeAll) }

// Options are the addresses that keep working while the kill switch blocks.
type Options struct {
	ServiceExe string         // the Pingo service; it alone may reach the internet directly
	Interface  string         // unused on Windows: traffic is matched by its source address
	TunnelV4   netip.Prefix   // traffic sourced from the tunnel's addresses is allowed
	TunnelV6   netip.Prefix   //
	AllowLAN   bool           // private, link-local and multicast ranges, plus DHCP
	ExtraAllow []netip.Prefix // more destinations to allow
}

var lanV4 = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("224.0.0.0/4"),
	netip.MustParsePrefix("255.255.255.255/32"),
}

var lanV6 = []netip.Prefix{
	netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("ff00::/8"),
}

// Enable installs (or replaces) the kill switch filters in one transaction, so there is
// no moment with half a rule set.
func Enable(o Options) error {
	// Filter structs hold pointers to Go memory across the calls; keep them reachable and
	// off the move until the transaction is done.
	var pin runtime.Pinner
	defer pin.Unpin()

	exe, err := windows.UTF16PtrFromString(o.ServiceExe)
	if err != nil {
		return err
	}
	var appID *byteBlob
	if err := call(procGetAppIDFromFileName, uintptr(unsafe.Pointer(exe)), uintptr(unsafe.Pointer(&appID))); err != nil {
		return fmt.Errorf("service app id: %w", err)
	}
	defer call(procFreeMemory, uintptr(unsafe.Pointer(&appID)))

	name, _ := windows.UTF16PtrFromString("Pingo kill switch")
	desc, _ := windows.UTF16PtrFromString("Blocks internet access outside the Pingo VPN tunnel")
	dd := displayData{name: name, description: desc}

	return inTransaction(func(h uintptr) error {
		if err := removeAll(h); err != nil {
			return err
		}
		sl := subLayer{key: subLayerKey, displayData: dd, flags: subLayerFlagPersistent, weight: 0xFFFF}
		pin.Pin(&sl)
		if err := call(procSubLayerAdd, h, uintptr(unsafe.Pointer(&sl)), 0); err != nil {
			return fmt.Errorf("add firewall sublayer: %w", err)
		}
		n := 0
		add := func(layer windows.GUID, act uint32, weight uint8, conds []condition) error {
			if n >= maxFilters {
				return errors.New("too many kill switch filters")
			}
			f := filter{
				key:         filterKey(n),
				displayData: dd,
				flags:       filterFlagPersistent,
				layerKey:    layer,
				subLayerKey: subLayerKey,
				weight:      value{typ: fwpUint8, val: uintptr(weight)},
				action:      action{typ: act},
			}
			if act == actionBlock {
				f.flags |= filterFlagClearActionRight
			}
			if len(conds) > 0 {
				pin.Pin(&conds[0])
				f.numFilterConditions = uint32(len(conds))
				f.filterCondition = &conds[0]
			}
			pin.Pin(&f)
			var id uint64
			if err := call(procFilterAdd, h, uintptr(unsafe.Pointer(&f)), 0, uintptr(unsafe.Pointer(&id))); err != nil {
				return fmt.Errorf("add firewall filter %d: %w", n, err)
			}
			n++
			return nil
		}
		v4 := func(p netip.Prefix) condition {
			m := &v4AddrAndMask{addr: be32(p.Addr().As4()), mask: ^uint32(0) << (32 - p.Bits())}
			if p.Bits() == 0 {
				m.mask = 0
			}
			pin.Pin(m)
			return condition{fieldKey: condRemoteAddr, matchType: fwpMatchEqual, value: value{typ: fwpV4AddrMask, val: uintptr(unsafe.Pointer(m))}}
		}
		v6 := func(p netip.Prefix) condition {
			m := &v6AddrAndMask{addr: p.Addr().As16(), prefixLength: uint8(p.Bits())}
			pin.Pin(m)
			return condition{fieldKey: condRemoteAddr, matchType: fwpMatchEqual, value: value{typ: fwpV6AddrMask, val: uintptr(unsafe.Pointer(m))}}
		}
		local := func(c condition) condition { c.fieldKey = condLocalAddr; return c }

		// appID points into WFP-owned memory, not Go memory: nothing to pin.
		for _, layer := range []windows.GUID{layerConnectV4, layerConnectV6} {
			// The service itself (VPN server connections, rule downloads, latency tests).
			if err := add(layer, actionPermit, 15, []condition{{fieldKey: condAppID, matchType: fwpMatchEqual,
				value: value{typ: fwpByteBlobType, val: uintptr(unsafe.Pointer(appID))}}}); err != nil {
				return err
			}
			// Loopback.
			if err := add(layer, actionPermit, 15, []condition{{fieldKey: condFlags, matchType: fwpMatchFlagsAll,
				value: value{typ: fwpUint32, val: conditionFlagIsLoopback}}}); err != nil {
				return err
			}
		}
		// Anything sent from the tunnel's own addresses goes through the tunnel.
		if o.TunnelV4.IsValid() {
			if err := add(layerConnectV4, actionPermit, 15, []condition{local(v4(o.TunnelV4))}); err != nil {
				return err
			}
		}
		if o.TunnelV6.IsValid() {
			if err := add(layerConnectV6, actionPermit, 15, []condition{local(v6(o.TunnelV6))}); err != nil {
				return err
			}
		}
		var allow4, allow6 []netip.Prefix
		if o.AllowLAN {
			allow4, allow6 = append(allow4, lanV4...), append(allow6, lanV6...)
			// DHCP to a server outside the private ranges (rare, but it must never break).
			for _, port := range []uint16{67, 68} {
				if err := add(layerConnectV4, actionPermit, 14, []condition{
					{fieldKey: condIPProtocol, matchType: fwpMatchEqual, value: value{typ: fwpUint8, val: 17}},
					{fieldKey: condRemotePort, matchType: fwpMatchEqual, value: value{typ: fwpUint16, val: uintptr(port)}},
				}); err != nil {
					return err
				}
			}
			if err := add(layerConnectV6, actionPermit, 14, []condition{
				{fieldKey: condIPProtocol, matchType: fwpMatchEqual, value: value{typ: fwpUint8, val: 17}},
				{fieldKey: condRemotePort, matchType: fwpMatchEqual, value: value{typ: fwpUint16, val: 547}},
			}); err != nil {
				return err
			}
		}
		for _, p := range o.ExtraAllow {
			if p.Addr().Is4() {
				allow4 = append(allow4, p)
			} else {
				allow6 = append(allow6, p)
			}
		}
		for _, p := range allow4 {
			if err := add(layerConnectV4, actionPermit, 13, []condition{v4(p.Masked())}); err != nil {
				return err
			}
		}
		for _, p := range allow6 {
			if err := add(layerConnectV6, actionPermit, 13, []condition{v6(p.Masked())}); err != nil {
				return err
			}
		}
		// Everything else is blocked.
		for _, layer := range []windows.GUID{layerConnectV4, layerConnectV6} {
			if err := add(layer, actionBlock, 0, nil); err != nil {
				return err
			}
		}
		return nil
	})
}

func be32(a [4]byte) uint32 {
	return uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])
}
