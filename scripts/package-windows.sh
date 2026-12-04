#!/bin/sh
# Builds the Windows binaries and the installer: build/PingoSetup-<version>.exe, plus
# build/SHA256SUMS.txt. Needs makensis (NSIS 3). The version comes from $VERSION, or else
# the VERSION file.
set -eu
cd "$(dirname "$0")/.."
VERSION=${VERSION:-$(cat VERSION)}
export VERSION

# PINGO_SKIP_BUILD=1 packages the programs already in build/ (CI signs them first).
if [ "${PINGO_SKIP_BUILD:-}" != 1 ]; then
	scripts/build-windows.sh
fi

# Optional Authenticode signing (osslsigncode): set PINGO_SIGN_PFX_BASE64 (a base64 .pfx)
# and PINGO_SIGN_PASSWORD. Unsigned builds work, but SmartScreen warns on first run.
sign() {
	[ -n "${PINGO_SIGN_PFX_BASE64:-}" ] || return 0
	pfx=$(mktemp)
	printf '%s' "$PINGO_SIGN_PFX_BASE64" | base64 -d > "$pfx"
	for f in "$@"; do
		osslsigncode sign -pkcs12 "$pfx" -pass "${PINGO_SIGN_PASSWORD:-}" -h sha256 \
			-n "Pingo" -t http://timestamp.digicert.com \
			-in "$f" -out "$f.signed"
		mv "$f.signed" "$f"
	done
	rm -f "$pfx"
}
sign build/Pingo.exe build/pingo-service.exe build/pingo-tray.exe build/pingoctl.exe

# Microsoft's WebView2 bootstrapper (about 2 MB). The installer runs it only on PCs that
# lack the WebView2 Runtime.
BOOT=build/MicrosoftEdgeWebview2Setup.exe
if [ ! -s "$BOOT" ]; then
	curl -fsSL -o "$BOOT" "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
fi

makensis -V2 -DVERSION="$VERSION" -DBUILD=../build -DOUT="../build/PingoSetup-$VERSION.exe" installer/pingo.nsi
sign "build/PingoSetup-$VERSION.exe"

cd build
sha256sum "PingoSetup-$VERSION.exe" Pingo.exe pingo-service.exe pingo-tray.exe pingoctl.exe > SHA256SUMS.txt
cat SHA256SUMS.txt
ls -la "PingoSetup-$VERSION.exe"
