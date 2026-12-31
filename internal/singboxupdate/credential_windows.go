//go:build windows

package singboxupdate

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
)

func configureUnprivilegedCommand(
	command *exec.Cmd,
	_ string,
	stateDirectory string,
	libraryDirectory string,
) error {
	command.Dir = stateDirectory
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	command.SysProcAttr.HideWindow = true

	env := []string{
		"PATH=" + libraryDirectory,
	}
	for _, key := range []string{"SystemRoot", "WINDIR", "TEMP", "TMP"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			env = append(env, key+"="+value)
		}
	}
	command.Env = env
	return nil
}
