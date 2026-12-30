package subscription

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/masterauguste/theatropolis/internal/proxynode"
)

func TestValidateNodeAcceptsDNSHostnamesAndRejectsURLs(t *testing.T) {
	base := Node{Name: "Cinema", Protocol: proxynode.ProtocolAnyTLS, Port: 443, Password: "secret"}
	for _, server := range []string{"203.0.113.8", "2001:db8::8", "v4.edge.example"} {
		node := base
		node.Server = server
		if err := ValidateNode(node); err != nil {
			t.Errorf("ValidateNode(%q) error = %v", server, err)
		}
	}
	for _, server := range []string{"", "localhost", "https://edge.example", "edge.example:443", "*.edge.example"} {
		node := base
		node.Server = server
		if err := ValidateNode(node); err == nil {
			t.Errorf("ValidateNode(%q) error = nil", server)
		}
	}
}

func TestRenderProfilesKeepNodesAndRulesSeparate(t *testing.T) {
	profile := Profile{
		Name: "alice", Default: proxynode.SubscriptionProxy, RuleSetBaseURL: "https://master.example/subscription-rule-sets",
		Nodes: []Node{
			{Name: "Cinema", Protocol: proxynode.ProtocolShadowsocks, Server: "203.0.113.8", Port: 20048, Method: "2022-blake3-aes-256-gcm", ServerKey: "server-key", Password: "user-key"},
			{Name: "Stage", Protocol: proxynode.ProtocolAnyTLS, Server: "v6.edge.example", Port: 443, Password: "secret", ServerName: "proxy.example.com", Insecure: true},
		},
		Rules: []proxynode.SubscriptionRule{
			{ID: "sru_012345678901234567890123", Order: 0, Match: proxynode.SubscriptionMatchDomainSuffix, Values: []string{"example.com"}, Action: proxynode.SubscriptionDirect},
			{ID: "sru_112345678901234567890123", Order: 1, Match: proxynode.SubscriptionMatchGeosite, Values: []string{"openai"}, Action: proxynode.SubscriptionReject},
			{ID: "sru_212345678901234567890123", Order: 2, Match: proxynode.SubscriptionMatchGeoIP, Values: []string{"CN"}, Action: proxynode.SubscriptionDirect},
			{ID: "sru_312345678901234567890123", Order: 3, Match: proxynode.SubscriptionMatchDomainRegex, Values: []string{"^api\\.example\\.com$"}, Action: proxynode.SubscriptionReject},
			{ID: "sru_412345678901234567890123", Order: 4, Match: proxynode.SubscriptionMatchNetwork, Values: []string{"tcp", "udp"}, Action: proxynode.SubscriptionProxy},
		},
	}
	clash, _, err := Render(FormatClash, profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`password: "server-key:user-key"`, `server: "v6.edge.example"`, `"DOMAIN-SUFFIX,example.com,DIRECT"`, `"GEOSITE,openai,REJECT"`, "geodata-mode: true", "MetaCubeX/meta-rules-dat@release/geoip.dat"} {
		if !strings.Contains(string(clash), want) {
			t.Fatalf("Clash profile missing %q:\n%s", want, clash)
		}
	}
	if !strings.Contains(string(clash), "      - DIRECT\n      - REJECT\n") {
		t.Fatalf("Clash PROXY group does not offer DIRECT and REJECT in order:\n%s", clash)
	}
	surge, _, err := Render(FormatSurge, profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[Proxy Group]", "PROXY = select", "v6.edge.example", "DOMAIN-SUFFIX,example.com,DIRECT", "DOMAIN-SET,https://master.example/subscription-rule-sets/geosite/openai,REJECT,update-interval=86400", "RULE-SET,https://master.example/subscription-rule-sets/geoip/cn,DIRECT,update-interval=86400"} {
		if !strings.Contains(string(surge), want) {
			t.Fatalf("Surge profile missing %q:\n%s", want, surge)
		}
	}
	if !strings.Contains(string(surge), "PROXY = select, Cinema, Stage, DIRECT, REJECT") {
		t.Fatalf("Surge PROXY group does not offer DIRECT and REJECT after its Nodes:\n%s", surge)
	}
	if strings.Contains(string(surge), "URL-REGEX") || strings.Contains(string(surge), `^api\\.example`) {
		t.Fatalf("Surge profile exported incompatible domain regex:\n%s", surge)
	}
	for _, want := range []string{"PROTOCOL,TCP,PROXY", "PROTOCOL,UDP,PROXY"} {
		if !strings.Contains(string(surge), want) {
			t.Fatalf("Surge profile missing uppercase network rule %q:\n%s", want, surge)
		}
	}
	singBox, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(singBox, &decoded); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(singBox), `"tag": "PROXY"`) ||
		!strings.Contains(string(singBox), `"server": "v6.edge.example"`) ||
		!strings.Contains(string(singBox), `"type": "mixed"`) ||
		!strings.Contains(string(singBox), `"type": "tun"`) ||
		!strings.Contains(string(singBox), `"auto_route": true`) ||
		!strings.Contains(string(singBox), `"type": "local"`) ||
		!strings.Contains(string(singBox), `"tag": "rule-set-http"`) ||
		!strings.Contains(string(singBox), `"default_http_client": "rule-set-http"`) ||
		!strings.Contains(string(singBox), `"default_domain_resolver": "local-dns"`) ||
		!strings.Contains(string(singBox), `"tag": "proxy-dns"`) ||
		!strings.Contains(string(singBox), `"detour": "PROXY"`) ||
		!strings.Contains(string(singBox), `"action": "hijack-dns"`) ||
		!strings.Contains(string(singBox), `"external_controller": "127.0.0.1:9090"`) ||
		!strings.Contains(string(singBox), `"cache_file"`) ||
		!strings.Contains(string(singBox), `"action": "sniff"`) ||
		!strings.Contains(string(singBox), `"action": "resolve"`) ||
		!strings.Contains(string(singBox), `"url": "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-openai.srs"`) ||
		!strings.Contains(string(singBox), `"url": "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs"`) {
		t.Fatalf("sing-box profile is incomplete:\n%s", singBox)
	}
	if strings.Contains(string(singBox), `"download_detour"`) {
		t.Fatalf("sing-box profile exported the deprecated rule-set download_detour field:\n%s", singBox)
	}
	if !singBoxSelectorHasMembers(decoded, "PROXY", []string{"Cinema", "Stage", "DIRECT", "REJECT"}) {
		t.Fatalf("sing-box PROXY selector does not offer DIRECT and REJECT after its Nodes:\n%s", singBox)
	}
}

