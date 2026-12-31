//go:build windows

package agentupdate

import (
	"context"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const windowsAgentServiceName = "TheatropolisAgent"

func windowsServiceNameForComponent(component string) (string, error) {
	if component != "agent" {
		return "", errors.New("Windows service updates support only the agent component")
	}
	return windowsAgentServiceName, nil
}

func stopServiceBeforeReplace(ctx context.Context, component string) (bool, error) {
	serviceName, err := windowsServiceNameForComponent(component)
	if err != nil {
		return false, err
	}
	m, err := mgr.Connect()
	if err != nil {
		return false, fmt.Errorf("connect to Windows service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return false, fmt.Errorf("open Windows service %s: %w", serviceName, err)
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		return false, fmt.Errorf("query Windows service %s: %w", serviceName, err)
	}
	if status.State == svc.Stopped {
		return false, nil
	}
	if status.State != svc.StopPending {
		if _, err := s.Control(svc.Stop); err != nil {
			return false, fmt.Errorf("stop Windows service %s: %w", serviceName, err)
		}
	}
	if err := waitForServiceState(ctx, s, svc.Stopped, 30*time.Second); err != nil {
		return true, err
	}
	// Give Windows a brief moment to release executable image file handles.
	time.Sleep(250 * time.Millisecond)
	return true, nil
}

func defaultRestartService(ctx context.Context, component string) error {
	serviceName, err := windowsServiceNameForComponent(component)
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to Windows service manager: %w", err)
	}
	defer m.Disconnect()

	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("open Windows service %s: %w", serviceName, err)
	}
	defer s.Close()

	status, err := s.Query()
	if err != nil {
		return fmt.Errorf("query Windows service %s: %w", serviceName, err)
	}
	if status.State != svc.Stopped {
		if status.State != svc.StopPending {
			if _, err := s.Control(svc.Stop); err != nil {
				return fmt.Errorf("stop Windows service %s: %w", serviceName, err)
			}
		}
		if err := waitForServiceState(ctx, s, svc.Stopped, 30*time.Second); err != nil {
			return err
		}
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("start Windows service %s: %w", serviceName, err)
	}
	return waitForServiceState(ctx, s, svc.Running, 30*time.Second)
}

func waitForServiceState(ctx context.Context, s *mgr.Service, desired svc.State, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		status, err := s.Query()
		if err != nil {
			return fmt.Errorf("poll Windows service state: %w", err)
		}
		if status.State == desired {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for Windows service state %d (current %d)", desired, status.State)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
