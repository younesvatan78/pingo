#!/bin/sh
# Builds the Linux programs into build/linux/. pingo-service, pingoctl and pingo-tray are
# static; the window (pingo) links GTK 3 and WebKitGTK 4.1. Needs Go, Node.js 20+, the
# Wails CLI, a C compiler, pkg-config and the GTK and WebKitGTK development files. The
# easy way is scripts/build-linux-docker.sh, which builds inside Ubuntu 22.04 so the window
# also runs on distributions with an older glibc. The version comes from $VERSION, or else
# the VERSION file. GOEXPERIMENT=nogreenteagc: see build-windows.sh.
set -eu
cd "$(dirname "$0")/.."
GOROOT_PIN=$(GOTOOLCHAIN=auto go env GOROOT)
export PATH="$GOROOT_PIN/bin:$PATH" GOTOOLCHAIN=local
export GOOS=linux GOARCH="${GOARCH:-amd64}" GOEXPERIMENT=nogreenteagc
VERSION=${VERSION:-$(cat VERSION)}
LDFLAGS="-s -w -X pingo/internal/version.Version=$VERSION"
mkdir -p build/linux
CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o build/linux/pingo-service ./cmd/pingo-service
CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o build/linux/pingoctl ./cmd/pingoctl
CGO_ENABLED=0 go build -trimpath -ldflags "$LDFLAGS" -o build/linux/pingo-tray ./cmd/pingo-tray
(cd app && CGO_ENABLED=1 "${WAILS:-$(go env GOPATH)/bin/wails}" build -platform "linux/$GOARCH" \
	-tags webkit2_41 -trimpath -ldflags "$LDFLAGS" -o pingo >/dev/null)
cp app/build/bin/pingo build/linux/pingo
for f in build/linux/pingo build/linux/pingo-service build/linux/pingo-tray build/linux/pingoctl; do
	printf '%s %s  %s\n' "$(go version "$f" | cut -d' ' -f2)" "$(go version -m "$f" | grep -o 'GOEXPERIMENT=[a-z]*' || true)" "$f"
done
