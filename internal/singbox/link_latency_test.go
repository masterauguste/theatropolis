package singbox

import "testing"

func TestParseLinkLatencyTargetsSelectsManagedRelayLinks(t *testing.T) {
	targets, err := ParseLinkLatencyTargets([]byte(`{
		"inbounds": [
			{"type":"direct","tag":"tp-wg-probe-rev1","listen":"::1","listen_port":20000,"network":"tcp","override_address":"fd73:7468:6561::2","override_port":20001}
		],
		"outbounds": [
			{"type":"anytls","tag":"tp-out-first","server":"203.0.113.10","server_port":443,"password":"secret"},
			{"type":"shadowsocks","tag":"tp-out-second","server":"2001:db8::10","server_port":20048},
			{"type":"hysteria2","tag":"tp-out-udp","server":"203.0.113.11","server_port":443,"tls":{"server_name":"hy.example"},"obfs":{"type":"salamander","password":"secret"}},
			{"type":"socks","tag":"tp-out-rev1","server":"fd73:7468:6561::2","server_port":20001,"version":"5","username":"lnk_rev1-link-l-rev1","password":"wg-secret","detour":"tp-wg-parent-abc"},
			{"type":"socks","tag":"tp-out-rev-missing-bridge","server":"fd73:7468:6561::3","server_port":20002,"version":"5","username":"u","password":"p","detour":"tp-wg-parent-abc"},
			{"type":"anytls","tag":"manual","server":"203.0.113.12","server_port":443}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 4 ||
		targets[0].OutboundTag != "tp-out-first" || targets[0].Transport != "tcp" || targets[0].Port != PeerLatencyListenPort ||
		targets[1].Transport != "tcp" || targets[1].Port != PeerLatencyListenPort ||
		targets[2].Transport != "tcp" || targets[2].Port != PeerLatencyListenPort ||
		targets[3].OutboundTag != "tp-out-rev1" || targets[3].Transport != "reverse_wireguard" ||
		targets[3].Address != "fd73:7468:6561::2" || targets[3].ProbePort != 20000 ||
		targets[3].Username != "lnk_rev1-link-l-rev1" || targets[3].Password != "wg-secret" {
		t.Fatalf("targets = %#v", targets)
	}
}
