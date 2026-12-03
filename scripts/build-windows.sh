#!/bin/sh
# Builds every Paya binary for Windows into build/. The version comes from $VERSION, or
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
LDFLAGS="-s -w -X paya/internal/version.Version=$VERSION"
mkdir -p build
# The window's file properties (Explorer → Details) carry the version too.
sed -i "s/\"productVersion\": \"[^\"]*\"/\"productVersion\": \"$VERSION\"/" app/wails.json
go build -trimpath -ldflags "$LDFLAGS" -o build/paya-service.exe ./cmd/paya-service
go build -trimpath -ldflags "$LDFLAGS" -o build/payactl.exe ./cmd/payactl
go build -trimpath -ldflags "$LDFLAGS -H windowsgui" -o build/paya-tray.exe ./cmd/paya-tray
(cd app && GOOS= GOARCH= "${WAILS:-$HOME/go/bin/wails}" build -platform windows/amd64 -trimpath -ldflags "$LDFLAGS" >/dev/null)
cp app/build/bin/Paya.exe build/Paya.exe
for f in build/Paya.exe build/paya-service.exe build/paya-tray.exe build/payactl.exe; do
	printf '%s %s  %s\n' "$(GOOS= go version "$f" | cut -d' ' -f2)" "$(GOOS= go version -m "$f" | grep -o 'GOEXPERIMENT=[a-z]*' || true)" "$f"
done
