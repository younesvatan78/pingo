# Paya — Windows Xray client: plan

Goal: a modern, minimal, low-RAM Windows client (Shadowrocket-style) for Xray. It tunnels
the whole system, supports every Xray protocol, and imports subscription links.
Open source (GPL-3.0) and free for everyone.

## Architecture

Two Go processes:

- **Service** (Windows service, runs as SYSTEM). Installed once, so connecting never asks for UAC.
  - xray-core built in as a library (`core.New` / `core.Dial`): no xray.exe, no local SOCKS hop.
  - sing-tun with Wintun: auto-route, strict route (WFP rules stop DNS leaks), DNS hijack,
    IPv6 handling, outgoing traffic bound to the physical interface so it can't loop.
  - Link parser + xray JSON config builder, subscription updater, latency tester.
  - Named-pipe API for the UI.
- **UI**: Wails v2 (WebView2) + Svelte. Tray icon. Closing the window frees the WebView,
  and the tunnel stays up in the service.

### Pinned dependencies (checked 2026-12-03)
- xray-core v1.260327.0 (needs Go 1.26), sing-tun v0.9.6, wails v2.17.1.
- xray-core wants sing v0.5.1 and sing-tun wants v0.8.x; Go picks v0.8.x.
  It compiles for windows/amd64, but SS-2022 must be verified at runtime in M1.
- Fallback if sing breaks: xray's own `proxy/tun` inbound, plus routes and DNS via winipcfg
  and WFP leak blocking ported from wireguard-windows. xray's tun only brings the interface
  up; it sets no routes and stops no DNS leaks.

## v1 features
- Protocols: VLESS (REALITY/Vision/XHTTP), VMess, Trojan, SS + SS-2022, SOCKS/HTTP, WireGuard,
  Hysteria2 if this xray version supports it.
- Transports: tcp/ws/grpc/httpupgrade/xhttp/kcp; security: tls/reality.
- Import: paste links, QR code from screen, `paya://import?url=` deep link.
- Subscriptions: base64 / plain / SIP008, auto-update, `subscription-userinfo` quota
  and expiry display (3x-ui sends it).
- Modes: Global / Bypass Iran (geoip:ir, geosite:category-ir, LAN direct) / Custom rules.
- Latency test through the real proxy, auto-select the best server, failover.
- Kill switch (WFP), reconnect after sleep or network change, crash watchdog that
  restores routes and firewall rules.

Later: Clash YAML subs, per-app routing, server chaining, app auto-update.

## Low RAM and power
- `debug.SetMemoryLimit` and GC tuning; load only the geo categories the rules use.
- sing-tun "system" stack by default, gVisor as a fallback.
- Event-driven UI, no polling; stats stream only while the window is open.
- Target: about 40–60 MB total with the tunnel up and only the tray icon showing.

## Milestones
1. **Spike**: service with xray + sing-tun and one hardcoded link. Prove: full tunnel, no DNS
   or IPv6 leak, sleep/resume, SS-2022 runtime, RAM/CPU baseline.
2. Link parser + config builder, tested against real 3x-ui links.
3. Service + named-pipe IPC + minimal UI (connect, list, subscription import).
4. Routing modes, latency test, auto-select, tray, logs.
5. Kill switch, network-change handling, subscription auto-update.
6. Installer (WiX MSI or NSIS), code signing, release CI (GitHub Actions on windows-latest).

Builds are cross-compiled from Linux; tunnel behaviour must be tested on a real Windows box or VM.

## M1 spike findings (2026-12-03, Win10 22H2, VLESS+REALITY server)
Code: `cmd/paya-spike`. Verified working: full tunnel v4+v6, YouTube, Cloudflare challenge
(the loop seen in Firefox was a bad ad-block extension; Edge and private Firefox pass),
SSH from LAN while up, no adapter or WFP leftovers after crash, kill or exit.

Rules learned (carry into the service):
- **DNS**: sing-tun `DNSModeHijack`, not native. Native mode leaves port 53 open on other
  adapters, so Windows falls back to the ISP resolver whenever an answer is refused (TXT leaked).
  Route port 53 to xray's `dns` outbound: A/AAAA come from xray's DNS module (DoH to 8.8.8.8
  through the proxy, cached, ~5 ms); `nonIPQuery: "skip"` + `proxySettings: proxy` forwards
  TXT/SRV/HTTPS queries *through the proxy*. Never "reject": a reject triggers the fallback.
- **UDP**: use `core.Dial(ctx, inst, udpDest)` per destination, never `core.DialUDP`. Closing
  DialUDP's conn leaves the xray session and its REALITY connection alive for 1 min
  (leaked ~120 sessions/min). Close a DNS flow on its first reply.
- **Drop multicast/broadcast** in `JudgeFlow` (Windows sends SSDP/LLMNR/mDNS/WS-Discovery to every adapter).
- sing-tun's system stack passes `onClose == nil`: always guard it.
- Pin the server to IPs before the tunnel exists, add them to `RouteExclude`, and set
  `sockopt.interface` to the physical NIC (IP_UNICAST_IF), so the tunnel can't loop.
