package agent

import (
	"encoding/binary"
	"net/netip"
	"testing"
)

func TestParseWindowsSocketTables(t *testing.T) {
	seen := make(map[hostSocketKey]struct{})

	// MIB_TCPTABLE_OWNER_PID: 2 rows (0.0.0.0:443 + 127.0.0.1:0 skipped)
	tcp4 := make([]byte, 4+2*24)
	binary.LittleEndian.PutUint32(tcp4[0:4], 2)
	// Row 0: 0.0.0.0:443
	binary.LittleEndian.PutUint32(tcp4[4:8], 2) // LISTEN
	copy(tcp4[8:12], []byte{0, 0, 0, 0})
	binary.BigEndian.PutUint16(tcp4[12:14], 443)
	binary.LittleEndian.PutUint32(tcp4[24:28], 1234)
	// Row 1: 127.0.0.1:0 (should be ignored)
	copy(tcp4[32:36], []byte{127, 0, 0, 1})
	binary.BigEndian.PutUint16(tcp4[36:38], 0)
	parseWindowsTCP4Table(tcp4, seen)

	// MIB_TCP6TABLE_OWNER_PID: 1 row ([::]:8443)
	tcp6 := make([]byte, 4+56)
	binary.LittleEndian.PutUint32(tcp6[0:4], 1)
	copy(tcp6[4:20], netip.MustParseAddr("::").AsSlice())
	binary.BigEndian.PutUint16(tcp6[24:26], 8443)
	binary.LittleEndian.PutUint32(tcp6[56:60], 2345)
	parseWindowsTCP6Table(tcp6, seen)

	// MIB_UDPTABLE_OWNER_PID: 1 row (192.0.2.10:51820)
	udp4 := make([]byte, 4+12)
	binary.LittleEndian.PutUint32(udp4[0:4], 1)
	copy(udp4[4:8], []byte{192, 0, 2, 10})
	binary.BigEndian.PutUint16(udp4[8:10], 51820)
	binary.LittleEndian.PutUint32(udp4[12:16], 3456)
	parseWindowsUDP4Table(udp4, seen)

	// MIB_UDP6TABLE_OWNER_PID: 1 row (::ffff:10.0.0.5:443 -> unmapped to 10.0.0.5)
	udp6 := make([]byte, 4+28)
	binary.LittleEndian.PutUint32(udp6[0:4], 1)
	copy(udp6[4:20], netip.MustParseAddr("::ffff:10.0.0.5").AsSlice())
	binary.BigEndian.PutUint16(udp6[24:26], 443)
	binary.LittleEndian.PutUint32(udp6[28:32], 4567)
	parseWindowsUDP6Table(udp6, seen)

	expected := []hostSocketKey{
		{network: "tcp", address: "0.0.0.0", port: 443},
		{network: "tcp", address: "::", port: 8443},
		{network: "udp", address: "192.0.2.10", port: 51820},
		{network: "udp", address: "10.0.0.5", port: 443},
	}
	if len(seen) != len(expected) {
		t.Fatalf("got %d sockets (%v), want %d", len(seen), seen, len(expected))
	}
	for _, key := range expected {
		if _, ok := seen[key]; !ok {
			t.Fatalf("missing expected socket %+v in %v", key, seen)
		}
	}
}
