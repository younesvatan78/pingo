// paya-service is the Paya background service. It runs as LocalSystem so the window never
// needs admin rights: creating the tunnel adapter, routes and firewall filters happens here.
//
//	paya-service install     register and start the Windows service (admin)
//	paya-service uninstall   stop and remove it (admin)
//	paya-service run         run in this console (debugging; Ctrl+C to stop)
//	paya-service stop        stop the service and wait for it (admin; used by the installer)
//	paya-service version     print the version
//	paya-service killswitch-off   remove the kill switch filters (admin; emergency)
package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"

	"paya/internal/killswitch"
	"paya/internal/version"
)

const (
	serviceName = "Paya"
	displayName = "Paya VPN"
	description = "Runs the Paya VPN tunnel. Stopping it disconnects the VPN."
)

func dataDir() string {
	if pd := os.Getenv("ProgramData"); pd != "" {
		return filepath.Join(pd, "Paya")
	}
	return filepath.Join(os.TempDir(), "paya-data")
}

func main() {
	// Soft heap cap: the GC works harder near it instead of letting the heap balloon.
	debug.SetMemoryLimit(64 << 20)
	captureCrashes()

	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var err error
	switch cmd {
	case "install":
		err = install()
	case "uninstall":
		err = uninstall()
	case "stop":
		err = stop()
	case "version":
		fmt.Println(version.Version)
	case "killswitch-off":
		err = killswitch.Disable()
		if err == nil {
			fmt.Println("Kill switch filters removed.")
		}
	case "run":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		err = runService(ctx, os.Stderr)
	case "":
		if isService() {
			err = runAsService()
		} else {
			fmt.Fprintln(os.Stderr, "usage: paya-service install | uninstall | stop | run | version | killswitch-off")
			os.Exit(2)
		}
	default:
		fmt.Fprintln(os.Stderr, "usage: paya-service install | uninstall | stop | run | version | killswitch-off")
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "paya-service:", err)
		os.Exit(1)
	}
}

// rotatingFile is a log file capped at maxSize; the previous one is kept as .1.
type rotatingFile struct {
	mu      sync.Mutex
	path    string
	f       *os.File
	size    int64
	maxSize int64
}

func openLog(dir string) (*rotatingFile, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	r := &rotatingFile{path: filepath.Join(dir, "service.log"), maxSize: 4 << 20}
	return r, r.open()
}

func (r *rotatingFile) open() error {
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, _ := f.Stat()
	r.f, r.size = f, st.Size()
	return nil
}

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.size+int64(len(p)) > r.maxSize {
		r.f.Close()
		os.Rename(r.path, r.path+".1")
		if err := r.open(); err != nil {
			return 0, err
		}
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

// logger writes to the service log file, and also to extra (the console in "run" mode).
func logger(extra io.Writer) (*slog.Logger, error) {
	f, err := openLog(filepath.Join(dataDir(), "logs"))
	if err != nil {
		return nil, err
	}
	var w io.Writer = f
	if extra != nil {
		w = io.MultiWriter(f, extra)
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo})), nil
}

// captureCrashes sends Go's own crash report (panics, fatal errors, with every goroutine's
// stack) to logs\crash.log. A service has no console, so without this a crash leaves only
// "terminated unexpectedly" in the event log.
func captureCrashes() {
	dir := filepath.Join(dataDir(), "logs")
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "crash.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	if st, _ := f.Stat(); st != nil && st.Size() > 8<<20 { // keep it bounded
		f.Truncate(0)
	}
	debug.SetTraceback("all")
	debug.SetCrashOutput(f, debug.CrashOptions{})
}