- **Adapter re-create**: after a force-kill, Windows needs a few seconds to remove the old adapter,
  so retry `tun.New` (done: 5 tries, 2 s apart).
- Wintun ships inside the exe (sing-tun memmod): no wintun.dll needed.
- Go-on-Windows pprof counts the time Wintun's read loop waits as CPU; trust process CPU instead.

Numbers: 3.4–5 MB/s; 25 MB download = 0.8 s CPU. Light use: Go heap 4–17 MB,
Go sys 20–48 MB, working set ~57–80 MB. Heavy browsing: ~250 TCP flows = 250 REALITY
connections (no mux) and 100+ QUIC UDP flows held for the 2-min idle timeout, which pushes
private memory past 100 MB.

Sleep/resume + Wi-Fi off/on (run as SYSTEM via Task Scheduler, as the service will run):
tunnel back 3 s after wake and right after Wi-Fi returned; fails closed while offline;
the ISP IP never appeared. Gap: xray stays bound to the NIC it started on (`sockopt.interface`),
so the service must rebind when the default interface changes (Wi-Fi <-> Ethernet).
DNS: .ir domains time out via Google DoH from abroad, so Bypass-Iran mode needs a domestic
resolver for .ir (direct).

Open for M1: SS-2022 runtime (need a link),
UDP idle timeout / QUIC policy, consider mux/XUDP to cut per-flow server connections.

## M2 progress (2026-12-03)
- `internal/profile`: share-link parsers (vless, vmess, trojan, ss incl. SIP002/legacy/2022,
  hysteria2/hy2 incl. port ranges, wireguard, socks) plus the xray outbound builder (flat
  address/port form). Every test compiles the outbound with **xray's own config builder**,
  with and without mux, so a wrong field fails in `go test`, not on a user's PC.
  Real-link test: `PAYA_TEST_LINKS=... go test ./internal/profile -run TestRealLinks -v`.
- `internal/subscription`: fetch + decode (base64 std/url/wrapped, plain list, SIP008),
  `subscription-userinfo` (quota/expiry), `profile-title` (incl. base64:), update interval,
  4 MiB cap. Real test: `PAYA_TEST_SUB=<url> go test ./internal/subscription -run TestReal -v`.
- Xray v26.3.27 breaking changes the builder handles:
  - `allowInsecure` is removed (config refuses to start): links with it get a warning,
    `pcs=` maps to `pinnedPeerCertSha256`.
  - mKCP `header`/`seed` are removed: emitted as `finalmask.udp` = [header-<type>, mkcp-aes128gcm(seed) | mkcp-original].
  - Hysteria2 `up`/`down`/`udphop` are ignored in hysteriaSettings: emitted as `finalmask.quicParams`
    (brutal congestion, udpHop); salamander obfs goes in `finalmask.udp`.
- **Mux** (concurrency 8, XUDP 16, QUIC rejected): 36 parallel page loads used 2 server
  connections (was one REALITY connection per flow, 111 seen); Go heap ~5 MB, ~50 goroutines,
  58 MB working set. Not applied to Vision flow, xhttp, ss, socks, hysteria2, wireguard.
- **IPv6 capability probe** (real HTTP to [2606:4700:4700::1111] through the proxy at connect):
  a Shadowsocks server without IPv6 made every IPv6-preferring site hang, because the tunnel
  accepts TCP locally so apps never fall back. Without server IPv6: DNS UseIPv4 and IPv6 flows
  rejected (fast fallback), while IPv6 stays captured (no leak). Verified: SS server -> v4-only,
  sites OK; an IPv6-capable server -> IPv6 kept, google over v6 OK.
- Test only on the Windows PC.

## M3 progress (2026-12-03)

- `internal/store`: servers, subscriptions and settings in `%ProgramData%\Paya\paya.json`
  (atomic writes; a corrupt file is set aside as `.broken-*`). A subscription refresh keeps
  server IDs (matched by link, then by name), so the selection survives updates.
- `internal/api`: newline-delimited JSON over the named pipe `\\.\pipe\paya`
  (SYSTEM and admins full, interactive users read/write). `watch` streams `state`, `status`
  (every 1 s while connected and someone watches) and `data` events.
- `internal/service` + `cmd/paya-service`: Windows service (auto start, restart on crash
  2 s / 5 s / 30 s), log at `%ProgramData%\Paya\logs\service.log` (4 MB, one old file kept),
  subscription auto-update (12 h default), latency tests 6 at a time, connect at boot if it
  was connected at shutdown. `paya-service install|uninstall|run`.
- `cmd/payactl`: CLI for the service (status, add, add-sub, test, connect, ...).
- `app/`: Wails v2 + Svelte 5 window (its own Go module). It only talks to the service;
  closing it leaves the tunnel up. One paste box takes a subscription URL or share links
  (clipboard pre-filled). Strings are in one table for a later Persian/RTL version.
  Build: `cd app && wails build -platform windows/amd64 -trimpath -ldflags "-s -w"`.
- Memory on the PC: service 20 MB working set at idle; window: Paya.exe 64 MB plus
  WebView2 (6 processes, 177 MB private). WebView2 is gone when the window is closed;
  M4's tray makes that the normal state. The service frees OS memory after latency
  tests and disconnects.
