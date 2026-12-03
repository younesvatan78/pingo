// Package version holds the Paya version, set at build time:
//
//	-ldflags "-X paya/internal/version.Version=1.2.3"
package version

// Version is "dev" in builds that did not set it.
var Version = "dev"
