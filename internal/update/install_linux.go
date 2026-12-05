package update

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Kind tells how Pingo was installed: by the .deb, the .rpm or the Arch package. A manual
// install (the .tar.gz) or a development run gives "", and updates are then only announced.
func Kind() string {
	if _, err := os.Stat("/var/lib/dpkg/info/pingo.list"); err == nil {
		return KindDeb
	}
	if path, err := exec.LookPath("rpm"); err == nil && exec.Command(path, "-q", "pingo").Run() == nil {
		return KindRPM
	}
	if path, err := exec.LookPath("pacman"); err == nil && exec.Command(path, "-Q", "pingo").Run() == nil {
		return KindArch
	}
	return ""
}

// Install hands the downloaded package to the system's package manager, in a transient
// systemd unit so it outlives this service: the package's scripts stop the service (leaving
// the marker that makes it reconnect), replace the files and start it again.
func Install(path string) error {
	var cmd []string
	switch Kind() {
	case KindDeb:
		cmd = []string{"apt-get", "install", "-y", "--allow-downgrades", path}
	case KindRPM:
		if _, err := exec.LookPath("dnf"); err == nil {
			cmd = []string{"dnf", "install", "-y", path}
		} else {
			cmd = []string{"zypper", "--non-interactive", "install", "--allow-unsigned-rpm", path}
		}
	case KindArch:
		cmd = []string{"pacman", "-U", "--noconfirm", path}
	default:
		return errors.New("this installation cannot update itself; download the new version instead")
	}
	args := append([]string{"--collect", "--quiet", "--unit=pingo-update", "--setenv=DEBIAN_FRONTEND=noninteractive"}, cmd...)
	out, err := exec.Command("systemd-run", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("start the update: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
