package webui

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/masterauguste/theatropolis/internal/pool"
	"github.com/masterauguste/theatropolis/internal/proxynode"
)

func TestAdminAndEndUserPortalNodesAndSingleNodeURIs(t *testing.T) {
	fixture := newWebFixture(t)
	enrollAgent(t, fixture.registry, "edge-online")

	poolRegistry, err := pool.Open(filepath.Join(t.TempDir(), "pool.json"))
	if err != nil {
		t.Fatal(err)
	}
	fixture.controller.poolRegistry = poolRegistry
	if _, err := poolRegistry.SetReported("edge-online", []string{"203.0.113.42"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := poolRegistry.SetSubscriptionDomains("edge-online", "jp.edge.example", ""); err != nil {
		t.Fatal(err)
	}

	node, err := fixture.proxyNodes.CreateProxyNode(proxynode.CreateProxyNodeInput{
		Name:      "Tokyo AnyTLS",
		RootAgent: "edge-online",
		Entrance: proxynode.Endpoint{
			Protocol: proxynode.ProtocolAnyTLS, Listen: "::", ListenPort: 8443, Family: "auto",
			TLS: proxynode.TLSConfig{Mode: proxynode.TLSModeSelfSigned, ServerName: "tokyo.example"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := fixture.proxyNodes.MarkTopologyApplied(fixture.proxyNodes.Snapshot().Revision, []string{"edge-online"}); err != nil {
		t.Fatal(err)
	}

	// 1. Admin visiting /portal/nodes while Administrator Proxy Access is disabled
	// receives a clean 200 state with IsAdmin=true and AdminAccessDisabled=true.
	req := fixture.authenticatedRequest(http.MethodGet, "/portal/nodes", "")
	rec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(rec, req)
	env := decodeSPA(t, rec)
	if rec.Code != http.StatusOK || env.Data.EndUserPortal == nil ||
		!env.Data.EndUserPortal.IsAdmin || !env.Data.EndUserPortal.AdminAccessDisabled {
		t.Fatalf("admin portal (disabled) = %d %+v", rec.Code, env.Data.EndUserPortal)
	}

	// 2. Enable Administrator Proxy Access and verify Admin sees /portal and /portal/nodes
	// with connection details and single-node URI using the configured subscription domain.
	if _, err := fixture.proxyNodes.SetAdministratorProxyAccess(true); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/portal", "/portal/nodes"} {
		req = fixture.authenticatedRequest(http.MethodGet, path, "")
		rec = httptest.NewRecorder()
		fixture.handler.ServeHTTP(rec, req)
		env = decodeSPA(t, rec)
		portal := env.Data.EndUserPortal
		if rec.Code != http.StatusOK || portal == nil || !portal.IsAdmin || portal.AdminAccessDisabled {
			t.Fatalf("admin %s = %d %+v", path, rec.Code, portal)
		}
		if len(portal.Nodes) != 1 {
			t.Fatalf("admin %s nodes = %+v, want 1", path, portal.Nodes)
		}
		got := portal.Nodes[0]
		if got.Name != "Tokyo AnyTLS" || got.Protocol != "AnyTLS" || got.ListenPort != 8443 ||
			got.ServerName != "tokyo.example" || got.TLSMode != "Self-signed" ||
			len(got.Addresses) != 1 || got.Addresses[0] != "jp.edge.example" ||
			len(got.URIs) != 1 || got.URIs[0].Family != "IPv4" ||
			!strings.HasPrefix(got.URIs[0].URI, "anytls://") ||
			!strings.Contains(got.URIs[0].URI, "@jp.edge.example:8443?") ||
			!strings.HasSuffix(got.URIs[0].URI, "#Tokyo%20AnyTLS") ||
			strings.Contains(got.URIs[0].URI, "Administrator") {
			t.Fatalf("admin %s node = %+v", path, got)
		}
	}

	// 3. Regular end user sees their own node details & single-node URI on /portal/nodes,
	// with IsAdmin=false, and remains strictly barred from admin routes.
	user, err := fixture.proxyNodes.CreateUser("Bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.proxyNodes.AddMembershipWithPlan(node.ID, user.ID, proxynode.MembershipPlan{}); err != nil {
		t.Fatal(err)
	}
	invite, _, err := fixture.endUsers.IssueInvitation(user.ID, defaultUserInviteLifetime)
	if err != nil {
		t.Fatal(err)
	}
	userSession, err := fixture.endUsers.ClaimInvitation(invite, "bob.nodes", testEndUserPassword)
	if err != nil {
		t.Fatal(err)
	}

	req = fixture.request(http.MethodGet, "/portal/nodes", "")
	req.AddCookie(NewEndUserSessionCookie(userSession.Token, userSession.ExpiresAt))
	rec = httptest.NewRecorder()
	fixture.handler.ServeHTTP(rec, req)
	env = decodeSPA(t, rec)
	if rec.Code != http.StatusOK || env.Data.EndUserPortal == nil || env.Data.EndUserPortal.IsAdmin ||
		len(env.Data.EndUserPortal.Nodes) != 1 || len(env.Data.EndUserPortal.Nodes[0].URIs) != 1 ||
		!strings.Contains(env.Data.EndUserPortal.Nodes[0].URIs[0].URI, "@jp.edge.example:8443?") {
		t.Fatalf("end-user /portal/nodes = %d %+v", rec.Code, env.Data.EndUserPortal)
	}

	// End-user cookie must still be rejected on admin routes.
	adminReq := fixture.request(http.MethodGet, "/servers", "")
	adminReq.AddCookie(NewEndUserSessionCookie(userSession.Token, userSession.ExpiresAt))
	adminRec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(adminRec, adminReq)
	if adminRec.Code != http.StatusSeeOther || adminRec.Header().Get("Location") != "/login" {
		t.Fatalf("end-user on /servers = %d %q, want redirect to /login", adminRec.Code, adminRec.Header().Get("Location"))
	}
}
