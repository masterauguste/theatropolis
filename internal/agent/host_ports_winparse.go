package agent

import (
	"encoding/binary"
	"net/netip"
)

func parseWindowsTCP4Table(buf []byte, out map[hostSocketKey]struct{}) {
	if len(buf) < 4 {
		return
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 24
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		port := binary.BigEndian.Uint16(row[8:10])
		if port == 0 {
			continue
		}
		var b [4]byte
		copy(b[:], row[4:8])
		addr := netip.AddrFrom4(b)
		out[hostSocketKey{network: "tcp", address: addr.String(), port: port}] = struct{}{}
	}
}

func parseWindowsTCP6Table(buf []byte, out map[hostSocketKey]struct{}) {
	if len(buf) < 4 {
		return
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 56
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		port := binary.BigEndian.Uint16(row[20:22])
		if port == 0 {
			continue
		}
		var b [16]byte
		copy(b[:], row[0:16])
		addr := netip.AddrFrom16(b).Unmap()
		out[hostSocketKey{network: "tcp", address: addr.String(), port: port}] = struct{}{}
	}
}

func parseWindowsUDP4Table(buf []byte, out map[hostSocketKey]struct{}) {
	if len(buf) < 4 {
		return
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 12
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		port := binary.BigEndian.Uint16(row[4:6])
		if port == 0 {
			continue
		}
		var b [4]byte
		copy(b[:], row[0:4])
		addr := netip.AddrFrom4(b)
		out[hostSocketKey{network: "udp", address: addr.String(), port: port}] = struct{}{}
	}
}

func parseWindowsUDP6Table(buf []byte, out map[hostSocketKey]struct{}) {
	if len(buf) < 4 {
		return
	}
	count := int(binary.LittleEndian.Uint32(buf[:4]))
	const rowSize = 28
	for i := 0; i < count && 4+(i+1)*rowSize <= len(buf); i++ {
		row := buf[4+i*rowSize : 4+(i+1)*rowSize]
		port := binary.BigEndian.Uint16(row[20:22])
		if port == 0 {
			continue
		}
		var b [16]byte
		copy(b[:], row[0:16])
		addr := netip.AddrFrom16(b).Unmap()
		out[hostSocketKey{network: "udp", address: addr.String(), port: port}] = struct{}{}
	}
}
