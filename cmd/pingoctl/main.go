// pingoctl talks to the Pingo service from the command line.
//
//	pingoctl status
//	pingoctl add-sub <url>          pingoctl add <share link>
//	pingoctl refresh [sub-id]       pingoctl test [server-id...]
//	pingoctl connect [server-id]    pingoctl disconnect
//	pingoctl select <server-id>     pingoctl delete <id>
//	pingoctl set mux=on|off autoconnect=on|off doh=<url> mode=global|bypass-iran
//	            autoswitch=on|off irandns=<ip,ip>
//	pingoctl logs                   pingoctl update-rules
//	pingoctl update                 check for a newer Pingo (and download it)
//	pingoctl update install         install the downloaded update
//	pingoctl watch                  (stream live events)
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"pingo/internal/api"
	"pingo/internal/store"
	datause "pingo/internal/usage"
)

// state mirrors service.State without importing the service (and with it all of xray).
type state struct {
	Status struct {
		State     string        `json:"state"`
		Error     string        `json:"error"`
		Profile   string        `json:"profile"`
		ServerIP  string        `json:"serverIp"`
		IPv6      bool          `json:"ipv6"`
		Latency   time.Duration `json:"latency"`
		Interface string        `json:"interface"`
		Up        int64         `json:"up"`
		Down      int64         `json:"down"`
		TCP       int64         `json:"tcp"`
		UDP       int64         `json:"udp"`
		Mode      string        `json:"mode"`
	} `json:"status"`
	Data     store.Data `json:"data"`
	Blocking bool       `json:"blocking"`
}

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	conn, err := api.Dial(ctx)
	if err != nil {
		fail(fmt.Errorf("cannot reach the Pingo service (is it installed and running?): %w", err))
	}
	cl := api.NewClient(conn)
	defer cl.Close()
	args := os.Args[2:]
	arg := func(i int) string {
		if i < len(args) {
			return args[i]
		}
		return ""
	}

	switch os.Args[1] {
	case "status":
		var st state
		check(cl.Call(ctx, "state", nil, &st))
		printState(st)
	case "add-sub":
		check(cl.Call(ctx, "addSubscription", map[string]string{"url": arg(0)}, nil))
		fmt.Println("subscription added")
	case "add":
		var r map[string]any
		check(cl.Call(ctx, "addLinks", map[string]string{"text": strings.Join(args, "\n")}, &r))
		fmt.Printf("added %v\n", r["added"])
	case "refresh":
		check(cl.Call(ctx, "refreshSubscription", map[string]string{"id": arg(0)}, nil))
		fmt.Println("refreshed")
	case "test":
		check(cl.Call(ctx, "testLatency", map[string][]string{"ids": args}, nil))
		var st state
		check(cl.Call(ctx, "state", nil, &st))
		printState(st)
	case "connect":
		var es json.RawMessage
		check(cl.Call(ctx, "connect", map[string]string{"id": arg(0)}, &es))
		fmt.Println(string(es))
	case "disconnect":
		check(cl.Call(ctx, "disconnect", nil, nil))
		fmt.Println("disconnected")
	case "select":
		check(cl.Call(ctx, "select", map[string]string{"id": arg(0)}, nil))
	case "delete":
		check(cl.Call(ctx, "delete", map[string]string{"id": arg(0)}, nil))
	case "set":
		p := map[string]any{}
		for _, kv := range args {
			k, v, _ := strings.Cut(kv, "=")
			switch k {
			case "mux":
				p["mux"] = v == "on"
			case "autoconnect":
				p["autoConnect"] = v == "on"
			case "doh":
				p["doh"] = v
			case "mode":
				p["mode"] = v
			case "killswitch":
				p["killSwitch"] = v == "on"
			case "autoswitch":
				p["autoSwitch"] = v == "on"
			case "irandns":
				p["iranDns"] = strings.FieldsFunc(v, func(r rune) bool { return r == ',' })
			default:
				fail(fmt.Errorf("unknown setting %q", k))
			}
		}
		check(cl.Call(ctx, "updateSettings", p, nil))
	case "data-use":
		if arg(0) == "reset" {
			check(cl.Call(ctx, "resetUsage", nil, nil))
			fmt.Println("counting from now")
			break
		}
		sz, days := size, 0
		for i := 0; arg(i) != ""; i++ {
			switch a := arg(i); a {
			case "bytes":
				sz = func(b int64) string { return fmt.Sprint(b) }
			case "today":
				days = 1
			default:
				if _, err := fmt.Sscan(a, &days); err != nil {
					usage()
				}
			}
		}
		var r datause.Report
		check(cl.Call(ctx, "usage", map[string]int{"days": days}, &r))
		fmt.Printf("through the VPN since %s: %s down, %s up\n", r.Since.Local().Format("2006-01-02 15:04"), sz(r.VPNDown), sz(r.VPNUp))
		for _, a := range r.Apps {
			name := a.Name
			if a.Key == "?" {
				name = "(not identified)"
			}
			fmt.Printf("  %-40.40s vpn %10s down %10s up", name, sz(a.VPNDown), sz(a.VPNUp))
			if a.DirectUp+a.DirectDown > 0 {
				fmt.Printf("   direct %s down %s up", sz(a.DirectDown), sz(a.DirectUp))
			}
			fmt.Println()
		}
		fmt.Printf("  %-40.40s vpn %10s down %10s up\n", "Pingo itself (DNS, checks)", sz(r.PingoDown), sz(r.PingoUp))
	case "logs":
		var lines []string
		check(cl.Call(ctx, "logs", nil, &lines))
		fmt.Println(strings.Join(lines, "\n"))
	case "update":
		if arg(0) == "install" {
			check(cl.Call(ctx, "installUpdate", nil, nil))
			fmt.Println("installing; the service restarts and reconnects")
			return
		}
		check(cl.Call(ctx, "checkUpdate", nil, nil))
		var st struct {
			Update *struct {
				Version string `json:"version"`
				Asset   string `json:"asset"`
				Ready   bool   `json:"ready"`
				Page    string `json:"page"`
			} `json:"update"`
		}
		check(cl.Call(ctx, "state", nil, &st))
		switch u := st.Update; {
		case u == nil:
			fmt.Println("Pingo is up to date")
		case u.Ready:
			fmt.Printf("Pingo %s is downloaded; install it with: pingoctl update install\n", u.Version)
		default:
			fmt.Printf("Pingo %s is out: %s\n", u.Version, u.Page)
		}
	case "update-rules":
		check(cl.Call(ctx, "updateRules", nil, nil))
		fmt.Println("Iran rules updated")
	case "watch":
		wc, err := api.Dial(context.Background())
		check(err)
		check(api.Watch(context.Background(), wc, func(ev string, data json.RawMessage) {
			fmt.Printf("%s %s %s\n", time.Now().Format("15:04:05"), ev, data)
		}))
	default:
		usage()
	}
}

