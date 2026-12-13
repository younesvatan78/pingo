// Package procinfo finds which program owns a connection the tunnel captured, from the
// connection's local address (the app's own socket, on the tunnel adapter).
package procinfo

import (
	"net/netip"
	"os"
	"strings"
	"sync"
	"time"
)

// App is a program, as shown to the user.
type App struct {
	Key  string `json:"key"`  // groups usage: the executable path, or a service name
	Name string `json:"name"` // friendly name
	Path string `json:"path,omitempty"`
	Kind string `json:"kind,omitempty"` // KindService for a part of Windows
}

// KindService marks a part of Windows (a service, or the system itself), not an app the
// user started.
const KindService = "service"

// Unknown is used when the owner cannot be found (the socket closed before the lookup, or
// the system would not say).
var Unknown = App{Key: "?", Name: ""}

// Self is Pingo's own service process (update checks, rules downloads).
var Self = App{Key: "pingo", Name: "Pingo"}

var selfPID = uint32(os.Getpid())

// Lookup returns the program that owns the socket at src. network is "tcp" or "udp".
func Lookup(network string, src netip.AddrPort) App {
	pid, ok := findPID(network, src)
	if !ok {
		return Unknown
	}
	if pid == selfPID {
		return Self
	}
	return appForPID(pid)
}

// Process details change rarely; a pid is reused only after its process ends.
var (
	cacheMu sync.Mutex
	cache   = map[uint32]cached{}
)

type cached struct {
	app App
	at  time.Time
}

const cacheFor = 30 * time.Second

func appForPID(pid uint32) App {
	cacheMu.Lock()
	c, ok := cache[pid]
	cacheMu.Unlock()
	if ok && time.Since(c.at) < cacheFor {
		return c.app
	}
	a := describe(pid)
	cacheMu.Lock()
	if len(cache) > 2048 {
		clear(cache)
	}
	cache[pid] = cached{a, time.Now()}
	cacheMu.Unlock()
	return a
}

// baseName is the last element of a path, without a Windows ".exe".
func baseName(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		path = path[i+1:]
	}
	if len(path) > 4 && strings.EqualFold(path[len(path)-4:], ".exe") {
		path = path[:len(path)-4]
	}
	return path
}