func TestSingBoxDNSFollowsDomainRoutingWithoutLocalResolutionLeak(t *testing.T) {
	profile := Profile{
		Default: proxynode.SubscriptionProxy,
		Nodes:   []Node{{Name: "Cinema", Protocol: proxynode.ProtocolAnyTLS, Server: "203.0.113.8", Port: 443, Password: "secret", ServerName: "proxy.example.com"}},
		Rules: []proxynode.SubscriptionRule{
			{Match: proxynode.SubscriptionMatchGeosite, Values: []string{"geolocation-cn"}, Action: proxynode.SubscriptionDirect},
			{Match: proxynode.SubscriptionMatchDomainSuffix, Values: []string{"internal.example"}, Action: proxynode.SubscriptionDirect},
			{Match: proxynode.SubscriptionMatchDomain, Values: []string{"blocked.example"}, Action: proxynode.SubscriptionReject},
			{Match: proxynode.SubscriptionMatchGeosite, Values: []string{"geolocation-!cn"}, Action: proxynode.SubscriptionProxy},
		},
	}
	content, err := renderSingBox(profile)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(content, &root); err != nil {
		t.Fatal(err)
	}
	dns, ok := root["dns"].(map[string]any)
	if !ok || dns["final"] != "proxy-dns" {
		t.Fatalf("sing-box DNS final = %#v, want proxy-dns:\n%s", dns["final"], content)
	}
	servers, ok := dns["servers"].([]any)
	if !ok || len(servers) != 2 {
		t.Fatalf("sing-box DNS servers = %#v, want local and proxied DoH", dns["servers"])
	}
	rules, ok := dns["rules"].([]any)
	if !ok || len(rules) != 3 {
		t.Fatalf("sing-box DNS rules = %#v, want two DIRECT and one PROXY domain rule", dns["rules"])
	}
	if !strings.Contains(string(content), `"server": "local-dns"`) ||
		!strings.Contains(string(content), `"server": "proxy-dns"`) ||
		dnsRulesContainValue(rules, "blocked.example") {
		t.Fatalf("sing-box DNS rules do not preserve route intent:\n%s", content)
	}
	route, ok := root["route"].(map[string]any)
	if !ok || !routeHasAction(route, "hijack-dns") {
		t.Fatalf("sing-box route does not hijack TUN DNS:\n%s", content)
	}
}

func TestSingBoxDNSFallsBackToLocalWithoutProxyNodes(t *testing.T) {
	content, err := renderSingBox(Profile{Default: proxynode.SubscriptionProxy})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(content), `"tag": "proxy-dns"`) ||
		!strings.Contains(string(content), `"final": "local-dns"`) {
		t.Fatalf("node-less sing-box profile must retain usable local DNS:\n%s", content)
	}
}

func routeHasAction(route map[string]any, action string) bool {
	rules, _ := route["rules"].([]any)
	for _, raw := range rules {
		rule, _ := raw.(map[string]any)
		if rule["action"] == action {
			return true
		}
	}
	return false
}

