#!/bin/sh
# Builds and packages the Linux version inside Docker (packaging/linux/builder.Dockerfile),
# so the build machine needs nothing but Docker. Results land in build/ as with
# build-linux.sh and package-linux.sh. Go and npm downloads are cached in Docker volumes.
set -eu
cd "$(dirname "$0")/.."
docker build -q -t pingo-linux-builder -f packaging/linux/builder.Dockerfile packaging/linux >/dev/null
docker run --rm -v "$PWD:/src" -w /src \
	-v pingo-gomod:/root/go/pkg/mod -v pingo-gocache:/root/.cache/go-build -v pingo-npm:/root/.npm \
	-e VERSION="${VERSION:-$(cat VERSION)}" pingo-linux-builder \
	sh -c 'trap "chown -R '"$(id -u):$(id -g)"' build app/build app/frontend 2>/dev/null" EXIT
		git config --global --add safe.directory /src
		scripts/build-linux.sh && scripts/package-linux.sh'
