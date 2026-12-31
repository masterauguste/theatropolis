//go:build windows

package agent

import (
	"errors"
	"unsafe"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
	"golang.org/x/sys/windows"
)

var (
	agentIphlpapiDLL      = windows.NewLazySystemDLL("iphlpapi.dll")
	agentGetExtendedTcp   = agentIphlpapiDLL.NewProc("GetExtendedTcpTable")
	agentGetExtendedUdp   = agentIphlpapiDLL.NewProc("GetExtendedUdpTable")
)

const (
	winAFInet                 = 2
	winAFInet6                = 23
	winTCPTableOwnerPIDListen = 3
	winUDPTableOwnerPID       = 1
	winMaxSocketTableBytes    = 16 << 20
)

func scanPlatformListeningSockets(managed map[hostSocketKey]bool) ([]*controlv1.HostListeningSocket, error) {
	seen := make(map[hostSocketKey]struct{})
	readable := 0
	var lastErr error

	if buf, err := fetchWinSocketTable(agentGetExtendedTcp, winAFInet, winTCPTableOwnerPIDListen); err == nil {
		readable++
		parseWindowsTCP4Table(buf, seen)
	} else {
		lastErr = err
	}
	if buf, err := fetchWinSocketTable(agentGetExtendedTcp, winAFInet6, winTCPTableOwnerPIDListen); err == nil {
		readable++
		parseWindowsTCP6Table(buf, seen)
	} else {
		lastErr = err
	}
	if buf, err := fetchWinSocketTable(agentGetExtendedUdp, winAFInet, winUDPTableOwnerPID); err == nil {
		readable++
		parseWindowsUDP4Table(buf, seen)
	} else {
		lastErr = err
	}
	if buf, err := fetchWinSocketTable(agentGetExtendedUdp, winAFInet6, winUDPTableOwnerPID); err == nil {
		readable++
		parseWindowsUDP6Table(buf, seen)
	} else {
		lastErr = err
	}

	if readable == 0 {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errors.New("unable to query Windows IP Helper socket tables")
	}
	return buildHostListeningSockets(seen, managed), nil
}

func fetchWinSocketTable(proc *windows.LazyProc, af, tableClass uintptr) ([]byte, error) {
	var size uint32
	for attempt := 0; attempt < 4; attempt++ {
		var buf []byte
		var ptr uintptr
		if size > 0 {
			if size > winMaxSocketTableBytes {
				return nil, windows.ERROR_NOT_ENOUGH_MEMORY
			}
			buf = make([]byte, size)
			ptr = uintptr(unsafe.Pointer(&buf[0]))
		}
		r1, _, _ := proc.Call(
			ptr,
			uintptr(unsafe.Pointer(&size)),
			0,
			af,
			tableClass,
			0,
		)
		if r1 == 0 {
			return buf[:size], nil
		}
		if r1 != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
			return nil, windows.Errno(r1)
		}
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}
