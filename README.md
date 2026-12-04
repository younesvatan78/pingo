# Paya

Paya (پایا, "steady") is a free, open-source VPN client for Windows built on
[Xray](https://github.com/XTLS/Xray-core). It routes the whole computer through the VPN, works
with subscription links, and stays small: about 8 MB of RAM for the background service and 4 MB
for the tray icon.

## Features

- **Every Xray protocol**: VLESS (REALITY, Vision, XHTTP), VMess, Trojan, Shadowsocks (including
  2022), Hysteria2, WireGuard and SOCKS, over TCP, WebSocket, gRPC, HTTPUpgrade, XHTTP and mKCP.
- **Subscriptions**: paste a subscription link, see data used and days left, and get automatic
  updates. If the subscription host is filtered, Paya fetches it through one of your servers.
- **Full tunnel**: every app, with DNS kept inside the tunnel and no leaks to your ISP.
  IPv6 works where the server supports it.
- **Iran direct**: Iranian sites and apps skip the VPN. Paya uses a daily-updated list of
  Iranian domains and IP ranges ([Iran-v2ray-rules](https://github.com/Chocolate4U/Iran-v2ray-rules))
  and Iranian DNS for Iranian names.
- **Fastest server** at connect time, and an optional switch to a working server if yours stops.
- **Kill switch** (optional): if the connection drops, nothing gets out until Paya reconnects,
  even after a crash or a restart.
- **Survives** sleep, Wi-Fi changes and switching between Wi-Fi and Ethernet.

## Install

Download `PayaSetup-<version>.exe` from the releases page and run it. It needs 64-bit Windows
10 or 11. The installer adds the Paya service, a Start menu shortcut and the tray icon, which
starts with Windows. Uninstall it from Settings → Apps; you will be asked whether to keep your
servers.

Each release lists SHA-256 checksums in `SHA256SUMS.txt`. Releases are built from tags by
GitHub Actions, so anyone can check that a published file matches the source.

## How it works

| Part | What it does |
|---|---|
| `paya-service.exe` | A Windows service running as SYSTEM. It runs Xray and the tunnel adapter (Wintun, through sing-tun) and keeps the kill switch filters. It answers the window and the tray over the named pipe `\\.\pipe\paya`. |
| `Paya.exe` | The window (Wails + Svelte, using WebView2). It starts only when opened; closing it does not disconnect. |
| `paya-tray.exe` | The notification-area icon: connect, disconnect, route mode, open Paya. |
| `payactl.exe` | A command-line client for the service (`payactl status`, `payactl connect`, ...). |

Data lives in `%ProgramData%\Paya` (servers, settings, the Iran rules, logs).
`paya-service killswitch-off`, run as administrator, removes the kill switch filters in an
emergency.

## Build

On Linux or macOS, you need Go (the toolchain in `go.mod` is fetched automatically), Node.js 20+,
the [Wails CLI](https://wails.io) v2 and NSIS 3:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
scripts/build-windows.sh      # the four .exe files in build/
scripts/package-windows.sh    # plus build/PayaSetup-<version>.exe and SHA256SUMS.txt
go test ./...                 # unit tests
```

The version comes from `VERSION`. Builds use `GOEXPERIMENT=nogreenteagc`: Go 1.26's new garbage
collector crashed the service (see PLAN.md).

## License

Paya is licensed under the [GNU General Public License v3.0](LICENSE).

It builds on [Xray-core](https://github.com/XTLS/Xray-core) (MPL-2.0),
[sing-tun](https://github.com/SagerNet/sing-tun) (GPL-3.0) with
[Wintun](https://www.wintun.net) (redistributed unmodified under its prebuilt-binaries license),
[Wails](https://wails.io) (MIT), [fyne systray](https://github.com/fyne-io/systray) (Apache-2.0),
the [Vazirmatn](https://github.com/rastikerdar/vazirmatn) font (OFL-1.1), the Twemoji Country Flags font
from [country-flag-emoji-polyfill](https://github.com/talkjs/country-flag-emoji-polyfill) (MIT, with
[Twemoji](https://github.com/twitter/twemoji) art under CC-BY 4.0) and
[Iran-v2ray-rules](https://github.com/Chocolate4U/Iran-v2ray-rules) (GPL-3.0, downloaded at run time).
