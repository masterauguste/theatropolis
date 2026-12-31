//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/masterauguste/theatropolis/internal/agentupdate"
	"github.com/masterauguste/theatropolis/internal/singboxupdate"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const windowsServiceName = "TheatropolisAgent"

func defaultStateDirectory() string {
	base := strings.TrimSpace(os.Getenv("ProgramData"))
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "Theatropolis", "agent")
}

func defaultSingBoxBinaryPath() string {
	base := strings.TrimSpace(os.Getenv("ProgramFiles"))
	if base == "" {
		base = `C:\Program Files`
	}
	return filepath.Join(base, "Theatropolis", "sing-box.exe")
}

func defaultACMERelayMarkerPath() string {
	return ""
}

func validACMEHTTP01RelayMarker(_ string) (bool, error) {
	return false, nil
}

func installedWindowsHelperPath() (string, bool) {
	executable, err := os.Executable()
	if err != nil {
		return "", false
	}
	helperPath := filepath.Join(filepath.Dir(executable), "theatropolis-update-helper.exe")
	info, err := os.Stat(helperPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	return helperPath, true
}

func singBoxUpdateHelperAvailable() bool {
	_, ok := installedWindowsHelperPath()
	return ok
}

func configureUpdateTriggers(
	stateDirectory string,
	singBoxPath string,
	agentScheduler *agentupdate.Scheduler,
	singBoxScheduler *singboxupdate.Scheduler,
) {
	runnerDir := filepath.Join(filepath.Clean(stateDirectory), ".update-runner")
	_ = os.RemoveAll(runnerDir)

	agentExe, err := os.Executable()
	if err != nil {
		slog.Warn("could not determine agent executable path for Windows updates", "error", err)
		return
	}
	helperPath, ok := installedWindowsHelperPath()
	if !ok {
		slog.Warn("theatropolis-update-helper.exe not found beside agent executable; remote updates unavailable")
		return
	}

	if agentScheduler != nil {
		agentScheduler.OnScheduled = func() {
			if err := launchDetachedUpdateHelper(
				runnerDir,
				helperPath,
				"apply-theatropolis",
				"--state-dir", stateDirectory,
				"--install-path", agentExe,
				"--helper-install-path", helperPath,
				"--component", "agent",
			); err != nil {
				slog.Error("failed to launch Windows agent update helper", "error", err)
			}
		}
	}

	if singBoxScheduler != nil {
		libraryPath := filepath.Join(filepath.Dir(filepath.Clean(singBoxPath)), "libcronet.dll")
		singBoxScheduler.OnScheduled = func() {
			if err := launchDetachedUpdateHelper(
				runnerDir,
				helperPath,
				"apply-sing-box",
				"--state-dir", stateDirectory,
				"--install-path", singBoxPath,
				"--library-path", libraryPath,
			); err != nil {
				slog.Error("failed to launch Windows sing-box update helper", "error", err)
			}
		}
	}
}

// launchDetachedUpdateHelper copies theatropolis-update-helper.exe into a
// temporary staging file before launching it detached so replacing the
// installed helper binary never hits a Windows executable file lock.
func launchDetachedUpdateHelper(runnerDir, helperPath string, args ...string) error {
	if err := os.MkdirAll(runnerDir, 0o700); err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	stagedPath := filepath.Join(runnerDir, "helper-"+hex.EncodeToString(suffix[:])+".exe")
	if err := copyFileExact(helperPath, stagedPath); err != nil {
		return err
	}
	cmd := exec.Command(stagedPath, args...)
	cmd.Dir = runnerDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(stagedPath)
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func copyFileExact(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}

func runManagedAgent(runFn func(context.Context) error) error {
	isService, err := svc.IsWindowsService()
	if err == nil && isService {
		return svc.Run(windowsServiceName, &windowsAgentService{runFn: runFn})
	}
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()
	return runFn(ctx)
}

type windowsAgentService struct {
	runFn func(context.Context) error
}

func (s *windowsAgentService) Execute(
	_ []string,
	requests <-chan svc.ChangeRequest,
	changes chan<- svc.Status,
) (bool, uint32) {
	const acceptedCommands = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := make(chan error, 1)
	go func() {
		done <- s.runFn(ctx)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: acceptedCommands}

	for {
		select {
		case runErr := <-done:
			changes <- svc.Status{State: svc.StopPending}
			if runErr != nil {
				slog.Error("windows service agent loop exited with error", "error", runErr)
				return false, 1
			}
			return false, 0
		case req := <-requests:
			switch req.Cmd {
			case svc.Interrogate:
				changes <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				<-done
				return false, 0
			}
		}
	}
}
