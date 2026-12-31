//go:build !windows

package singboxupdate

import (
	"context"
	"os/exec"
)

func stopServiceBeforeReplace(_ context.Context) (bool, error) {
	return false, nil
}

func defaultRestartService(ctx context.Context) error {
	return exec.CommandContext(
		ctx, "systemctl", "restart", "theatropolis-agent.service",
	).Run()
}
