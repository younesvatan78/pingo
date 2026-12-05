# Pingo — Windows Xray client: plan

Goal: a modern, minimal, low-RAM Windows client (Shadowrocket-style) for Xray. It tunnels
the whole system, supports every Xray protocol, and imports subscription links.
Open source (GPL-3.0) and free for everyone.

Named **Paya** until 2026-12-04, then renamed **Pingo** (پینگو): پایا is also the name of the
Central Bank's interbank transfer system and made the app sound official. The installer removes an
old Paya install and the service moves `%ProgramData%\Paya` to `%ProgramData%\Pingo` once.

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
- Import: paste links, QR code from screen, `pingo://import?url=` deep link.
- Subscriptions: base64 / plain / SIP008, auto-update, `subscription-userinfo` quota
  and expiry display (3x-ui sends it).
- Modes: Global / Bypass Iran (geoip:ir, geosite:category-ir, LAN direct) / Custom rules.
- Latency test through the real proxy, auto-select the best server, failover.
- Kill switch (WFP), reconnect after sleep or network change, crash watchdog that
  restores routes and firewall rules.

Later: Clash YAML subs, per-app routing, server chaining.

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
6. Installer (NSIS), code signing, release CI (GitHub Actions; cross-built on Linux).

Builds are cross-compiled from Linux; tunnel behaviour must be tested on a real Windows box or VM.

## Status and next steps (2026-12-05)

v0.1.0 (Windows) is released. SignPath Foundation turned the signing application down
(2026-12-05): they sign projects that already have users and some activity, not new ones.
Reapply once Pingo has downloads, stars and issues.

Next, roughly in order:
1. **Linux port**: built and tested on Ubuntu 26.04; ships with the next release. See "Linux port" below.
2. **Code signing**: refused for now (see above). `release.yml` still signs automatically once
   the SignPath variables are set, so nothing changes in the code when it is approved later.
