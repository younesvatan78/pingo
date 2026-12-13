<div align="center">

<img src="docs/logo.png" width="96" alt="Pingo logo">

# Pingo

**A free, open-source Xray / V2Ray VPN client for Windows.**
VLESS REALITY, VMess, Trojan, Shadowsocks, Hysteria2 and WireGuard, with subscriptions,
a full-system tunnel and a kill switch.

[![Download](https://img.shields.io/github/v/release/younesvatan78/pingo?label=Download&color=159c94)](https://github.com/younesvatan78/pingo/releases/latest)
[![Downloads](https://img.shields.io/github/downloads/younesvatan78/pingo/total?color=159c94)](https://github.com/younesvatan78/pingo/releases)
[![License: GPL-3.0](https://img.shields.io/github/license/younesvatan78/pingo?color=159c94)](LICENSE)

**English** · [فارسی](README.fa.md)

<img src="docs/screenshots.png" alt="Pingo's window: connected, in light and dark, and in Persian" width="860">

</div>

Pingo (پینگو) is a VPN client for Windows built on
[Xray-core](https://github.com/XTLS/Xray-core). Paste your server links or a subscription
address, press one switch, and the whole computer goes through the VPN: browsers, games,
Telegram and every other app, with no proxy settings to change. It is a simple alternative to
v2rayN and similar V2Ray clients, and it stays small: about 8 MB of RAM for the background
service and 4 MB for the tray icon.

## Features

- **Every Xray protocol**: VLESS (REALITY, Vision, XHTTP), VMess, Trojan, Shadowsocks (including
  2022), Hysteria2, WireGuard and SOCKS, over TCP, WebSocket, gRPC, HTTPUpgrade, XHTTP and mKCP.
- **Subscriptions**: paste a subscription link, see data used and days left, and get automatic
  updates. If the subscription host is filtered, Pingo fetches it through one of your servers.
- **Full tunnel**: every app, with DNS kept inside the tunnel and no leaks to your ISP.
  IPv6 works where the server supports it.
- **All but Iranian sites**: Iranian sites and apps open without the VPN. Pingo uses a daily-updated list of
  Iranian domains and IP ranges ([Iran-v2ray-rules](https://github.com/Chocolate4U/Iran-v2ray-rules))
  and Iranian DNS for Iranian names.
- **One-click links**: a `pingo://` link on a website or in a chat opens Pingo with the
  subscription ready to add (see [For subscription providers](#for-subscription-providers)).
- **Fastest server** at connect time, and an optional switch to a working server if yours stops.
- **Updates** with one click: Pingo downloads new versions in the background and checks their
  signature; you choose when to install. The VPN reconnects by itself afterwards.
- **Data usage by app**: see which programs used your VPN data (today, the last 7 or 30 days,
  or since you started counting), and how much went without the VPN. Windows Update and other
  background parts of Windows show by name, so a subscription that drains fast has an answer.
- **Kill switch** (optional): if the connection drops, nothing gets out until Pingo reconnects,
  even after a crash or a restart.
- **Survives** sleep, Wi-Fi changes and switching between Wi-Fi and Ethernet.
- **English and Persian** window, in light and dark, with a live status on the tray icon.
- **No accounts, no ads, no tracking.** Pingo sends nothing to its developers.

## Install

### Windows

Download `PingoSetup-<version>.exe` from the
[latest release](https://github.com/younesvatan78/pingo/releases/latest) and run it. It needs 64-bit Windows
10 or 11. The installer adds the Pingo service, a Start menu shortcut and the tray icon, which
starts with Windows. Uninstall it from Settings → Apps; you will be asked whether to keep your
servers.

Releases are not code-signed yet, so Windows may show "Windows protected your PC" when you run
the installer: click **More info**, then **Run anyway**.

### Linux

Download the package for your distribution from the releases page (64-bit, with systemd; the
window needs glibc 2.34 or newer, so Ubuntu 22.04, Debian 12, Fedora 35 or later):

| Distribution | File | Install with |
|---|---|---|
| Ubuntu, Debian, Mint, Pop!_OS | `pingo_<version>-1_amd64.deb` | `sudo apt install ./pingo_<version>-1_amd64.deb` |
| Fedora, RHEL, openSUSE | `pingo-<version>-1.x86_64.rpm` | `sudo dnf install ./pingo-<version>-1.x86_64.rpm` (openSUSE: `sudo zypper install`) |
| Arch, Manjaro, EndeavourOS | `pingo-<version>-1-x86_64.pkg.tar.zst` | `sudo pacman -U pingo-<version>-1-x86_64.pkg.tar.zst` |
| Anything else | `pingo-<version>-linux-amd64.tar.gz` | unpack, then `sudo ./install.sh` |

Pingo then appears in your applications menu, and its service starts with the computer. The
tray icon starts at sign-in; on GNOME it needs the AppIndicator extension (Ubuntu has it
already). The kill switch uses nftables. Remove Pingo with your package manager (or
`sudo ./install.sh --uninstall`); your servers stay in `/var/lib/pingo` until you delete it.

Each release lists SHA-256 checksums in `SHA256SUMS.txt`. Releases are built from tags by
GitHub Actions, so anyone can check that a published file matches the source.

## Questions

**How do I use a VLESS REALITY (or VMess, Trojan, Shadowsocks) link on Windows?**
Install Pingo, click **Add**, paste the link (or several, one per line) and press the switch.
Links that start with `vless://`, `vmess://`, `trojan://`, `ss://`, `hy2://` / `hysteria2://`,
`wireguard://` and `socks://` all work.

**Can I use a V2Ray subscription link?**
Yes. Paste the `https://` subscription address. Pingo shows its servers, the data used and the
days left, and updates it automatically.

**Is Pingo a proxy or a full VPN?**
A full VPN. Pingo creates a network adapter (TUN) and sends all traffic through it, so apps
that ignore proxy settings are covered too, and DNS does not leak to your ISP.

**Does it work in Iran?**
Yes. It fetches subscriptions through your servers when the
subscription host is filtered, and its "All but Iranian sites" mode keeps Iranian sites and apps (banks,
shops, government sites) off the VPN, so they load fast and work normally.

**Can I add a subscription with one click?**
Yes, if your provider gives you a `pingo://` link: click it and press **Add**. Pingo never adds
anything from a link without that click.

**Is it free?**
Yes, free and open source under the GPL-3.0. Pingo is only the client: you need your own
servers or a subscription from a provider.

## For subscription providers

Give your users a link that opens Pingo with their subscription filled in. Any of these work,
the same forms other clients use:

```
pingo://import/https://sub.example.com/s/TOKEN
pingo://install-config?url=https%3A%2F%2Fsub.example.com%2Fs%2FTOKEN
```

The `url` may also be a single server link (`vless://`, `vmess://`, `trojan://`, `ss://`,
`hy2://`, `wireguard://`, `socks://`), percent-encoded in the second form. Pingo shows what the
link carries, with a reminder to trust its source, and adds it when the user presses **Add**.

## How it works

| Part | What it does |
|---|---|
| `pingo-service.exe` | A Windows service running as SYSTEM (on Linux, a systemd service running as root). It runs Xray and the tunnel adapter (Wintun on Windows, through sing-tun) and keeps the kill switch filters (WFP on Windows, nftables on Linux). It answers the window and the tray over the named pipe `\\.\pipe\pingo` (on Linux, the socket `/run/pingo.sock`). |
| `Pingo.exe` | The window (Wails + Svelte, using WebView2). It starts only when opened; closing it does not disconnect. |
| `pingo-tray.exe` | The notification-area icon: connect, disconnect, route mode, open Pingo. |
| `pingoctl.exe` | A command-line client for the service (`pingoctl status`, `pingoctl connect`, `pingoctl data-use`, ...). |

Data lives in `%ProgramData%\Pingo` on Windows and `/var/lib/pingo` on Linux (servers,
settings, the Iran rules, logs). `pingo-service killswitch-off`, run as administrator (or with
sudo), removes the kill switch filters in an emergency. On Linux the programs drop the `.exe`,
and the window is `pingo`.

## Build

On Linux or macOS, you need Go (the toolchain in `go.mod` is fetched automatically), Node.js 20+,
the [Wails CLI](https://wails.io) v2 and NSIS 3:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
scripts/build-windows.sh      # the four .exe files in build/
scripts/package-windows.sh    # plus build/PingoSetup-<version>.exe and SHA256SUMS.txt
go test ./...                 # unit tests
```

For Linux, `scripts/build-linux-docker.sh` builds the programs and the .deb, .rpm, Arch and
.tar.gz packages inside Docker (Ubuntu 22.04), so you need only Docker.

The version comes from `VERSION`. Builds use `GOEXPERIMENT=nogreenteagc`: Go 1.26's new garbage
collector crashed the service.

## Privacy policy

Pingo has no accounts, no analytics and no telemetry. It sends nothing to its developers.
It connects only to these places, for these reasons:

- **Your servers and subscription addresses**, the ones you add. A subscription update is a
  normal web request to the address you gave, with the user agent `Pingo/0.1`.
- **Connection checks**: a web request through your server to Cloudflare's 1.1.1.1 (and
  2606:4700:4700::1111 for IPv6) when you connect, test servers, or while connected, to measure
  ping and notice a dead server.
- **DNS**: website names are looked up through your server, by default with Google's DNS
  (`https://8.8.8.8/dns-query`; you can change it in Settings). In "All but Iranian sites" mode, Iranian
  names are looked up with the Iranian DNS servers 217.218.155.155 and 78.157.42.100 (also
  changeable). To find your server's address before the tunnel is up, Pingo asks your
  computer's own DNS servers, then 1.1.1.1 and 8.8.8.8.
- **The list of Iranian sites**, only if you use "All but Iranian sites": downloaded from GitHub
  (`raw.githubusercontent.com`) or jsDelivr (`cdn.jsdelivr.net`) and refreshed every few days.
- **Updates**: once a day, Pingo checks GitHub (`github.com`, the release download links of
  this repository) for a newer version and downloads it in the background. It installs only
  files whose checksum is in a list signed with Pingo's release key, and only when you click
  Update.
- **Microsoft**, only during installation and only if the WebView2 Runtime is missing: the
  installer runs Microsoft's WebView2 bootstrapper, which downloads the runtime.

Servers, subscriptions, settings, logs and data usage by app stay on your computer in
`%ProgramData%\Pingo` (Linux: `/var/lib/pingo`). To count data usage by app, Pingo looks up which
program owns each connection on your computer; that list is never sent anywhere.
Uninstalling asks whether to delete them.

## License

Pingo is licensed under the [GNU General Public License v3.0](LICENSE).

It builds on [Xray-core](https://github.com/XTLS/Xray-core) (MPL-2.0),
[sing-tun](https://github.com/SagerNet/sing-tun) (GPL-3.0) with
[Wintun](https://www.wintun.net) (redistributed unmodified under its prebuilt-binaries license),
[Wails](https://wails.io) (MIT), [fyne systray](https://github.com/fyne-io/systray) (Apache-2.0),
the [Vazirmatn](https://github.com/rastikerdar/vazirmatn) font (OFL-1.1), the Twemoji Country Flags font
from [country-flag-emoji-polyfill](https://github.com/talkjs/country-flag-emoji-polyfill) (MIT, with
[Twemoji](https://github.com/twitter/twemoji) art under CC-BY 4.0) and
[Iran-v2ray-rules](https://github.com/Chocolate4U/Iran-v2ray-rules) (GPL-3.0, downloaded at run time).
