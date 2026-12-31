//go:build windows

package singbox

import (
	"encoding/binary"
	"net/netip"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapiDLL            = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTcpTbl  = iphlpapiDLL.NewProc("GetExtendedTcpTable")
	procGetExtendedUdpTbl  = iphlpapiDLL.NewProc("GetExtendedUdpTable")
)

const (
	winAFInet                 = 2
	winAFInet6                = 23
	winTCPTableOwnerPIDListen = 3
	winUDPTableOwnerPID       = 1
	winMaxSocketTableBytes    = 16 << 20
)

func ownsTLSListener(pid int, target tlsReadinessTarget) bool {
	address, err := netip.ParseAddrPort(target.address)
	if err != nil || pid <= 0 {
		return false
	}
	targetPID := uint32(pid)
	targetAddr := address.Addr().Unmap()
	targetPort := address.Port()

	if target.protocol == "hysteria2" {
		if buf, err := fetchWinSocketTable(procGetExtendedUdpTbl, winAFInet, winUDPTableOwnerPID); err == nil {
			if matchWinUDP4Owner(buf, targetPID, targetAddr, targetPort) {
				return true
			}
		}
		if buf, err := fetchWinSocketTable(procGetExtendedUdpTbl, winAFInet6, winUDPTableOwnerPID); err == nil {
			if matchWinUDP6Owner(buf, targetPID, targetAddr, targetPort) {
				return true
			}
		}
		return false
	}

	if buf, err := fetchWinSocketTable(procGetExtendedTcpTbl, winAFInet, winTCPTableOwnerPIDListen); err == nil {
		if matchWinTCP4Owner(buf, targetPID, targetAddr, targetPort) {
			return true
		}
	}
	if buf, err := fetchWinSocketTable(procGetExtendedTcpTbl, winAFInet6, winTCPTableOwnerPIDListen); err == nil {
		if matchWinTCP6Owner(buf, targetPID, targetAddr, targetPort) {
			return true
		}
	}
	return false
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

func matchWinTCP4Owner(buf []byte, pid uint32, targetAddr netip.Addr, targetPort uint16) bool {
	if len(buf) < 4 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 24
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[20:24]) != pid {
			continue
		}
		if binary.BigEndian.Uint16(row[8:10]) != targetPort {
			continue
		}
		var b [4]byte
		copy(b[:], row[4:8])
		addr := netip.AddrFrom4(b)
		if addr.IsUnspecified() || addr == targetAddr {
			return true
		}
	}
	return false
}

func matchWinTCP6Owner(buf []byte, pid uint32, targetAddr netip.Addr, targetPort uint16) bool {
	if len(buf) < 4 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 56
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[52:56]) != pid {
			continue
		}
		if binary.BigEndian.Uint16(row[20:22]) != targetPort {
			continue
		}
		var b [16]byte
		copy(b[:], row[0:16])
		addr := netip.AddrFrom16(b).Unmap()
		if addr.IsUnspecified() || addr == targetAddr {
			return true
		}
	}
	return false
}

func matchWinUDP4Owner(buf []byte, pid uint32, targetAddr netip.Addr, targetPort uint16) bool {
	if len(buf) < 4 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 12
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[8:12]) != pid {
			continue
		}
		if binary.BigEndian.Uint16(row[4:6]) != targetPort {
			continue
		}
		var b [4]byte
		copy(b[:], row[0:4])
		addr := netip.AddrFrom4(b)
		if addr.IsUnspecified() || addr == targetAddr {
			return true
		}
	}
	return false
}

func matchWinUDP6Owner(buf []byte, pid uint32, targetAddr netip.Addr, targetPort uint16) bool {
	if len(buf) < 4 {
		return false
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 28
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		if binary.LittleEndian.Uint32(row[24:28]) != pid {
			continue
		}
		if binary.BigEndian.Uint16(row[20:22]) != targetPort {
			continue
		}
		var b [16]byte
		copy(b[:], row[0:16])
		addr := netip.AddrFrom16(b).Unmap()
		if addr.IsUnspecified() || addr == targetAddr {
			return true
		}
	}
	return false
}
