#!/bin/sh
# Builds every Pingo binary for Windows into build/. The version comes from $VERSION, or
# else the VERSION file.
#
# GOEXPERIMENT=nogreenteagc: Go 1.26's new garbage collector crashed the service on a
# corrupted heap pointer (2026-12-03, Go 1.26.0, mgcmark_greenteagc.go scanObject). Until
# that is understood, all binaries use the previous, long-proven collector.
set -eu
cd "$(dirname "$0")/.."
# Resolve the toolchain go.mod asks for before setting GOOS (switching toolchains with
# GOOS=windows set crashes older go commands), then put it first on PATH for wails too.
GOROOT_PIN=$(GOTOOLCHAIN=auto go env GOROOT)
export PATH="$GOROOT_PIN/bin:$PATH" GOTOOLCHAIN=local
export GOOS=windows GOARCH=amd64 GOEXPERIMENT=nogreenteagc
VERSION=${VERSION:-$(cat VERSION)}
LDFLAGS="-s -w -X pingo/internal/version.Version=$VERSION"
mkdir -p build
# The window's file properties (Explorer → Details) carry the version too.
sed -i "s/\"productVersion\": \"[^\"]*\"/\"productVersion\": \"$VERSION\"/" app/wails.json
# Version resources (Explorer → Details; code signing requires product name and version on
# every binary). go-winres writes rsrc_windows_amd64.syso, which go build links in; the files
# are removed again when the script exits.
trap 'rm -f cmd/pingo-service/rsrc_windows_amd64.syso cmd/pingoctl/rsrc_windows_amd64.syso cmd/pingo-tray/rsrc_windows_amd64.syso' EXIT
winres() { # <cmd dir> <exe name> <description> <cli|gui>
	GOOS= GOARCH= go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 \
		--out "cmd/$1/rsrc" --manifest "$4" --icon app/build/windows/icon.ico \
		--product-name Pingo --product-version "$VERSION" --file-version "$VERSION" \
		--file-description "$3" --original-filename "$2" --copyright "GPL-3.0"
}
winres pingo-service pingo-service.exe "Pingo service" cli
winres pingoctl pingoctl.exe "Pingo command line" cli
winres pingo-tray pingo-tray.exe "Pingo tray icon" gui
go build -trimpath -ldflags "$LDFLAGS" -o build/pingo-service.exe ./cmd/pingo-service
go build -trimpath -ldflags "$LDFLAGS" -o build/pingoctl.exe ./cmd/pingoctl
go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o build/pingo-tray.exe ./cmd/pingo-tray
(cd app && GOOS= GOARCH= "${WAILS:-$HOME/go/bin/wails}" build -platform windows/amd64 -trimpath -ldflags "$LDFLAGS" >/dev/null)
cp app/build/bin/Pingo.exe build/Pingo.exe
for f in build/Pingo.exe build/pingo-service.exe build/pingo-tray.exe build/pingoctl.exe; do
	printf '%s %s  %s\n' "$(GOOS= go version "$f" | cut -d' ' -f2)" "$(GOOS= go version -m "$f" | grep -o 'GOEXPERIMENT=[a-z]*' || true)" "$f"
done
