package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScanHostListeningSocketsParsesPerInterfaceAndTagsManaged(t *testing.T) {
	dir := t.TempDir()
	tcpFile := filepath.Join(dir, "tcp")
	tcp6File := filepath.Join(dir, "tcp6")
	udpFile := filepath.Join(dir, "udp")
	udp6File := filepath.Join(dir, "udp6")
	activeCfg := filepath.Join(dir, "active.json")

	// 127.0.0.1:8080 (0100007F:1F90), 45.131.71.16:8443 (1047832D:20FB), established ignored (st 01)
	if err := os.WriteFile(tcpFile, []byte(`  sl  local_address rem_address   st tx_queue rx_queue
   0: 0100007F:1F90 00000000:0000 0A 00000000:00000000
   1: 1047832D:20FB 00000000:0000 0A 00000000:00000000
   2: 1047832D:1111 01020304:01BB 01 00000000:00000000
`), 0o600); err != nil {
		t.Fatal(err)
	}
	// [::]:443 (Caddy), [::]:20045 (managed peer probe), [2a0e:6a80:0003:0a09::]:9443
	if err := os.WriteFile(tcp6File, []byte(`  sl  local_address                         remote_address                        st
   0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 0A
   1: 00000000000000000000000000000000:4E4D 00000000000000000000000000000000:0000 0A
   2: 806A0E2A090A03000000000000000000:24E3 00000000000000000000000000000000:0000 0A
`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 0.0.0.0:20050 (managed WG), connected client socket ignored (rem port != 0)
	if err := os.WriteFile(udpFile, []byte(`   sl  local_address rem_address   st
   0: 00000000:4E52 00000000:0000 07
   1: 1047832D:9999 08080808:0035 01
`), 0o600); err != nil {
		t.Fatal(err)
	}
	// [::]:443 UDP (Caddy QUIC)
	if err := os.WriteFile(udp6File, []byte(`   sl  local_address                         remote_address                        st
   0: 00000000000000000000000000000000:01BB 00000000000000000000000000000000:0000 07
`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activeCfg, []byte(`{
		"inbounds": [{"type": "anytls", "listen": "45.131.71.16", "listen_port": 8443}],
		"endpoints": [{"type": "wireguard", "listen_port": 20050}]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	sockets, err := scanHostListeningSocketsFromFiles(tcpFile, tcp6File, udpFile, udp6File, managedHostSockets(activeCfg))
	if err != nil {
		t.Fatal(err)
	}
	byKey := map[hostSocketKey]bool{}
	for _, s := range sockets {
		byKey[hostSocketKey{network: s.GetNetwork(), address: s.GetAddress(), port: uint16(s.GetPort())}] = s.GetManaged()
	}
	want := map[hostSocketKey]bool{
		{network: "tcp", address: "::", port: 443}:                  false,
		{network: "udp", address: "::", port: 443}:                  false,
		{network: "tcp", address: "127.0.0.1", port: 8080}:          false,
		{network: "tcp", address: "45.131.71.16", port: 8443}:       true,
		{network: "tcp", address: "2a0e:6a80:3:a09::", port: 9443}:  false,
		{network: "tcp", address: "::", port: 20045}:                true,
		{network: "udp", address: "0.0.0.0", port: 20050}:           true,
	}
	if len(byKey) != len(want) {
		t.Fatalf("got %d sockets %+v, want %d %+v", len(byKey), byKey, len(want), want)
	}
	for k, wantManaged := range want {
		gotManaged, exists := byKey[k]
		if !exists || gotManaged != wantManaged {
			t.Errorf("socket %+v: exists=%v managed=%v, want managed=%v", k, exists, gotManaged, wantManaged)
		}
	}
}
