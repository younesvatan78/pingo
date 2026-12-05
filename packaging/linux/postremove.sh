#!/bin/sh
# Runs after the files are removed. On an rpm upgrade (1) or deb upgrade it does nothing: the
# new version is already running. Servers and settings in /var/lib/pingo are kept, except
# when the deb package is purged (apt purge pingo).
case "$1" in
upgrade | failed-upgrade | 1) exit 0 ;;
esac
systemctl daemon-reload >/dev/null 2>&1 || true
rm -f /run/pingo.sock
update-desktop-database -q /usr/share/applications >/dev/null 2>&1 || true
if [ "$1" = purge ]; then
	rm -rf /var/lib/pingo
fi
exit 0
