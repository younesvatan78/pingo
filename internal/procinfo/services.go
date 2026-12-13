package procinfo

import "strings"

// Windows runs many of its own jobs as services inside svchost.exe, under names most people
// never see ("Delivery Optimization" is Windows Update downloading). The ones that use the
// network most get plain names; services of one job are grouped as one app.
var serviceGroups = map[string]struct{ id, name string }{
	"wuauserv":       {"update", "Windows Update"},
	"dosvc":          {"update", "Windows Update"},
	"bits":           {"update", "Windows Update"},
	"usosvc":         {"update", "Windows Update"},
	"waasmedicsvc":   {"update", "Windows Update"},
	"diagtrack":      {"telemetry", "Windows diagnostics (sent to Microsoft)"},
	"wpnservice":     {"notifications", "Windows notifications"},
	"cryptsvc":       {"certs", "Windows security certificate checks"},
	"w32time":        {"time", "Windows clock sync"},
	"installservice": {"store", "Microsoft Store installs"},
	"clipsvc":        {"store", "Microsoft Store installs"},
}

// serviceApp names a svchost process from the services it runs (service names lower case,
// sorted, with their display names).
func serviceApp(keys, names []string, path string) App {
	group := ""
	for _, k := range keys {
		g, ok := serviceGroups[k]
		if !ok || (group != "" && g.id != group) {
			group = ""
			break
		}
		group = g.id
	}
	if group != "" {
		return App{Key: "win:" + group, Name: serviceGroups[keys[0]].name, Path: path, Kind: KindService}
	}
	name := strings.Join(names, ", ")
	if len(names) > 2 {
		name = strings.Join(names[:2], ", ") + "…"
	}
	return App{Key: "svc:" + strings.Join(keys, "+"), Name: name, Path: path, Kind: KindService}
}
