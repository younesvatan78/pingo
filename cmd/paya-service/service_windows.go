//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"paya/internal/killswitch"
	"paya/internal/service"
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
	log.Info("paya service starting", "data", dataDir(), "pid", os.Getpid())
	s, err := service.New(dataDir(), log)
	if err != nil {
		log.Error("start failed", "err", err)
		return err
	}
	err = s.Run(ctx)
	log.Info("paya service stopped", "err", err)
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
	if s, err := m.OpenService(serviceName); err == nil {
		s.Close()
		return errors.New("already installed; run uninstall first")
	}
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		StartType:   mgr.StartAutomatic,
		DisplayName: displayName,
		Description: description,
	})
	if err != nil {
		return fmt.Errorf("create service: %w", err)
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
	fmt.Println("Paya service installed and started.")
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
	if st, err := s.Control(svc.Stop); err == nil {
		for i := 0; i < 30 && st.State != svc.Stopped; i++ {
			time.Sleep(500 * time.Millisecond)
			if st, err = s.Query(); err != nil {
				break
			}
		}
	} else if !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return fmt.Errorf("stop service: %w", err)
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("delete service: %w", err)
	}
	// Never leave the computer offline behind an uninstalled Paya.
	if err := killswitch.Disable(); err != nil {
		fmt.Println("warning: could not remove the kill switch filters:", err)
	}
	fmt.Println("Paya service removed.")
	return nil
}
