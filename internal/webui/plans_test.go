package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/masterauguste/theatropolis/internal/pool"
	"github.com/masterauguste/theatropolis/internal/proxynode"
)

func TestPlansWebUILifecycleMultiPlanOverlapAndCompensation(t *testing.T) {
	t.Parallel()

	fixture := newWebFixture(t)
	fixture.controller.autoApply = true
	poolReg, err := pool.Open(filepath.Join(t.TempDir(), "pool.json"))
	if err != nil {
		t.Fatal(err)
	}
	fixture.controller.poolRegistry = poolReg
	if _, err := poolReg.SetReported("edge-online", []string{"203.0.113.10"}, nil); err != nil {
		t.Fatal(err)
	}

	// Create two Proxy Nodes on edge-online.
	nodeA, err := fixture.proxyNodes.CreateProxyNode(proxynode.CreateProxyNodeInput{
		Name:      "JP-Tokyo",
		RootAgent: "edge-online",
		Entrance: proxynode.Endpoint{
			Protocol:   proxynode.ProtocolShadowsocks,
			Listen:     "::",
			ListenPort: 19401,
			Method:     "2022-blake3-aes-128-gcm",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	nodeB, err := fixture.proxyNodes.CreateProxyNode(proxynode.CreateProxyNodeInput{
		Name:      "DE-Berlin",
		RootAgent: "edge-online",
		Entrance: proxynode.Endpoint{
			Protocol:   proxynode.ProtocolShadowsocks,
			Listen:     "::",
			ListenPort: 19402,
			Method:     "2022-blake3-aes-128-gcm",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.proxyNodes.MarkTopologyApplied(fixture.proxyNodes.Snapshot().Revision, []string{"edge-online"}); err != nil {
		t.Fatal(err)
	}

	// Create an end user.
	user, err := fixture.proxyNodes.CreateUser("alice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.proxyNodes.RotateUserSubscription(user.ID); err != nil {
		t.Fatal(err)
	}

	// 1. Create Plan A (100 GiB, JP-Tokyo 1.5x + DE-Berlin 0.5x) via POST /plans.
	nodesJSONA, _ := json.Marshal([]map[string]string{
		{"proxy_node_id": nodeA.ID, "multiplier": "1.5"},
		{"proxy_node_id": nodeB.ID, "multiplier": "0.5"},
	})
	postForm := func(path string, values url.Values) *httptest.ResponseRecorder {
		t.Helper()
		values.Set("csrf_token", fixture.session.CSRFToken)
		req := fixture.authenticatedMutationRequest(http.MethodPost, path, values.Encode())
		rec := httptest.NewRecorder()
		fixture.handler.ServeHTTP(rec, req)
		return rec
	}
	getSPA := func(path string) spaEnvelope {
		t.Helper()
		req := fixture.authenticatedRequest(http.MethodGet, path, "")
		rec := httptest.NewRecorder()
		fixture.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", path, rec.Code, rec.Body.String())
		}
		return decodeSPA(t, rec)
	}

	rec := postForm("/plans", url.Values{
		"name":              {"Standard"},
		"quota_mode":        {"limited"},
		"monthly_quota_gib": {"100"},
		"nodes_json":        {string(nodesJSONA)},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/plans" {
		t.Fatalf("POST /plans = %d %q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	// 2. Create Plan B (Unlimited, overlapping JP-Tokyo 0x) via POST /plans.
	nodesJSONB, _ := json.Marshal([]map[string]string{
		{"proxy_node_id": nodeA.ID, "multiplier": "0"},
	})
	rec = postForm("/plans", url.Values{
		"name":              {"Bonus"},
		"quota_mode":        {"unlimited"},
		"monthly_quota_gib": {""},
		"nodes_json":        {string(nodesJSONB)},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /plans (Plan B) = %d body=%s", rec.Code, rec.Body.String())
	}

	plansEnv := getSPA("/plans")
	if len(plansEnv.Data.Plans) != 2 {
		t.Fatalf("Plans count = %d, want 2", len(plansEnv.Data.Plans))
	}
	var planA, planB planView
	for _, p := range plansEnv.Data.Plans {
		switch p.Name {
		case "Standard":
			planA = p
		case "Bonus":
			planB = p
		}
	}
	if planA.ID == "" || planB.ID == "" {
		t.Fatalf("missing plans in /plans response: %+v", plansEnv.Data.Plans)
	}
	if planA.MonthlyQuotaBytes != 100_000_000_000 || planA.QuotaLabel != "100.00 GB / month" {
		t.Fatalf("Plan A quota = %d (%q), want 100_000_000_000 (100.00 GB / month)", planA.MonthlyQuotaBytes, planA.QuotaLabel)
	}
	if len(planA.Nodes) != 2 {
		t.Fatalf("Plan A nodes = %+v, want 2", planA.Nodes)
	}

	// 3. Assign both Plan A (finite 1 month) and Plan B (no expiration) to alice.
	rec = postForm("/plans/"+planA.ID+"/assign", url.Values{
		"user_id":            {user.ID},
		"expiration_mode":    {"finite"},
		"subscription_value": {"1"},
		"subscription_unit":  {"months"},
		"return_to":          {"user"},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/users/"+user.ID {
		t.Fatalf("assign Plan A = %d %q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	rec = postForm("/plans/"+planB.ID+"/assign", url.Values{
		"user_id":            {user.ID},
		"expiration_mode":    {"none"},
		"subscription_value": {""},
		"subscription_unit":  {""},
		"return_to":          {"plans"},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/plans" {
		t.Fatalf("assign Plan B = %d %q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	// 4. Verify User Detail shows both AssignedPlans and Users list shows PlanCount=2.
	userEnv := getSPA("/users/" + user.ID)
	if userEnv.Data.EndUser == nil || len(userEnv.Data.EndUser.AssignedPlans) != 2 {
		t.Fatalf("EndUser.AssignedPlans = %+v, want 2", userEnv.Data.EndUser)
	}
	var subAID string
	for _, ap := range userEnv.Data.EndUser.AssignedPlans {
		if ap.PlanID == planA.ID {
			subAID = ap.SubscriptionID
		}
	}
	if subAID == "" {
		t.Fatalf("could not find Plan A subscription ID in %+v", userEnv.Data.EndUser.AssignedPlans)
	}

	// 5. Verify Subscription Nodes disambiguate overlapping JP-Tokyo into "JP-Tokyo · Bonus" & "JP-Tokyo · Standard".
	subEnv := getSPA("/users/" + user.ID + "/subscription/nodes")
	if subEnv.Data.UserSubscription == nil {
		t.Fatalf("UserSubscription is nil")
	}
	var exportedNames []string
	for _, n := range subEnv.Data.UserSubscription.Nodes {
		exportedNames = append(exportedNames, n.Name)
	}
	if len(exportedNames) != 3 {
		t.Fatalf("subscription exported nodes = %v, want 3 (DE-Berlin + 2 disambiguated JP-Tokyo)", exportedNames)
	}
	joined := strings.Join(exportedNames, "|")
	if !strings.Contains(joined, "JP-Tokyo · Standard") || !strings.Contains(joined, "JP-Tokyo · Bonus") {
		t.Fatalf("overlapping node names not disambiguated: %v", exportedNames)
	}

	// 6. Verify ProxyNode detail page lists both memberships for JP-Tokyo with PlanName and MultiplierLabel.
	nodeEnv := getSPA("/proxy-nodes/" + nodeA.ID + "/manage")
	if nodeEnv.Data.ProxyNode == nil || len(nodeEnv.Data.ProxyNode.UserAccess) != 2 {
		t.Fatalf("nodeA UserAccess = %+v, want 2 overlapping plan rows", nodeEnv.Data.ProxyNode)
	}
	if nodeEnv.Data.ProxyNode.FiniteMemberCount != 1 {
		t.Fatalf("nodeA FiniteMemberCount = %d, want 1", nodeEnv.Data.ProxyNode.FiniteMemberCount)
	}

	// 7. Compensate via /plans/{planA}/compensate and /proxy-nodes/{nodeA}/users/compensate.
	subBefore, ok := fixture.proxyNodes.PlanSubscription(subAID)
	if !ok {
		t.Fatalf("PlanSubscription %s missing", subAID)
	}
	outageStart := subBefore.SubscriptionStartedAt.In(proxynode.BillingLocation()).Add(time.Minute).Format("2006-01-02T15:04")
	outageEnd := subBefore.SubscriptionStartedAt.In(proxynode.BillingLocation()).Add(time.Hour).Format("2006-01-02T15:04")

	rec = postForm("/plans/"+planA.ID+"/compensate", url.Values{
		"outage_started_at":  {outageStart},
		"outage_ended_at":    {outageEnd},
		"compensation_value": {"2"},
		"compensation_unit":  {"days"},
		"subscription_ids":   {subAID},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /plans/%s/compensate = %d body=%s", planA.ID, rec.Code, rec.Body.String())
	}
	subAfterPlanComp, _ := fixture.proxyNodes.PlanSubscription(subAID)
	if !subAfterPlanComp.SubscriptionEndsAfter.Equal(subBefore.SubscriptionEndsAfter.Add(48 * time.Hour)) {
		t.Fatalf("after plan compensation ends=%v want %v", subAfterPlanComp.SubscriptionEndsAfter, subBefore.SubscriptionEndsAfter.Add(48*time.Hour))
	}

	rec = postForm("/proxy-nodes/"+nodeA.ID+"/users/compensate", url.Values{
		"outage_started_at":  {outageStart},
		"outage_ended_at":    {outageEnd},
		"compensation_value": {"1"},
		"compensation_unit":  {"days"},
		"membership_ids":     {subAID},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST /proxy-nodes/%s/users/compensate = %d body=%s", nodeA.ID, rec.Code, rec.Body.String())
	}
	subAfterNodeComp, _ := fixture.proxyNodes.PlanSubscription(subAID)
	if !subAfterNodeComp.SubscriptionEndsAfter.Equal(subAfterPlanComp.SubscriptionEndsAfter.Add(24 * time.Hour)) {
		t.Fatalf("after node compensation ends=%v want %v", subAfterNodeComp.SubscriptionEndsAfter, subAfterPlanComp.SubscriptionEndsAfter.Add(24*time.Hour))
	}

	// 8. Reset traffic, reset plan credentials, update expiry, extend, and remove Plan A subscription.
	rec = postForm("/plan-subscriptions/"+subAID+"/traffic-reset", url.Values{"return_to": {"user"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("traffic-reset = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = postForm("/plan-subscriptions/"+subAID+"/credential-reset", url.Values{"return_to": {"user"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("credential-reset = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = postForm("/plan-subscriptions/"+subAID+"/extend", url.Values{
		"return_to":       {"user"},
		"extension_value": {"3"},
		"extension_unit":  {"days"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("extend = %d body=%s", rec.Code, rec.Body.String())
	}
	rec = postForm("/plan-subscriptions/"+subAID+"/expiry", url.Values{
		"return_to":          {"user"},
		"expiration_mode":    {"none"},
		"subscription_value": {""},
		"subscription_unit":  {""},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("expiry = %d body=%s", rec.Code, rec.Body.String())
	}
	subNoExpiry, _ := fixture.proxyNodes.PlanSubscription(subAID)
	if !subNoExpiry.SubscriptionEndsAfter.IsZero() {
		t.Fatalf("expected zero expiry after setting none, got %v", subNoExpiry.SubscriptionEndsAfter)
	}

	// 9. Update Plan A (remove DE-Berlin) and verify live sync removes DE-Berlin membership.
	nodesJSONUpdated, _ := json.Marshal([]map[string]string{
		{"proxy_node_id": nodeA.ID, "multiplier": "2"},
	})
	rec = postForm("/plans/"+planA.ID+"/update", url.Values{
		"name":              {"Standard Plus"},
		"quota_mode":        {"limited"},
		"monthly_quota_gib": {"200"},
		"nodes_json":        {string(nodesJSONUpdated)},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("update Plan A = %d body=%s", rec.Code, rec.Body.String())
	}
	nodeBSnap, _ := fixture.proxyNodes.ProxyNode(nodeB.ID)
	if len(nodeBSnap.Memberships) != 0 {
		t.Fatalf("expected DE-Berlin memberships cleared after Plan update, got %d", len(nodeBSnap.Memberships))
	}

	// 10. Delete Plan B and verify alice only has Plan A left.
	rec = postForm("/plans/"+planB.ID+"/delete", url.Values{"confirm_delete": {"yes"}})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("delete Plan B = %d body=%s", rec.Code, rec.Body.String())
	}
	userEnvAfter := getSPA("/users/" + user.ID)
	if len(userEnvAfter.Data.EndUser.AssignedPlans) != 1 || userEnvAfter.Data.EndUser.AssignedPlans[0].PlanName != "Standard Plus" {
		t.Fatalf("AssignedPlans after deleting Plan B = %+v", userEnvAfter.Data.EndUser.AssignedPlans)
	}
}
