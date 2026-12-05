//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"pingo/internal/killswitch"
	"pingo/internal/service"
)

// The packages ship the unit in /usr/lib/systemd/system; "install" writes it to /etc only
// for a manual install (the .tar.gz), pointing at wherever this program is.
const (
	unitName     = "pingo.service"
	packagedUnit = "/usr/lib/systemd/system/" + unitName
	localUnit    = "/etc/systemd/system/" + unitName
)

func unitText(exe string) string {
	return `[Unit]
Description=` + displayName + `
Documentation=https://github.com/younesvatan78/pingo
Wants=network-online.target
After=network-online.target

[Service]
ExecStart=` + exe + `
Restart=on-failure
RestartSec=2
TimeoutStopSec=20

[Install]
WantedBy=multi-user.target
`
}

// isService reports whether systemd started this process (it sets INVOCATION_ID).
func isService() bool { return os.Getenv("INVOCATION_ID") != "" }

func runAsService() error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return runService(ctx, nil)
}

func runService(ctx context.Context, extra io.Writer) error {
	if os.Geteuid() != 0 {
		return errors.New("the tunnel needs root: run with sudo")
	}
	ctx, stop := signal.NotifyContext(ctx, syscall.SIGTERM)
	defer stop()
	log, err := logger(extra)
	if err != nil {
		return err
	}
	s, err := service.New(dataDir(), log)
	if err != nil {
		return err
	}
	return s.Run(ctx)
}

func systemctl(args ...string) error {
	out, err := exec.Command("systemctl", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func needRoot() error {
	if os.Geteuid() != 0 {
		return errors.New("run as root (sudo)")
	}
	return nil
}

func install() error {
	if err := needRoot(); err != nil {
		return err
	}
	if _, err := os.Stat(packagedUnit); err != nil {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if exe, err = filepath.EvalSymlinks(exe); err != nil {
			return err
		}
		if err := os.WriteFile(localUnit, []byte(unitText(exe)), 0o644); err != nil {
			return err
		}
	}
	if err := systemctl("daemon-reload"); err != nil {
		return err
	}
	return systemctl("enable", "--now", unitName)
}

// stop stops the service before its files are replaced, and asks the next start to
// reconnect if the tunnel was up, as after a crash.
func stop() error {
	if err := needRoot(); err != nil {
		return err
	}
	if exec.Command("systemctl", "is-active", "--quiet", unitName).Run() != nil {
		return nil // not running
	}
	os.MkdirAll(dataDir(), 0o700)
	os.WriteFile(filepath.Join(dataDir(), service.UpgradeMarker), nil, 0o600)
	return systemctl("stop", unitName)
}

func uninstall() error {
	if err := needRoot(); err != nil {
		return err
	}
	systemctl("disable", "--now", unitName) // fine if it was never enabled
	if _, err := os.Stat(localUnit); err == nil {
		os.Remove(localUnit)
		systemctl("daemon-reload")
	}
	os.Remove(filepath.Join(dataDir(), service.UpgradeMarker))
	return killswitch.Disable()
}
