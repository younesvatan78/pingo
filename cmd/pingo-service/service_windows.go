//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"pingo/internal/killswitch"
	"pingo/internal/service"
	"pingo/internal/version"
)

func isService() bool {
	ok, _ := svc.IsWindowsService()
	return ok
}

func runService(ctx context.Context, extra io.Writer) error {
	log, err := logger(extra)
	if err != nil {
		return err
	}
	log.Info("pingo service starting", "version", version.Version, "data", dataDir(), "pid", os.Getpid())
	s, err := service.New(dataDir(), log)
	if err != nil {
		log.Error("start failed", "err", err)
		return err
	}
	err = s.Run(ctx)
	log.Info("pingo service stopped", "err", err)
	return err
}

func runAsService() error { return svc.Run(serviceName, scmHandler{}) }

type scmHandler struct{}

func (scmHandler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- runService(ctx, nil) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				// Disconnecting removes the adapter, routes and firewall filters; give it time.
				status <- svc.Status{State: svc.StopPending, WaitHint: 15000}
				cancel()
				select {
				case <-done:
				case <-time.After(14 * time.Second):
				}
				return false, 0
			}
		case err := <-done:
			if err != nil {
				return true, 1 // non-zero exit: the SCM recovery policy restarts us
			}
			return false, 0
		}
	}
}

func install() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("open service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	cfg := mgr.Config{StartType: mgr.StartAutomatic, DisplayName: displayName, Description: description}
	s, err := m.OpenService(serviceName)
	if err == nil {
		// Already installed (an upgrade, or a reinstall from another folder): point it at
		// this exe and refresh its settings.
		stopService(s)
		old, err := s.Config()
		if err != nil {
			s.Close()
			return fmt.Errorf("read service config: %w", err)
		}
		cfg.BinaryPathName = `"` + exe + `"`
		cfg.ServiceType, cfg.ErrorControl, cfg.ServiceStartName = old.ServiceType, old.ErrorControl, old.ServiceStartName
		if err := s.UpdateConfig(cfg); err != nil {
			s.Close()
			return fmt.Errorf("update service: %w", err)
		}
	} else {
		if s, err = m.CreateService(serviceName, exe, cfg); err != nil {
			return fmt.Errorf("create service: %w", err)
		}
	}
	defer s.Close()
	// Restart after a crash: 1s, 2s, then 5s; the failure count resets after an hour.
	// The window is useless while the service is down, so waiting long helps nobody.
	s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 1 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
	}, 3600)
	s.SetRecoveryActionsOnNonCrashFailures(true)
	if err := s.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	fmt.Println("Pingo service installed and started.")
	return nil
}

// stop stops the service and waits for it (installers run this before replacing files).
func stop() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("open service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // not installed: nothing to stop
	}
	defer s.Close()
	// An installer is about to replace the files: ask the next start to reconnect if the
	// tunnel was up, as after a crash.
	os.WriteFile(filepath.Join(dataDir(), service.UpgradeMarker), nil, 0o600)
	return stopService(s)
}

// stopService asks the service to stop and waits up to 20 s for it to exit.
func stopService(s *mgr.Service) error {
	st, err := s.Control(svc.Stop)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return nil
		}
		return fmt.Errorf("stop service: %w", err)
	}
	for i := 0; i < 40 && st.State != svc.Stopped; i++ {
		time.Sleep(500 * time.Millisecond)
		if st, err = s.Query(); err != nil {
			return err
		}
	}
	if st.State != svc.Stopped {
		return errors.New("the service did not stop in time")
	}
	return nil
}

func uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("open service manager (run as administrator): %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return errors.New("not installed")
	}
	defer s.Close()
	if err := stopService(s); err != nil {
		return err
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("delete service: %w", err)
	}
	// Never leave the computer offline behind an uninstalled Pingo.
	if err := killswitch.Disable(); err != nil {
		fmt.Println("warning: could not remove the kill switch filters:", err)
	}
	fmt.Println("Pingo service removed.")
	return nil
}