func dnsRulesContainValue(rules []any, value string) bool {
	for _, raw := range rules {
		rule, _ := raw.(map[string]any)
		for _, field := range []string{"domain", "domain_suffix", "domain_keyword", "domain_regex"} {
			values, _ := rule[field].([]any)
			for _, candidate := range values {
				if candidate == value {
					return true
				}
			}
		}
	}
	return false
}

func TestNoResolveIsExportedWithoutSingBoxResolveAction(t *testing.T) {
	profile := Profile{
		Default: proxynode.SubscriptionDirect, RuleSetBaseURL: "https://master.example/subscription-rule-sets",
		Rules: []proxynode.SubscriptionRule{
			{ID: "sru_012345678901234567890123", Order: 0, Match: proxynode.SubscriptionMatchIPCIDR, Values: []string{"203.0.113.0/24"}, NoResolve: true, Action: proxynode.SubscriptionDirect},
			{ID: "sru_112345678901234567890123", Order: 1, Match: proxynode.SubscriptionMatchGeoIP, Values: []string{"CN"}, NoResolve: true, Action: proxynode.SubscriptionDirect},
		},
	}
	clash, _, err := Render(FormatClash, profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"IP-CIDR,203.0.113.0/24,DIRECT,no-resolve", "GEOIP,CN,DIRECT,no-resolve"} {
		if !strings.Contains(string(clash), want) {
			t.Fatalf("Clash profile missing %q:\n%s", want, clash)
		}
	}
	surge, _, err := Render(FormatSurge, profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"IP-CIDR,203.0.113.0/24,DIRECT,no-resolve", "geoip/cn?no-resolve=1"} {
		if !strings.Contains(string(surge), want) {
			t.Fatalf("Surge profile missing %q:\n%s", want, surge)
		}
	}
	singBox, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(singBox), `"action": "resolve"`) {
		t.Fatalf("sing-box profile resolved a no-resolve rule:\n%s", singBox)
	}
}

func singBoxSelectorHasMembers(root map[string]any, tag string, want []string) bool {
	outbounds, ok := root["outbounds"].([]any)
	if !ok {
		return false
	}
	for _, raw := range outbounds {
		outbound, ok := raw.(map[string]any)
		if !ok || outbound["type"] != "selector" || outbound["tag"] != tag {
			continue
		}
		members, ok := outbound["outbounds"].([]any)
		if !ok || len(members) != len(want) {
			return false
		}
		for index := range want {
			if members[index] != want[index] {
				return false
			}
		}
		return true
	}
	return false
}

func TestEmptyProxyGroupUsesDirect(t *testing.T) {
	for _, format := range []Format{FormatClash, FormatSurge, FormatSingBox} {
		content, _, err := Render(format, Profile{Default: proxynode.SubscriptionProxy})
		if err != nil {
			t.Fatal(err)
		}
		if format == FormatClash && !strings.Contains(string(content), "proxies: []") {
			t.Fatalf("empty Clash profile has an invalid proxy list:\n%s", content)
		}
		if format == FormatClash && !strings.Contains(string(content), "      - DIRECT\n      - REJECT\n") {
			t.Fatalf("empty Clash PROXY group does not offer DIRECT then REJECT:\n%s", content)
		}
		if format == FormatSurge && !strings.Contains(string(content), "PROXY = select, DIRECT, REJECT") {
			t.Fatalf("empty Surge PROXY group does not offer DIRECT then REJECT:\n%s", content)
		}
		if format == FormatSingBox {
			var decoded map[string]any
			if err := json.Unmarshal(content, &decoded); err != nil {
				t.Fatal(err)
			}
			if !singBoxSelectorHasMembers(decoded, "PROXY", []string{"DIRECT", "REJECT"}) {
				t.Fatalf("empty sing-box PROXY selector does not offer DIRECT then REJECT:\n%s", content)
			}
		}
	}
}

