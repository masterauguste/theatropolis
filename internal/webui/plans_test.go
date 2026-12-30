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

	// 5. Verify each assigned Plan has its own independent subscription URL and
	// clean node names without plan-name suffixes.
	subEnv := getSPA("/users/" + user.ID + "/subscription/nodes")
	if subEnv.Data.UserSubscription == nil {
		t.Fatalf("UserSubscription is nil")
	}
	if len(subEnv.Data.UserSubscription.Plans) != 2 {
		t.Fatalf("UserSubscription.Plans = %+v, want 2 independent plans", subEnv.Data.UserSubscription.Plans)
	}
	var planASubView, planBSubView userSubscriptionPlanView
	for _, pv := range subEnv.Data.UserSubscription.Plans {
		switch pv.PlanID {
		case planA.ID:
			planASubView = pv
		case planB.ID:
			planBSubView = pv
		}
	}
	if !planASubView.Enabled || !planBSubView.Enabled || planASubView.ClashURL == "" || planBSubView.ClashURL == "" || planASubView.ClashURL == planBSubView.ClashURL {
		t.Fatalf("expected distinct enabled per-plan ClashURLs: A=%+v B=%+v", planASubView, planBSubView)
	}
	if len(planASubView.Nodes) != 2 || len(planBSubView.Nodes) != 1 {
		t.Fatalf("unexpected per-plan node counts: A=%d B=%d", len(planASubView.Nodes), len(planBSubView.Nodes))
	}
	for _, n := range append(planASubView.Nodes, planBSubView.Nodes...) {
		if strings.Contains(n.Name, " · ") {
			t.Fatalf("exported node name should not include plan suffix: %q", n.Name)
		}
	}

	// Fetch each Plan's independent Clash subscription URL and verify clean node
	// names, plan isolation, and Subscription-Userinfo header.
	fetchPublic := func(fullURL string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, fullURL, nil)
		rec := httptest.NewRecorder()
		fixture.handler.ServeHTTP(rec, req)
		return rec
	}
	planAClash := fetchPublic(planASubView.ClashURL)
	if planAClash.Code != http.StatusOK {
		t.Fatalf("GET Plan A Clash = %d body=%s", planAClash.Code, planAClash.Body.String())
	}
	if body := planAClash.Body.String(); !strings.Contains(body, "JP-Tokyo") || !strings.Contains(body, "DE-Berlin") || strings.Contains(body, "JP-Tokyo · ") {
		t.Fatalf("Plan A Clash export should have clean node names without plan suffix:\n%s", body)
	}
	if info := planAClash.Header().Get("Subscription-Userinfo"); !strings.Contains(info, "total=100000000000") || !strings.Contains(info, "expire=") {
		t.Fatalf("Plan A Subscription-Userinfo = %q, want total and expire", info)
	}
	planBClash := fetchPublic(planBSubView.ClashURL)
	if planBClash.Code != http.StatusOK {
		t.Fatalf("GET Plan B Clash = %d body=%s", planBClash.Code, planBClash.Body.String())
	}
	if body := planBClash.Body.String(); !strings.Contains(body, "JP-Tokyo") || strings.Contains(body, "DE-Berlin") || strings.Contains(body, "JP-Tokyo · ") {
		t.Fatalf("Plan B Clash export should contain only clean JP-Tokyo:\n%s", body)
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

	// 11. Batch sync plan subscribers (/plans/{id}/subscribers) and user plans (/users/{id}/plans).
	bob, err := fixture.proxyNodes.CreateUser("bob")
	if err != nil {
		t.Fatal(err)
	}
	planC, err := fixture.proxyNodes.CreatePlan(proxynode.CreatePlanInput{
		Name: "Plan C", MonthlyQuotaBytes: 50_000_000_000,
		Nodes: []proxynode.PlanNodeInput{{ProxyNodeID: nodeA.ID, TrafficMultiplierMilli: 1000}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Replace alice with bob on planA in a single sync call.
	userIDsJSON, _ := json.Marshal([]string{bob.ID})
	rec = postForm("/plans/"+planA.ID+"/subscribers", url.Values{
		"user_ids_json":      {string(userIDsJSON)},
		"expiration_mode":    {"finite"},
		"subscription_value": {"14"},
		"subscription_unit":  {"days"},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/plans" {
		t.Fatalf("POST /plans/%s/subscribers = %d loc=%q body=%s", planA.ID, rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	// Assign both planA and planC to alice in a single sync call.
	planIDsJSON, _ := json.Marshal([]string{planA.ID, planC.ID})
	rec = postForm("/users/"+user.ID+"/plans", url.Values{
		"plan_ids_json":      {string(planIDsJSON)},
		"expiration_mode":    {"none"},
		"subscription_value": {""},
		"subscription_unit":  {""},
	})
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/users/"+user.ID {
		t.Fatalf("POST /users/%s/plans = %d loc=%q body=%s", user.ID, rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	userEnvBatch := getSPA("/users/" + user.ID)
	if len(userEnvBatch.Data.EndUser.AssignedPlans) != 2 {
		t.Fatalf("AssignedPlans after batch user sync = %+v, want 2", userEnvBatch.Data.EndUser.AssignedPlans)
	}
}
