//go:build !windows

package singbox

import (
	"os"
	"os/exec"
)

type processPlatformHandle struct{}

func configureSubprocess(_ *exec.Cmd) {}

func (h *processPlatformHandle) attach(_ *os.Process) {}

func (h *processPlatformHandle) close() {}
