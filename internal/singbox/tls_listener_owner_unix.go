//go:build !windows

package singbox

func ownsTLSListener(pid int, target tlsReadinessTarget) bool {
	return processOwnsTLSListener("/proc", pid, target)
}
