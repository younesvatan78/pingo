# The Linux build environment: Ubuntu 22.04 (glibc 2.35, so the window runs on older
# distributions too) with Go, Node.js, the Wails CLI and the GTK/WebKitGTK headers.
# Used by scripts/build-linux-docker.sh and by the release workflow.
FROM ubuntu:22.04
ARG GO_VERSION=1.26.11
ARG NODE_VERSION=22.12.0
ARG WAILS_VERSION=v2.17.1
ENV DEBIAN_FRONTEND=noninteractive
RUN apt-get update && apt-get install -y --no-install-recommends \
	build-essential pkg-config ca-certificates curl git unzip xz-utils zstd \
	libgtk-3-dev libwebkit2gtk-4.1-dev && rm -rf /var/lib/apt/lists/*
# Go from its module proxy (the toolchain zip go itself downloads), unpacked to /usr/local/go.
RUN curl -fsSL -o /tmp/go.zip "https://proxy.golang.org/golang.org/toolchain/@v/v0.0.1-go${GO_VERSION}.linux-amd64.zip" \
	&& cd /tmp && unzip -q go.zip && mv "golang.org/toolchain@v0.0.1-go${GO_VERSION}.linux-amd64" /usr/local/go \
	&& rm -rf /tmp/go.zip /tmp/golang.org
RUN curl -fsSL "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-x64.tar.xz" | tar -C /usr/local --strip-components=1 -xJ
ENV PATH=/usr/local/go/bin:/root/go/bin:$PATH GOTOOLCHAIN=local
RUN go install github.com/wailsapp/wails/v2/cmd/wails@${WAILS_VERSION}
