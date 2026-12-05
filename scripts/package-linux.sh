#!/bin/sh
# Packages build/linux/ (from build-linux.sh) for every common distribution, into build/:
#   pingo_<version>-1_amd64.deb          Debian, Ubuntu, Mint, Pop!_OS, ...
#   pingo-<version>-1.x86_64.rpm         Fedora, RHEL, openSUSE, ...
#   pingo-<version>-1-x86_64.pkg.tar.zst Arch, Manjaro, EndeavourOS, ...
#   pingo-<version>-linux-amd64.tar.gz   anything else with systemd (sudo ./install.sh)
# plus build/SHA256SUMS-linux.txt.
set -eu
cd "$(dirname "$0")/.."
export VERSION="${VERSION:-$(cat VERSION)}" ARCH="${ARCH:-amd64}"
GOROOT_PIN=$(GOTOOLCHAIN=auto go env GOROOT)
export PATH="$GOROOT_PIN/bin:$PATH" GOTOOLCHAIN=local
NFPM="go run github.com/goreleaser/nfpm/v2/cmd/nfpm@v2.48.0"
for p in deb rpm archlinux; do
	$NFPM package -f packaging/linux/nfpm.yaml -p "$p" -t build/
done

dir="pingo-$VERSION"
tmp=$(mktemp -d)
mkdir -p "$tmp/$dir/icons"
cp build/linux/pingo build/linux/pingo-service build/linux/pingo-tray build/linux/pingoctl \
	packaging/linux/install.sh packaging/linux/pingo.desktop packaging/linux/pingo-tray.desktop \
	LICENSE "$tmp/$dir/"
cp packaging/linux/icons/*.png "$tmp/$dir/icons/"
tar -C "$tmp" --owner=0 --group=0 -czf "build/pingo-$VERSION-linux-$ARCH.tar.gz" "$dir"
rm -rf "$tmp"

cd build
sha256sum pingo_"$VERSION"-1_*.deb pingo-"$VERSION"-1.*.rpm pingo-"$VERSION"-1-*.pkg.tar.zst \
	"pingo-$VERSION-linux-$ARCH.tar.gz" > SHA256SUMS-linux.txt
cat SHA256SUMS-linux.txt