func TestPrivateLANRuleExportsAcrossFormatsAndOmitsTunStack(t *testing.T) {
	profile := Profile{
		Name:    "alice",
		Default: proxynode.SubscriptionProxy,
		Nodes: []Node{
			{Name: "Tokyo", Protocol: proxynode.ProtocolAnyTLS, Server: "203.0.113.8", Port: 443, Password: "secret", ServerName: "proxy.example"},
		},
		Rules: []proxynode.SubscriptionRule{
			{ID: "sru_012345678901234567890123", Order: 0, Match: proxynode.SubscriptionMatchIPPrivate, Values: []string{"private"}, NoResolve: true, Action: proxynode.SubscriptionDirect},
		},
	}
	clash, _, err := Render(FormatClash, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(clash), "IP-CIDR,192.168.0.0/16,DIRECT,no-resolve") ||
		!strings.Contains(string(clash), "IP-CIDR6,fe80::/10,DIRECT,no-resolve") {
		t.Fatalf("unexpected Clash private LAN export:\n%s", clash)
	}
	surge, _, err := Render(FormatSurge, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(surge), "IP-CIDR,10.0.0.0/8,DIRECT,no-resolve") ||
		!strings.Contains(string(surge), "IP-CIDR6,fc00::/7,DIRECT,no-resolve") {
		t.Fatalf("unexpected Surge private LAN export:\n%s", surge)
	}
	singBox, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(singBox), `"ip_is_private": true`) {
		t.Fatalf("sing-box missing ip_is_private rule:\n%s", singBox)
	}
	if strings.Contains(string(singBox), `"action": "resolve"`) {
		t.Fatalf("NoResolve ip_is_private rule unexpectedly emitted resolve action:\n%s", singBox)
	}
	if strings.Contains(string(singBox), `"stack"`) {
		t.Fatalf("sing-box TUN inbound should omit deprecated stack field:\n%s", singBox)
	}

	// Without NoResolve, sing-box inserts resolve before ip_is_private.
	profile.Rules[0].NoResolve = false
	singBoxResolve, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(singBoxResolve), `"action": "resolve"`) {
		t.Fatalf("resolving ip_is_private rule did not emit resolve action:\n%s", singBoxResolve)
	}
}

func TestRenderShadowsocksEntranceSMUX(t *testing.T) {
	profile := Profile{
		Name:    "alice",
		Default: proxynode.SubscriptionProxy,
		Nodes: []Node{{
			Name:       "Norway-SS",
			Protocol:   proxynode.ProtocolShadowsocks,
			Server:     "203.0.113.8",
			Port:       20048,
			Method:     "2022-blake3-aes-256-gcm",
			ServerKey:  "server-key",
			Password:   "user-key",
			MuxEnabled: true,
		}},
	}
	clash, _, err := Render(FormatClash, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(clash), "    smux:\n      enabled: true\n      protocol: smux\n      only-tcp: true\n") {
		t.Fatalf("Clash export missing smux block:\n%s", clash)
	}
	singBox, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(singBox), `"protocol": "smux"`) || !strings.Contains(string(singBox), `"max_connections": 4`) {
		t.Fatalf("sing-box export missing multiplex block:\n%s", singBox)
	}
	surge, _, err := Render(FormatSurge, profile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(surge), "smux") {
		t.Fatalf("Surge export should not emit unsupported smux:\n%s", surge)
	}
}

func TestRenderSniffProtocolRulesAcrossFormats(t *testing.T) {
	profile := Profile{
		Name:           "alice",
		Default:        proxynode.SubscriptionProxy,
		RuleSetBaseURL: "https://master.example/subscription-rule-sets",
		Nodes: []Node{{
			Name:      "JP-Edge",
			Protocol:  proxynode.ProtocolAnyTLS,
			Server:    "203.0.113.8",
			Port:      443,
			Password:  "user-secret",
			ServerName: "edge.example",
		}},
		Rules: []proxynode.SubscriptionRule{
			{ID: "sru_012345678901234567890123", Order: 0, Match: proxynode.SubscriptionMatchProtocol, Values: []string{"quic"}, Action: proxynode.SubscriptionReject},
			{ID: "sru_112345678901234567890123", Order: 1, Match: proxynode.SubscriptionMatchProtocol, Values: []string{"bittorrent"}, Action: proxynode.SubscriptionDirect},
		},
	}

	clash, _, err := Render(FormatClash, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(clash), "AND,((NETWORK,UDP),(DST-PORT,443)),REJECT") {
		t.Fatalf("Clash export missing QUIC compatibility rule:\n%s", clash)
	}
	if strings.Contains(strings.ToLower(string(clash)), "bittorrent") {
		t.Fatalf("Clash export should skip unsupported bittorrent sniff rule:\n%s", clash)
	}

	surge, _, err := Render(FormatSurge, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(surge), "AND,((PROTOCOL,UDP),(DEST-PORT,443)),REJECT") {
		t.Fatalf("Surge export missing QUIC compatibility rule:\n%s", surge)
	}
	if strings.Contains(strings.ToLower(string(surge)), "bittorrent") {
		t.Fatalf("Surge export should skip unsupported bittorrent sniff rule:\n%s", surge)
	}

	singBox, _, err := Render(FormatSingBox, profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(singBox), `"action": "sniff"`) ||
		!strings.Contains(string(singBox), `"quic"`) ||
		!strings.Contains(string(singBox), `"bittorrent"`) {
		t.Fatalf("sing-box export missing sniffed protocol rules:\n%s", singBox)
	}
}
