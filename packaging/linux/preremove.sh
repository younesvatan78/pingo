#!/bin/sh
# Runs before the package's files are removed. On an upgrade (deb "upgrade", rpm 1) it does
# nothing: post-install restarts the service onto the new files. Arch runs it only on removal.
case "$1" in
upgrade | 1) exit 0 ;;
esac
# Removal: disconnect, drop the kill switch, disable the service, close the apps.
/usr/bin/pingo-service uninstall >/dev/null 2>&1 || true
pkill -x pingo-tray >/dev/null 2>&1 || true
pkill -x pingo >/dev/null 2>&1 || true
exit 0
