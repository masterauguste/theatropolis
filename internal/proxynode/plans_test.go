package proxynode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPlanLifecycleSharedQuotaMultipliersAndLiveSync(t *testing.T) {
	now := time.Date(2027, 5, 10, 12, 0, 0, 0, billingLocation)
	path := filepath.Join(t.TempDir(), "proxy-node-state.json")
	store, err := Open(path, testBuild())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.now = func() time.Time { return now }

	alice, err := store.CreateUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	nodeA, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "BER", RootAgent: "edge-a", Entrance: testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeB, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "HKG", RootAgent: "edge-b", Entrance: testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeC, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "TYO", RootAgent: "edge-c", Entrance: testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTopologyApplied(store.Snapshot().Revision, []string{"edge-a", "edge-b", "edge-c"}); err != nil {
		t.Fatal(err)
	}

	// Plan A: 1000 bytes shared monthly quota; BER = 0.5x, HKG = 2.0x.
	planA, err := store.CreatePlan(CreatePlanInput{
		Name:              "Standard",
		MonthlyQuotaBytes: 1000,
		Nodes: []PlanNodeInput{
			{ProxyNodeID: nodeA.ID, TrafficMultiplierMilli: 500},
			{ProxyNodeID: nodeB.ID, TrafficMultiplierMilli: 2000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Plan B: 500 bytes shared monthly quota; BER = 0x (free!), TYO = 1.0x.
	planB, err := store.CreatePlan(CreatePlanInput{
		Name:              "Japan Plus",
		MonthlyQuotaBytes: 500,
		Nodes: []PlanNodeInput{
			{ProxyNodeID: nodeA.ID, TrafficMultiplierMilli: 0},
			{ProxyNodeID: nodeC.ID, TrafficMultiplierMilli: 1000},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	subA, err := store.AssignPlan(AssignPlanInput{
		UserID: alice.ID, PlanID: planA.ID, SubscriptionValue: 1, SubscriptionUnit: SubscriptionMonths,
	})
	if err != nil {
		t.Fatal(err)
	}
	subB, err := store.AssignPlan(AssignPlanInput{
		UserID: alice.ID, PlanID: planB.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Overlapping node BER must have 2 distinct memberships for alice (one per PlanSubscription).
	gotA, _ := store.ProxyNode(nodeA.ID)
	if len(gotA.Memberships) != 2 {
		t.Fatalf("BER memberships = %d, want 2", len(gotA.Memberships))
	}
	var memABer, memBBer, memAHkg Membership
	for _, m := range gotA.Memberships {
		if m.PlanSubscriptionID == subA.ID {
			memABer = m
		} else if m.PlanSubscriptionID == subB.ID {
			memBBer = m
		}
	}
	gotB, _ := store.ProxyNode(nodeB.ID)
	memAHkg = gotB.Memberships[0]
	if memABer.Credential.Secret == memBBer.Credential.Secret {
		t.Fatal("overlapping plan memberships shared the same credential")
	}

	// Report 600 raw bytes on BER (0.5x -> 300 billed) for Plan A.
	inboundPathA := "/" + entranceInboundTag(gotA)
	changed, err := store.ApplyTrafficDeltaReport("edge-a", now, []UserTraffic{{
		InboundPath: inboundPathA, Username: AuthenticatedUserLabel(memABer.ID), UplinkBytes: 200, DownlinkBytes: 400,
	}})
	if err != nil || changed {
		t.Fatalf("BER 0.5x delta: changed=%v err=%v", changed, err)
	}
	subAState, _ := store.PlanSubscription(subA.ID)
	if subAState.UsedBytes != 300 {
		t.Fatalf("Plan A UsedBytes = %d, want 300", subAState.UsedBytes)
	}

	// Report 10000 raw bytes on BER (0x -> 0 billed) for Plan B.
	changed, err = store.ApplyTrafficDeltaReport("edge-a", now, []UserTraffic{{
		InboundPath: inboundPathA, Username: AuthenticatedUserLabel(memBBer.ID), UplinkBytes: 5000, DownlinkBytes: 5000,
	}})
	if err != nil || changed {
		t.Fatalf("BER 0x delta: changed=%v err=%v", changed, err)
	}
	subBState, _ := store.PlanSubscription(subB.ID)
	if subBState.UsedBytes != 0 {
		t.Fatalf("Plan B UsedBytes = %d, want 0", subBState.UsedBytes)
	}

	// Report 350 raw bytes on HKG (2.0x -> 700 billed) for Plan A -> total 1000 >= 1000 -> quota reached across BOTH BER & HKG!
	inboundPathB := "/" + entranceInboundTag(gotB)
	changed, err = store.ApplyTrafficDeltaReport("edge-b", now, []UserTraffic{{
		InboundPath: inboundPathB, Username: AuthenticatedUserLabel(memAHkg.ID), UplinkBytes: 150, DownlinkBytes: 200,
	}})
	if err != nil || !changed {
		t.Fatalf("HKG 2x quota trigger: changed=%v err=%v", changed, err)
	}
	subAState, _ = store.PlanSubscription(subA.ID)
	if subAState.UsedBytes != 1000 || subAState.DisabledReason != MembershipQuotaReached {
		t.Fatalf("Plan A after quota = %+v", subAState)
	}
	gotA, _ = store.ProxyNode(nodeA.ID)
	for _, m := range gotA.Memberships {
		if m.PlanSubscriptionID == subA.ID && m.DisabledReason != MembershipQuotaReached {
			t.Fatalf("Plan A membership on BER was not disabled: %+v", m)
		}
		if m.PlanSubscriptionID == subB.ID && m.DisabledReason != MembershipEnabled {
			t.Fatalf("Plan B membership on BER was wrongly affected: %+v", m)
		}
	}

	// Live UpdatePlan: raise Plan A quota to 2000, add TYO, remove HKG -> re-enables Plan A and reconciles nodes!
	if _, err := store.UpdatePlan(planA.ID, UpdatePlanInput{
		Name:              "Standard Pro",
		MonthlyQuotaBytes: 2000,
		Nodes: []PlanNodeInput{
			{ProxyNodeID: nodeA.ID, TrafficMultiplierMilli: 1000},
			{ProxyNodeID: nodeC.ID, TrafficMultiplierMilli: 1500},
		},
	}); err != nil {
		t.Fatal(err)
	}
	subAState, _ = store.PlanSubscription(subA.ID)
	if subAState.DisabledReason != MembershipEnabled {
		t.Fatalf("raising Plan quota did not re-enable subscription: %+v", subAState)
	}
	gotB, _ = store.ProxyNode(nodeB.ID)
	if len(gotB.Memberships) != 0 {
		t.Fatalf("HKG still has %d memberships after removal from Plan A", len(gotB.Memberships))
	}
	gotC, _ := store.ProxyNode(nodeC.ID)
	if len(gotC.Memberships) != 2 {
		t.Fatalf("TYO has %d memberships, want 2 (Plan A + Plan B)", len(gotC.Memberships))
	}

	// Reopen from disk + SQLite and verify persistence.
	if err := store.MarkReady(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, testBuild())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	reSubA, ok := reopened.PlanSubscription(subA.ID)
	if !ok || reSubA.UsedBytes != 1000 || reSubA.DisabledReason != MembershipEnabled {
		t.Fatalf("reopened Plan A subscription = %+v (ok=%v)", reSubA, ok)
	}

	// Monthly reset clears Plan A UsedBytes.
	reopened.now = func() time.Time { return now.AddDate(0, 1, 2) }
	if _, err := reopened.AdvanceBilling(reopened.now()); err != nil {
		t.Fatal(err)
	}
	// Plan A also expired after 1 month + 2 days!
	if _, stillExists := reopened.PlanSubscription(subA.ID); stillExists {
		t.Fatal("expired Plan A subscription was not removed")
	}
	if _, stillExists := reopened.PlanSubscription(subB.ID); !stillExists {
		t.Fatal("non-expiring Plan B subscription was wrongly removed")
	}
}

func TestMigrateSchemaV22ClearsOrdinaryMembershipsKeepsUsersAndAdmin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy-node-state.json")
	store, err := Open(path, testBuild())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetAdministratorProxyAccess(true); err != nil {
		t.Fatal(err)
	}
	alice, err := store.CreateUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	node, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "BER", RootAgent: "edge-a", Entrance: testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddMembershipWithPlan(node.ID, alice.ID, MembershipPlan{MonthlyQuotaBytes: 1024}); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	// Rewrite persisted envelope back to schema v22 to simulate an existing deployment.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	env.SchemaVersion = 22
	rewritten, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(rewritten, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}

	migrated, err := Open(path, testBuild())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = migrated.Close() })
	if _, exists := migrated.User(alice.ID); !exists {
		t.Fatal("end user alice was lost during v22->v23 migration")
	}
	migratedNode, _ := migrated.ProxyNode(node.ID)
	if len(migratedNode.Memberships) != 1 || migratedNode.Memberships[0].UserID != SystemAdministratorUserID {
		t.Fatalf("expected only System Administrator membership after v22->v23 cutover, got %+v", migratedNode.Memberships)
	}
}

func TestParseAndFormatTrafficMultiplier(t *testing.T) {
	cases := []struct {
		in   string
		want uint32
		fmt  string
	}{
		{"0", 0, "0×"},
		{"0.5", 500, "0.5×"},
		{"1", 1000, "1×"},
		{"1.25", 1250, "1.25×"},
		{"2.5x", 2500, "2.5×"},
		{"100", 100000, "100×"},
	}
	for _, tc := range cases {
		got, err := ParseTrafficMultiplier(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("ParseTrafficMultiplier(%q) = %d, %v; want %d", tc.in, got, err, tc.want)
		}
		if f := FormatTrafficMultiplier(got); f != tc.fmt {
			t.Fatalf("FormatTrafficMultiplier(%d) = %q, want %q", got, f, tc.fmt)
		}
	}
	for _, bad := range []string{"-1", "100.1", "1.123", "abc"} {
		if _, err := ParseTrafficMultiplier(bad); err == nil {
			t.Fatalf("ParseTrafficMultiplier(%q) succeeded, want error", bad)
		}
	}
}

func TestCompileTopologyAndCompileAppliedUsersWithPlanSubscriptions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy-node-state.json")
	store, err := Open(path, testBuild())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	alice, err := store.CreateUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	nodeA, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "Applied-A", RootAgent: "edge-a", Entrance: testTLSEndpoint(ProtocolAnyTLS, 443),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkTopologyApplied(store.Snapshot().Revision, []string{"edge-a"}); err != nil {
		t.Fatal(err)
	}
	// Add a second Proxy Node that is still a draft (not yet applied).
	nodeB, err := store.CreateProxyNode(CreateProxyNodeInput{
		Name: "Draft-B", RootAgent: "edge-b", Entrance: testTLSEndpoint(ProtocolAnyTLS, 8443),
	})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := store.CreatePlan(CreatePlanInput{
		Name:              "MultiNode",
		MonthlyQuotaBytes: 100_000_000_000,
		Nodes: []PlanNodeInput{
			{ProxyNodeID: nodeA.ID, TrafficMultiplierMilli: 1000},
			{ProxyNodeID: nodeB.ID, TrafficMultiplierMilli: 500},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AssignPlan(AssignPlanInput{UserID: alice.ID, PlanID: plan.ID}); err != nil {
		t.Fatal(err)
	}

	resolver := testAddressResolver{"edge-a": "203.0.113.10", "edge-b": "203.0.113.11"}
	state := store.Snapshot()
	if _, err := CompileTopology(state, resolver); err != nil {
		t.Fatalf("CompileTopology() failed with active PlanSubscription: %v", err)
	}
	appliedUsers, err := CompileAppliedUsers(state, resolver)
	if err != nil {
		t.Fatalf("CompileAppliedUsers() failed with active PlanSubscription + draft node: %v", err)
	}
	if _, ok := appliedUsers.Configs["edge-a"]; !ok {
		t.Fatal("CompileAppliedUsers() missing applied Agent edge-a")
	}
	if _, leaked := appliedUsers.Configs["edge-b"]; leaked {
		t.Fatal("CompileAppliedUsers() leaked draft Agent edge-b")
	}
}

func entranceInboundTag(node ProxyNode) string {
	for _, hop := range node.Hops {
		if hop.ID == node.Entrance.HopID {
			key, _, _ := listenerKeys(hop.AgentID, node.Entrance.Endpoint)
			return "tp-in-" + shortDigest(key)
		}
	}
	return ""
}
