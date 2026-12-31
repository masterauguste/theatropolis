//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"github.com/masterauguste/theatropolis/internal/agentupdate"
	"github.com/masterauguste/theatropolis/internal/singbox"
	"github.com/masterauguste/theatropolis/internal/singboxupdate"
)

func defaultStateDirectory() string {
	return "/var/lib/theatropolis/agent"
}

func defaultSingBoxBinaryPath() string {
	return "/usr/local/bin/sing-box"
}

func defaultACMERelayMarkerPath() string {
	return "/etc/theatropolis/acme-http01-master-relay"
}

func validACMEHTTP01RelayMarker(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect ACME HTTP-01 relay marker: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
		return false, errors.New("ACME HTTP-01 relay marker must be a non-writable regular file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return false, errors.New("ACME HTTP-01 relay marker must be owned by root")
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read ACME HTTP-01 relay marker: %w", err)
	}
	if strings.TrimSpace(string(contents)) != strconv.Itoa(singbox.ACMEHTTP01RelayPort) {
		return false, errors.New("ACME HTTP-01 relay marker has an unsupported version")
	}
	return true, nil
}

func singBoxUpdateHelperAvailable() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	info, err := os.Lstat(
		"/etc/systemd/system/theatropolis-sing-box-update.path",
	)
	return err == nil && info.Mode().IsRegular()
}

func configureUpdateTriggers(
	_ string,
	_ string,
	_ *agentupdate.Scheduler,
	_ *singboxupdate.Scheduler,
) {
}

func runManagedAgent(runFn func(context.Context) error) error {
	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()
	return runFn(ctx)
}
