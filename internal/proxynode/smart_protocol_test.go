package proxynode

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masterauguste/theatropolis/internal/singbox"
)

func openSmartTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(filepath.Join(t.TempDir(), "proxy-node-state.json"), testBuild())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func testSmartEndpoint(port int) Endpoint {
	return Endpoint{
		Protocol:   ProtocolSmart,
		Listen:     "::",
		ListenPort: port,
		Family:     "auto",
		Method:     "2022-blake3-aes-128-gcm",
		TLS: TLSConfig{
			Mode:       TLSModeSelfSigned,
			ServerName: "smart-relay.example",
		},
	}
}

func TestSmartProtocolRejectedOnEntrance(t *testing.T) {
	store := openSmartTestStore(t)
	_, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name:      "BadSmartEntrance",
		RootAgent: "edge-a",
		Entrance:  testSmartEndpoint(8443),
	})
	if err == nil || !strings.Contains(err.Error(), "Hop Links") {
		t.Fatalf("CreateProxyNode(ProtocolSmart) err = %v, want Hop Links restriction error", err)
	}
}

func TestSmartProtocolCompileRoutingPriorityAndDynamicMinIdle(t *testing.T) {
	store := openSmartTestStore(t)
	node, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name:      "SmartRelay",
		RootAgent: "edge-a",
		Entrance:  testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Branch 1: geosite rule -> Smart Link -> edge-b
	linkAI, hopB, _, err := store.AddBranch(node.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{
			ParentHopID: node.Entrance.HopID,
			ChildAgent:  "edge-b",
			Endpoint:    testSmartEndpoint(8443),
		},
		Match:  MatchGeosite,
		Values: []string{"category-ai-!cn"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Branch 2: local BLOCK rule between Smart branches (must stay strictly ordered!)
	if _, err := store.AddBlockBranch(node.ID, AddBlockBranchInput{
		ParentHopID: node.Entrance.HopID,
		Match:       MatchDomainSuffix,
		Values:      []string{"blocked.example"},
	}); err != nil {
		t.Fatal(err)
	}

	// Branch 3: UDP-only rule -> Smart Link -> edge-c (should route ONLY to UDP outbound)
	linkUDPOnly, _, _, err := store.AddBranch(node.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{
			ParentHopID: node.Entrance.HopID,
			ChildAgent:  "edge-c",
			Endpoint:    testSmartEndpoint(9443),
		},
		Match:  MatchNetwork,
		Values: []string{"udp"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Branch 4: Fallback ALL -> Smart Link -> edge-d (plus a downstream BLOCK on hopB)
	linkFallback, _, _, err := store.AddBranch(node.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{
			ParentHopID: node.Entrance.HopID,
			ChildAgent:  "edge-d",
			Endpoint:    testSmartEndpoint(10443),
		},
		Match: MatchNone,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddBlockBranch(node.ID, AddBlockBranchInput{
		ParentHopID: hopB.ID,
		Match:       MatchDomain,
		Values:      []string{"inner-block.example"},
	}); err != nil {
		t.Fatal(err)
	}

	// Add 3 active end users via a Plan (plus default system admin if enabled).
	plan, err := store.CreatePlan(CreatePlanInput{
		Name: "Pro",
		Nodes: []PlanNodeInput{
			{ProxyNodeID: node.ID, TrafficMultiplierMilli: DefaultTrafficMultiplierMilli},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alice", "bob", "carol"} {
		u, err := store.CreateUser(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.AssignPlan(AssignPlanInput{UserID: u.ID, PlanID: plan.ID}); err != nil {
			t.Fatal(err)
		}
	}

	// Count actual enabled memberships on the entrance (may include system admin if enabled).
	activeUsers := 0
	for _, n := range store.Snapshot().ProxyNodes {
		if n.ID != node.ID {
			continue
		}
		for _, m := range n.Memberships {
			if m.DisabledReason == MembershipEnabled {
				activeUsers++
			}
		}
	}
	if activeUsers < 3 {
		t.Fatalf("activeUsers = %d, want >= 3", activeUsers)
	}
	wantInitialMinIdle := activeUsers * 10

	resolver := testResolver{
		"edge-a": "192.0.2.10",
		"edge-b": "192.0.2.11",
		"edge-c": "192.0.2.12",
		"edge-d": "192.0.2.13",
	}

	// 1. CompileTopology stays independent of live memberships (floor = 10).
	topoOnly, err := CompileTopology(store.Snapshot(), resolver)
	if err != nil {
		t.Fatalf("CompileTopology: %v", err)
	}
	assertSmartOutboundSettings(t, topoOnly.Configs["edge-a"], linkAI.ID, 10)

	// 2. compileTopologyDeployment scales min_idle_session = activeUsers * 10.
	deployed, err := compileTopologyDeployment(store.Snapshot(), resolver)
	if err != nil {
		t.Fatalf("compileTopologyDeployment: %v", err)
	}
	for agentID, cfg := range deployed.Configs {
		if err := singbox.ValidateManagedConfig(cfg); err != nil {
			t.Fatalf("ValidateManagedConfig(%s): %v\n%s", agentID, err, cfg)
		}
	}
	assertSmartOutboundSettings(t, deployed.Configs["edge-a"], linkAI.ID, wantInitialMinIdle)
	assertSmartOutboundSettings(t, deployed.Configs["edge-a"], linkFallback.ID, wantInitialMinIdle)

	// Verify exact rule ordering on edge-a:
	//   geosite -> linkAI-udp, linkAI-tcp
	//   blocked.example -> reject
	//   udp -> linkUDPOnly-udp (ONLY UDP, no tcp rule)
	//   fallback -> linkFallback-udp, linkFallback-tcp
	var parentDoc struct {
		Route struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(deployed.Configs["edge-a"], &parentDoc); err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, r := range parentDoc.Route.Rules {
		if a, _ := r["action"].(string); a == "sniff" || a == "resolve" {
			continue
		}
		if a, _ := r["action"].(string); a == "reject" {
			actions = append(actions, "reject")
			continue
		}
		out, _ := r["outbound"].(string)
		actions = append(actions, out)
	}
	wantOrder := []string{
		linkUDPOutboundTag(linkAI.ID),
		linkOutboundTag(linkAI.ID),
		"reject",
		linkUDPOutboundTag(linkUDPOnly.ID),
		linkUDPOutboundTag(linkFallback.ID),
		linkOutboundTag(linkFallback.ID),
		"tp-direct",
	}
	if strings.Join(actions, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("edge-a route order = %v, want %v", actions, wantOrder)
	}

	// Verify child edge-b renders BOTH AnyTLS (TCP) and Shadowsocks (UDP-only) on port 8443,
	// and downstream rules match both inbound tags.
	var childDoc struct {
		Inbounds []map[string]any `json:"inbounds"`
		Route    struct {
			Rules []map[string]any `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(deployed.Configs["edge-b"], &childDoc); err != nil {
		t.Fatal(err)
	}
	if len(childDoc.Inbounds) != 2 {
		t.Fatalf("edge-b inbounds count = %d, want 2: %s", len(childDoc.Inbounds), deployed.Configs["edge-b"])
	}
	tcpTag, udpTag := "", ""
	for _, inb := range childDoc.Inbounds {
		switch inb["type"] {
		case "anytls":
			tcpTag, _ = inb["tag"].(string)
			if inb["tcp_keep_alive"] != "30s" || inb["tcp_keep_alive_interval"] != "15s" {
				t.Fatalf("Smart AnyTLS inbound missing tcp_keep_alive: %v", inb)
			}
		case "shadowsocks":
			udpTag, _ = inb["tag"].(string)
			if inb["network"] != "udp" {
				t.Fatalf("Smart SS2022 inbound network = %v, want udp", inb["network"])
			}
		default:
			t.Fatalf("unexpected child inbound type: %v", inb["type"])
		}
		if int(inb["listen_port"].(float64)) != 8443 {
			t.Fatalf("Smart child inbound port = %v, want 8443", inb["listen_port"])
		}
	}
	if tcpTag == "" || udpTag != tcpTag+"-udp" {
		t.Fatalf("Smart child inbound tags = (%q, %q), want (tp-in-..., <tcp>-udp)", tcpTag, udpTag)
	}
	matchedBothInbounds := false
	for _, r := range childDoc.Route.Rules {
		if r["action"] == "reject" {
			inbs, _ := r["inbound"].([]any)
			if len(inbs) == 2 && inbs[0] == tcpTag && inbs[1] == udpTag {
				matchedBothInbounds = true
			}
		}
	}
	if !matchedBothInbounds {
		t.Fatalf("child hop downstream rule did not match both Smart inbounds (%s, %s): %s", tcpTag, udpTag, deployed.Configs["edge-b"])
	}

	// 3. Commit topology applied and add another user: CompileAppliedUsers MUST keep
	//    the exact same TopologySHA256 so zero-downtime user sync succeeds without
	//    mismatch, while the next topology deployment scales up by +10.
	if err := store.MarkTopologyApplied(store.Snapshot().Revision, []string{"edge-a", "edge-b", "edge-c", "edge-d"}); err != nil {
		t.Fatal(err)
	}
	deployedVariant, err := singbox.BuildManagedUserAuthorityVariant(deployed.Configs["edge-a"])
	if err != nil {
		t.Fatal(err)
	}
	u4, err := store.CreateUser("erin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AssignPlan(AssignPlanInput{UserID: u4.ID, PlanID: plan.ID}); err != nil {
		t.Fatal(err)
	}
	appliedUsers, err := CompileAppliedUsers(store.Snapshot(), resolver)
	if err != nil {
		t.Fatalf("CompileAppliedUsers: %v", err)
	}
	appliedVariant, err := singbox.BuildManagedUserAuthorityVariant(appliedUsers.Configs["edge-a"])
	if err != nil {
		t.Fatal(err)
	}
	if appliedVariant.TopologySHA256 != deployedVariant.TopologySHA256 {
		t.Fatalf("CompileAppliedUsers changed TopologySHA256 after adding user (broke zero-downtime user sync)")
	}
	nextDeployed, err := compileTopologyDeployment(store.Snapshot(), resolver)
	if err != nil {
		t.Fatal(err)
	}
	assertSmartOutboundSettings(t, nextDeployed.Configs["edge-a"], linkAI.ID, wantInitialMinIdle+10)

	// Optional real sing-box check when binary path is provided.
	if bin := strings.TrimSpace(os.Getenv("THEATROPOLIS_TEST_SMART_SING_BOX")); bin != "" {
		dir := t.TempDir()
		certPath := filepath.Join(dir, "cert.pem")
		keyPath := filepath.Join(dir, "key.pem")
		if out, err := exec.Command("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1",
			"-nodes", "-keyout", keyPath, "-out", certPath, "-days", "1", "-subj", "/CN=localhost").CombinedOutput(); err != nil {
			t.Fatalf("generate cert: %v: %s", err, out)
		}
		for _, agentID := range []string{"edge-a", "edge-b"} {
			var doc map[string]any
			if err := json.Unmarshal(deployed.Configs[agentID], &doc); err != nil {
				t.Fatal(err)
			}
			for _, inbRaw := range doc["inbounds"].([]any) {
				inb := inbRaw.(map[string]any)
				if tlsObj, ok := inb["tls"].(map[string]any); ok {
					tlsObj["certificate_path"] = certPath
					tlsObj["key_path"] = keyPath
				}
			}
			encoded, err := json.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			cfgFile := filepath.Join(dir, agentID+".json")
			if err := os.WriteFile(cfgFile, encoded, 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(bin, "check", "-c", cfgFile).CombinedOutput(); err != nil {
				t.Fatalf("sing-box check failed for %s: %v\n%s\n%s", agentID, err, out, encoded)
			}
		}
	}
}

func TestSmartListenerClaimsTCPAndUDPAndCoalescesCompatibleRefs(t *testing.T) {
	store := openSmartTestStore(t)
	nodeA, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name:      "NodeA",
		RootAgent: "edge-a",
		Entrance:  testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.AddBranch(nodeA.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{ParentHopID: nodeA.Entrance.HopID, ChildAgent: "edge-b", Endpoint: testSmartEndpoint(8443)},
		Match:        MatchNone,
	}); err != nil {
		t.Fatal(err)
	}

	nodeB, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name:      "NodeB",
		RootAgent: "edge-c",
		Entrance:  testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Same compatible Smart listener on edge-b:8443 must coalesce cleanly.
	if _, _, _, err := store.AddBranch(nodeB.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{ParentHopID: nodeB.Entrance.HopID, ChildAgent: "edge-b", Endpoint: testSmartEndpoint(8443)},
		Match:        MatchNone,
	}); err != nil {
		t.Fatalf("expected compatible Smart link to coalesce, got error: %v", err)
	}

	// Conflicting Hysteria2 (UDP) on edge-b:8443 must be rejected!
	nodeC, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name:      "NodeC",
		RootAgent: "edge-d",
		Entrance:  testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.AddBranch(nodeC.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{ParentHopID: nodeC.Entrance.HopID, ChildAgent: "edge-b", Endpoint: testTLSEndpoint(ProtocolHysteria2, 8443)},
		Match:        MatchNone,
	}); err == nil {
		t.Fatal("expected UDP conflict between Hysteria2 and Smart on same port")
	}

	// Conflicting AnyTLS (TCP) on edge-b:8443 must also be rejected!
	if _, _, _, err := store.AddBranch(nodeC.ID, AddBranchInput{
		AddLinkInput: AddLinkInput{ParentHopID: nodeC.Entrance.HopID, ChildAgent: "edge-b", Endpoint: testTLSEndpoint(ProtocolAnyTLS, 8443)},
		Match:        MatchNone,
	}); err == nil {
		t.Fatal("expected TCP conflict between AnyTLS and Smart on same port")
	}
}

func assertSmartOutboundSettings(t *testing.T, config []byte, linkID string, wantMinIdle int) {
	t.Helper()
	var doc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal(config, &doc); err != nil {
		t.Fatal(err)
	}
	var tcpOut, udpOut map[string]any
	for _, out := range doc.Outbounds {
		switch out["tag"] {
		case linkOutboundTag(linkID):
			tcpOut = out
		case linkUDPOutboundTag(linkID):
			udpOut = out
		}
	}
	if tcpOut == nil || udpOut == nil {
		t.Fatalf("missing Smart outbounds for %s (tcp=%v, udp=%v)", linkID, tcpOut != nil, udpOut != nil)
	}
	if tcpOut["type"] != "anytls" {
		t.Fatalf("Smart TCP outbound type = %v, want anytls", tcpOut["type"])
	}
	if tcpOut["tcp_keep_alive"] != "30s" || tcpOut["tcp_keep_alive_interval"] != "15s" {
		t.Fatalf("Smart TCP outbound keepalive = (%v, %v), want (30s, 15s)", tcpOut["tcp_keep_alive"], tcpOut["tcp_keep_alive_interval"])
	}
	if tcpOut["idle_session_timeout"] != "5m" || tcpOut["idle_session_check_interval"] != "30s" {
		t.Fatalf("Smart TCP outbound idle settings = (%v, %v)", tcpOut["idle_session_timeout"], tcpOut["idle_session_check_interval"])
	}
	if got := int(tcpOut["min_idle_session"].(float64)); got != wantMinIdle {
		t.Fatalf("Smart TCP outbound min_idle_session = %d, want %d", got, wantMinIdle)
	}
	if _, hasNetwork := tcpOut["network"]; hasNetwork {
		t.Fatalf("Smart AnyTLS outbound must not emit unsupported network field")
	}
	if udpOut["type"] != "shadowsocks" || udpOut["network"] != "udp" || udpOut["method"] != "2022-blake3-aes-128-gcm" {
		t.Fatalf("Smart UDP outbound = %#v", udpOut)
	}
	if _, hasMux := udpOut["multiplex"]; hasMux {
		t.Fatalf("Smart UDP outbound must not enable multiplex")
	}
}
