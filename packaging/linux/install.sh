#!/bin/sh
# Installs Pingo from the .tar.gz on any Linux with systemd, for distributions without a
# Pingo package. Needs GTK 3 and WebKitGTK 4.1 for the window (most desktops have them),
# and nftables for the kill switch. Run from the unpacked folder: sudo ./install.sh
# Remove it again with: sudo ./install.sh --uninstall
set -eu
cd "$(dirname "$0")"
[ "$(id -u)" = 0 ] || { echo "Run as root: sudo $0 $*" >&2; exit 1; }
command -v systemctl >/dev/null || { echo "Pingo needs systemd." >&2; exit 1; }

if [ "${1:-}" = --uninstall ]; then
	/usr/local/bin/pingo-service uninstall || true
	pkill -x pingo-tray || true
	pkill -x pingo || true
	rm -f /usr/local/bin/pingo /usr/local/bin/pingo-service /usr/local/bin/pingo-tray /usr/local/bin/pingoctl
	rm -f /usr/local/share/applications/pingo.desktop /etc/xdg/autostart/pingo-tray.desktop
	rm -f /usr/local/share/icons/hicolor/*/apps/pingo.png
	command -v update-desktop-database >/dev/null && update-desktop-database -q /usr/local/share/applications || true
	echo "Pingo removed. Your servers and settings are still in /var/lib/pingo; delete that folder to remove them."
	exit 0
fi

[ -x /usr/local/bin/pingo-service ] && /usr/local/bin/pingo-service stop || true
install -Dm755 pingo pingo-service pingo-tray pingoctl -t /usr/local/bin/
install -Dm644 pingo.desktop /usr/local/share/applications/pingo.desktop
sed -i 's#/usr/bin/#/usr/local/bin/#' /usr/local/share/applications/pingo.desktop
install -Dm644 pingo-tray.desktop /etc/xdg/autostart/pingo-tray.desktop
sed -i 's#/usr/bin/#/usr/local/bin/#' /etc/xdg/autostart/pingo-tray.desktop
for f in icons/pingo-*.png; do
	s=${f#icons/pingo-}; s=${s%.png}
	install -Dm644 "$f" "/usr/local/share/icons/hicolor/${s}x${s}/apps/pingo.png"
done
command -v update-desktop-database >/dev/null && update-desktop-database -q /usr/local/share/applications || true
/usr/local/bin/pingo-service install
command -v nft >/dev/null || echo "Note: install nftables to use the kill switch."
echo "Pingo installed. Open it from your applications menu; the tray icon starts at your next sign-in (or run pingo-tray now)."
