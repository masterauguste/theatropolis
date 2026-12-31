//go:build windows

package singbox

import (
	"os"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type processPlatformHandle struct {
	mu  sync.Mutex
	job windows.Handle
}

func configureSubprocess(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
}

// attach binds the started sing-box child process to a Windows Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so an unexpected Agent crash or service
// termination never leaves an orphaned sing-box.exe holding proxy ports.
func (h *processPlatformHandle) attach(proc *os.Process) {
	if proc == nil || proc.Pid <= 0 {
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
			LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
		},
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	procHandle, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(proc.Pid),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	assignErr := windows.AssignProcessToJobObject(job, procHandle)
	_ = windows.CloseHandle(procHandle)
	if assignErr != nil {
		_ = windows.CloseHandle(job)
		return
	}
	h.mu.Lock()
	h.job = job
	h.mu.Unlock()
}

func (h *processPlatformHandle) close() {
	h.mu.Lock()
	job := h.job
	h.job = 0
	h.mu.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}
