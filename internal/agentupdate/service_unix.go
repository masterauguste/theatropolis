//go:build !windows

package agentupdate

import (
	"context"
	"os/exec"
)

func stopServiceBeforeReplace(_ context.Context, _ string) (bool, error) {
	return false, nil
}

func defaultRestartService(ctx context.Context, component string) error {
	return exec.CommandContext(
		ctx,
		"systemctl",
		"restart",
		"theatropolis-"+component+".service",
	).Run()
}