3. **Open checks**: SS-2022 at runtime (no link tested yet); failover against a server that really
   dies (Windows Firewall cannot simulate it under sing-tun's WFP filters); a few days of use with
   the old garbage collector to confirm the crash is gone (`%ProgramData%\Pingo\logs\crash.log`).
4. **Ideas not started**: per-app split tunnelling, a macOS version (see below). Done since: UI redesign,
   Persian (RTL) window (`app/frontend/src/i18n.js`), live summary on the tray icon, auto-update of Pingo itself, `pingo://` links
   (`app/deeplink.go`; they only fill in the Add page, tested on Windows and Linux).

## Auto-update (built 2026-12-05)

`internal/update`. The service checks once a day (first 2 min after start) by fetching
`github.com/<Repo>/releases/latest/download/SHA256SUMS.txt`; the redirect names the latest tag, so
no GitHub API call or rate limit. `SHA256SUMS.txt.sig` must be an Ed25519 signature by the key in
`update.PublicKey`; the file for this computer must match its line in the list. Downloads go to
`<data>/updates`; the window shows "Pingo X is ready · Update" (tray: "Update to Pingo X";
`pingoctl update [install]`). Installing: Windows runs `PingoSetup.exe /S /updater` detached (the
installer stops the service with the upgrade marker; the new service starts the tray in the
console user's session with WTSQueryUserToken, since an installer run as SYSTEM cannot); Linux
hands the package to apt/dnf/zypper/pacman in a transient systemd unit (`pingo-update`). The
.tar.gz install is only told about new versions. `PINGO_UPDATE_URL` in the service's environment
points at a test server laid out like github.com (signatures still checked).

Release signing: CI signs `SHA256SUMS.txt` with `scripts/signsums` and the secret
`PINGO_UPDATE_KEY` (base64 32-byte Ed25519 seed). The maintainer keeps the key outside the
repository; losing it means installed copies can no longer verify updates (a new key needs a
release that installed copies already trust, or a manual reinstall). Tested on Linux 2026-12-05:
0.1.1 found, downloaded, verified and installed 0.1.2 while connected; back connected in 4 s.
Tested on Windows the same day: 0.1.1 installed 0.1.2 silently while connected, back connected
in 6 s, tray restarted in the user's session.

## Linux port (built and tested 2026-12-05)

Same programs, same code; only the platform layer differs:

| | Windows | Linux |
|---|---|---|
| Service | Windows service, LocalSystem | systemd `pingo.service`, root (`cmd/pingo-service/service_linux.go`) |
| Data | `%ProgramData%\Pingo` | `/var/lib/pingo` |
| Window/tray talk to it over | named pipe `\\.\pipe\pingo` | `/run/pingo.sock`, mode 0666 (any local user, like the pipe) |
| Tunnel | Wintun adapter `Pingo`, 172.18.0.1/30 | TUN `pingo`, 198.18.0.1/30 (172.17+ belong to Docker); sing-tun auto-route = policy routing (table 2022), strict route, DNS hijack, resolvectl when present |
| Kill switch | persistent WFP filters | nftables table `inet pingo_killswitch` (output chain; the service is allowed by its cgroup v2 path, else `meta skuid 0`). Survives a crash, not a reboot: the service re-adds it at start before reconnecting |
| Own DNS servers | GetAdaptersAddresses | `/run/systemd/resolve/resolv.conf`, else `/etc/resolv.conf` |
| Tray | Win32 | StatusNotifierItem over D-Bus (fyne systray); GNOME needs the AppIndicator extension; single instance = flock on `$XDG_RUNTIME_DIR/pingo-tray.lock` |
| Window | WebView2 | WebKitGTK 4.1 (`-tags webkit2_41`), the only dynamically linked binary (glibc ≥ 2.34) |
| Install | NSIS | nfpm: .deb, .rpm, Arch .pkg.tar.zst; plus .tar.gz with `install.sh` (/usr/local) |

Build: `scripts/build-linux-docker.sh` (Ubuntu 22.04 image `packaging/linux/builder.Dockerfile`;
Go comes from the module proxy because the go.dev download link answered 404). Package hooks
in `packaging/linux/`: upgrades restart the service from post-install only, because rpm runs the
old package's removal scripts after the new package's post-install.

Tested on Ubuntu 26.04 (GNOME 50, Wayland) in a VM, all passed: .deb install, service at boot,
window and tray, subscription, connect, no DNS packets outside the tunnel, LAN reachable while
connected, Iran direct (Iranian traffic seen direct on the physical NIC), kill switch through
`kill -9` and through a reboot, network unplugged 5 s, upgrade in place, purge. Two bugs found and
fixed: the window was blank without GPU acceleration (`app/env_linux.go` sets
`WEBKIT_DISABLE_DMABUF_RENDERER=1`), and LAN traffic went into the tunnel (Linux checks sing-tun's
table before the main one, so private ranges are excluded: `lanPrefixes` in
`internal/engine/addr_other.go`). DNS stays in the tunnel because sing-tun points
systemd-resolved at it (`~.` domain on the `pingo` link); a program that sends DNS straight to
a LAN resolver, bypassing resolved, would not be covered. Not yet tested: Fedora (.rpm, firewalld,
SELinux), Arch, KDE, suspend and resume.

## macOS port (planned, not started)

About 720 lines are Windows-only; everything else carries over: xray-core, sing-tun (darwin
`utun`), store, subscriptions, Iran rules, Fastest/failover, the service API, the Svelte window
(Wails supports macOS) and the tray (fyne systray draws a menu-bar item).

**Approach: root daemon + utun**, the same design as Windows (Clash Verge works this way). Apple's
Network Extension (`NEPacketTunnelProvider`, what Shadowrocket uses) needs a Swift host app, the
Go core as a framework and a paid developer account even to test; only worth it for the Mac
App Store. Revisit then.

| Part | Windows file | macOS |
|---|---|---|
| Service | `cmd/pingo-service/service_windows.go` (SCM) | launchd daemon `/Library/LaunchDaemons/org.pingo.service.plist`, root, `KeepAlive` for crash restart; same `running`/`upgrading` markers |
| API transport | `internal/api/pipe_windows.go` (named pipe) | Unix socket `/var/run/pingo.sock`, group `admin` or `staff` read/write |
| Kill switch | `internal/killswitch/killswitch_windows.go` (WFP) | pf anchor `org.pingo` loaded with `pfctl -a`: pass on `utun*`, loopback, LAN, DHCP and the service's own traffic (route-to the physical interface / user `root`), block the rest; enable pf with a reference token (`pfctl -E`/`-X`) so other users of pf are not disturbed; survives crash; reboot needs the daemon to reload it |
| DNS | sing-tun hijack + WFP port-53 block | sing-tun routes; set the tunnel DNS as system DNS via SystemConfiguration (`scutil`) for every service, restore on disconnect and after a crash (keep the old values in the data dir) |
| Server lookup | `internal/engine/resolve_windows.go` | `/etc/resolv.conf` / `scutil --dns` servers, then 1.1.1.1/8.8.8.8 |
| Bind to NIC | `IP_UNICAST_IF` | `IP_BOUND_IF` (sing supports it); interface monitor via route socket (sing-tun) |
| Single instance, tray start | `single_windows.go`, `app/tray_windows.go` | lock file; LaunchAgent for the tray at login |
| Data and logs | `%ProgramData%\Pingo` | `/Library/Application Support/Pingo`, logs in `/Library/Logs/Pingo` |
| Installer | NSIS | `.pkg` (`pkgbuild` + `productbuild`): app to `/Applications/Pingo.app` (window + tray inside), daemon binary, LaunchDaemon + LaunchAgent plists, postinstall loads them; uninstall script in the app |
| Build | cross-compiled on Linux | needs a Mac (Wails/cgo for the window and tray); universal binary (arm64 + amd64) via `lipo`; a macOS GitHub runner for releases |

**Distribution**: without Apple Developer ID signing + notarization ($99/year), Gatekeeper blocks
the app ("cannot be opened"). Fine for development; required before anyone else gets it.
SignPath covers Windows only.

**Steps**
1. M-mac-1: daemon + unix socket + utun tunnel on a test Mac, all traffic and
   Iran direct, pingoctl working; window and tray built natively.
2. M-mac-2: pf kill switch, system DNS handling and restore, sleep/Wi-Fi changes, crash restart.
3. M-mac-3: `.pkg`, LaunchAgent tray, uninstall, CI on a macOS runner, signing/notarization
   once there is a developer account.

Test on a real Mac, the same way as the Windows test PC.

## Code signing (SignPath Foundation)

Requirements from signpath.org/terms (checked 2026-12-04): OSI license for all components, no
proprietary parts, actively maintained, **already released in the form to be signed**,
functionality described on the download page, built verifiably on **GitHub-hosted runners**,
MFA for every team member (GitHub and SignPath), roles (authors, reviewers, approvers), every
release approved by hand, a privacy policy, uninstall provided, product name and version
metadata on every signed binary. The publisher on the certificate is "SignPath Foundation".
Unsigned upstream binaries may be included in signed installers.

Plan:
1. Version resources on all four exes (done: `go-winres` at build time).
2. README "Code signing policy" section with SignPath's attribution, roles and privacy policy.
3. Make the repo public; turn on GitHub 2FA.
4. Release v0.1.0 unsigned (the "already released" rule).
5. Apply at signpath.org/apply. After approval: create the project, an artifact configuration
   for the exes and one for the installer, the GitHub.com trusted build system, and the repo
   secret `SIGNPATH_API_TOKEN` + variables `SIGNPATH_ORGANIZATION_ID`, `SIGNPATH_PROJECT_SLUG`,
   `SIGNPATH_POLICY_SLUG` (release-signing). `release.yml` then signs in two rounds: the four
   exes, then the installer built from the signed exes.
6. Open: the NSIS uninstaller is written at install time and stays unsigned (signing it needs a
   two-pass build with `!uninstfinalize`).

Testing: cross-compile here, run on a real Windows PC. `scripts/package-windows.sh`, then install
`build/PingoSetup-<version>.exe` (silent: `/S`). The tray autostarts at sign-in; the window starts
the tray if it is missing.

## M1 spike findings (2026-12-03, Win10 22H2, VLESS+REALITY server)
Code: `cmd/pingo-spike`. Verified working: full tunnel v4+v6, YouTube, Cloudflare challenge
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
  Real-link test: `PINGO_TEST_LINKS=... go test ./internal/profile -run TestRealLinks -v`.
- `internal/subscription`: fetch + decode (base64 std/url/wrapped, plain list, SIP008),
  `subscription-userinfo` (quota/expiry), `profile-title` (incl. base64:), update interval,
  4 MiB cap. Real test: `PINGO_TEST_SUB=<url> go test ./internal/subscription -run TestReal -v`.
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

- `internal/store`: servers, subscriptions and settings in `%ProgramData%\Pingo\pingo.json`
  (atomic writes; a corrupt file is set aside as `.broken-*`). A subscription refresh keeps
  server IDs (matched by link, then by name), so the selection survives updates.
- `internal/api`: newline-delimited JSON over the named pipe `\\.\pipe\pingo`
  (SYSTEM and admins full, interactive users read/write). `watch` streams `state`, `status`
  (every 1 s while connected and someone watches) and `data` events.
- `internal/service` + `cmd/pingo-service`: Windows service (auto start, restart on crash
  2 s / 5 s / 30 s), log at `%ProgramData%\Pingo\logs\service.log` (4 MB, one old file kept),
  subscription auto-update (12 h default), latency tests 6 at a time, connect at boot if it
  was connected at shutdown. `pingo-service install|uninstall|run`.
- `cmd/pingoctl`: CLI for the service (status, add, add-sub, test, connect, ...).
- `app/`: Wails v2 + Svelte 5 window (its own Go module). It only talks to the service;
  closing it leaves the tunnel up. One paste box takes a subscription URL or share links
  (clipboard pre-filled). Strings are in one table for a later Persian/RTL version.
  Build: `cd app && wails build -platform windows/amd64 -trimpath -ldflags "-s -w"`.
- Memory on the PC: service 20 MB working set at idle; window: Pingo.exe 64 MB plus
  WebView2 (6 processes, 177 MB private). WebView2 is gone when the window is closed;
  M4's tray makes that the normal state. The service frees OS memory after latency
  tests and disconnects.

## M4 progress (2026-12-03)

- **Route modes**: All traffic, or Iran direct (`bypass-iran`). Iran direct sends `geosite:ir` names and
  `geoip:ir` / `geoip:private` addresses out of the physical interface (freedom outbound bound to
  it). The site name comes from sniffing TLS/HTTP/QUIC on each flow (`session.Content` in the
  `core.Dial` context, route-only). Iranian names are resolved by domestic DNS
  (217.218.155.155, 78.157.42.100; configurable), which fixes `.ir` names that time out over
  Google DoH. Verified on the test PC: digikala went straight from the NIC, google went through the
  proxy, ifconfig.ir saw the ISP's IP, and ipify saw the VPN.
- **Iran rules**: `internal/geo` downloads `geosite-lite.dat` + `geoip-lite.dat` from
  Chocolate4U/Iran-v2ray-rules (raw GitHub, jsDelivr fallback), checks their SHA-256 and replaces
  the files atomically into `%ProgramData%\Pingo\geo`. They download on first use and are
  refreshed after 3 days; "Update now" is in Settings. Loaded rules add about 11 MB of xray heap.
- **Fastest** (selection `auto`): tests every server at connect time and uses the quickest.
  **Switch when a server stops working**: the health check runs every 15 s; after 3 failures the
  service tests the rest and moves to the fastest working server, or stays put if none works
  (internet down). The failover path is untested in real conditions: Windows Firewall rules
  do not override sing-tun's WFP filters, so a dead server could not be simulated on the PC.
- **Tray**: `pingo-tray.exe` (fyne.io/systray). A ring icon means off, turquoise means on,
  saffron means connecting. The menu has connect/disconnect, the route mode and Open Pingo;
  left click opens the window. It runs alone, so the window and its WebView2 run only while open.
- **Logs**: the service's `logs` API, shown in Settings → Logs with a copy button; `pingoctl logs`.
- **Memory** (private working set, measured on the PC): service 7.6 MB, tray 4.4 MB,
  window process 7.5 MB plus WebView2 while open (GPU process disabled). Go 1.26 adds a 32 MiB
  `crypto/internal/fips140/drbg.memory` BSS buffer to every exe. It shows up in "private bytes"
  but is never touched outside FIPS mode, so it costs no RAM.

## M5 progress (2026-12-03)

- **Service crash (fixed)**: the service crashed 4 times with a segfault in Go 1.26.0's new
  "Green Tea" garbage collector (`mgcmark_greenteagc.go` scanObject, corrupted heap pointer),
  each time after a few switches. All binaries are now built by `scripts/build-windows.sh` with
  Go 1.26.11 (`toolchain` in go.mod) and `GOEXPERIMENT=nogreenteagc`. No crash since then.
  Crash reports now go to `%ProgramData%\Pingo\logs\crash.log` (`debug.SetCrashOutput`), and
  the tray's to `%LOCALAPPDATA%\Pingo\tray.log`.
- **Recovery**: SCM restarts the service after 1 s / 2 s / 5 s. A `running` marker file detects a
  crashed previous run, and the service then reconnects if it was connected, whatever the
  start-up setting says. The window shows "waiting for the service" instead of an empty list.
- **Kill switch** (`internal/killswitch`, setting "Block the internet if Pingo drops", off by
  default): persistent WFP filters in Pingo's own sublayer (weight 0xFFFF) on ALE_AUTH_CONNECT
  v4/v6. They permit the service exe (app ID), loopback, sources in the tunnel's prefixes,
  LAN/link-local/multicast and DHCP, and hard-block everything else. Inbound connections
  are untouched. The filters stay through a crash and a reboot. They are added when the user
  connects and removed on an explicit disconnect, on a failed user-started connect, on
  uninstall, or with `pingo-service killswitch-off`. Verified: with the service killed,
  nothing leaked for the whole 8.5 s gap, then it reconnected by itself.
- **Intent vs state**: `wantOn` (user intent) survives switches, failovers and crashes. While
  wanted and down, the service retries every 20 s, and the window and tray show "blocked until
  Pingo reconnects" with a button to turn off and unblock.
- **Self-healing**: on the 2nd failed health check the engine rebuilds its server connections
  in place (`Engine.Refresh`, no tunnel teardown). On the 3rd it either fails over (Fastest
  or auto-switch) or rebuilds again.
- **Server lookup** without Windows DNS (`lookupServer`): system resolver, then the adapters'
  DNS servers and 1.1.1.1/8.8.8.8 queried from the service itself, then the last good answer.
  Needed because the kill switch blocks Windows' DNS client.
- **Subscriptions**: when a direct fetch fails while disconnected, the fetch goes through the
  selected server or the 2 fastest (`Engine.ProxiedClient`; the server resolves the host).
  Verified with the host blocked locally. Failed subscriptions are retried right after
  connecting. An empty or broken reply never wipes the server list (it was already an error).
- **Tray**: warns when a subscription expires within 3 days or has 90% of its data used. The
  window starts the tray if it is not running.

## M6 progress (2026-12-04)

- **Installer** (`installer/pingo.nsi`, NSIS 3; `scripts/package-windows.sh` builds everything into
  `build/PingoSetup-<version>.exe` + `SHA256SUMS.txt`): per-machine install into Program Files,
  service registered (`pingo-service install` is idempotent and re-points an existing service),
  tray in HKLM Run, Start menu + desktop shortcuts, Apps & features entry, WebView2 bootstrapper
  run only when the runtime is missing. Upgrades: `pingo-service stop` leaves an `upgrading` marker
  so the new service reconnects if it was connected. Uninstall removes the service, kill switch
  filters, Run key and shortcuts, and asks whether to delete `%ProgramData%\Pingo` (silent: kept).
  Verified on the PC: silent install, uninstall and reinstall; servers and settings survived.
- **Version**: `VERSION` file -> `-X pingo/internal/version.Version`, window file properties, About line.
- **Icon**: `scripts/icongen` draws it (firouzeh rounded square, white ring and dot), replacing
  the Wails default.
- **CI**: `.github/workflows/ci.yml` (vet incl. GOOS=windows, tests); `release.yml` builds and
  publishes on `v*` tags. Signing is wired but off: set repository secrets
  `PINGO_SIGN_PFX_BASE64` and `PINGO_SIGN_PASSWORD` (osslsigncode, SHA-256, DigiCert timestamp).
  Certificate options: SignPath Foundation (free for OSS, review needed), Certum Open Source
  code signing (cheap, smart card), Azure Trusted Signing (monthly fee; limited eligibility).
- Connect probe retries once (fixes "server did not respond" during rapid switching).