func printState(st state) {
	s := st.Status
	fmt.Printf("state: %s", s.State)
	if s.State == "connected" {
		fmt.Printf("  mode=%q server=%q ip=%s ipv6=%v latency=%v via=%s up=%s down=%s tcp=%d udp=%d",
			s.Mode, s.Profile, s.ServerIP, s.IPv6, s.Latency.Round(time.Millisecond), s.Interface, size(s.Up), size(s.Down), s.TCP, s.UDP)
	}
	if s.Error != "" {
		fmt.Printf("  last error: %s", s.Error)
	}
	set := st.Data.Settings
	if st.Blocking {
		fmt.Print("  KILL SWITCH BLOCKING")
	}
	fmt.Printf("\nsettings: mux=%v autoconnect=%v mode=%q autoswitch=%v killswitch=%v selected=%s\n", set.Mux, set.AutoConnect, set.Mode, set.AutoSwitch, set.KillSwitch, set.SelectedID)
	for _, sub := range st.Data.Subs {
		fmt.Printf("sub %s %q updated=%s", sub.ID, sub.Name, sub.UpdatedAt.Local().Format("01-02 15:04"))
		if i := sub.Info; i != nil {
			fmt.Printf(" used=%s/%s", size(i.Used()), size(i.Total))
			if !i.Expire.IsZero() {
				fmt.Printf(" expires=%s", i.Expire.Local().Format("2006-01-02"))
			}
		}
		if sub.LastError != "" {
			fmt.Printf(" ERROR=%s", sub.LastError)
		}
		fmt.Println()
	}
	for _, sv := range st.Data.Servers {
		mark := " "
		if sv.ID == st.Data.Settings.SelectedID {
			mark = "*"
		}
		lat := "-"
		switch {
		case sv.LatencyMs > 0:
			lat = fmt.Sprintf("%dms", sv.LatencyMs)
		case sv.LatencyMs < 0:
			lat = "fail"
		}
		fmt.Printf("%s %s %-34q %-11s %6s\n", mark, sv.ID, sv.Profile.Name, sv.Profile.Protocol, lat)
	}
}

func size(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fGB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1fMB", float64(b)/(1<<20))
	default:
		return fmt.Sprintf("%.0fKB", float64(b)/(1<<10))
	}
}

func check(err error) {
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: pingoctl status | add-sub URL | add LINK | refresh [ID] | test [ID...] | connect [ID] | disconnect | select ID | delete ID | set k=v... | watch | logs | data-use [today|DAYS] [bytes] | data-use reset | update-rules | update [install]")
	os.Exit(2)
}
