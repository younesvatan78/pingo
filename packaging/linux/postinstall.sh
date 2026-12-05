#!/bin/sh
# Runs after the package is installed or upgraded (deb, rpm and Arch). On an upgrade the old
# service is still running from the replaced files: "pingo-service stop" stops it and leaves
# a marker, so the new one reconnects if it was connected.
systemctl daemon-reload >/dev/null 2>&1 || true
/usr/bin/pingo-service stop >/dev/null 2>&1 || true
systemctl enable pingo.service >/dev/null 2>&1 || true
systemctl start pingo.service >/dev/null 2>&1 || true
gtk-update-icon-cache -q /usr/share/icons/hicolor >/dev/null 2>&1 || true
update-desktop-database -q /usr/share/applications >/dev/null 2>&1 || true
exit 0
