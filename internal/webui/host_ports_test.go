package webui

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/masterauguste/theatropolis/internal/control"
)

type hostPortsTestController struct {
	*testAgentController
	supported bool
	sockets   []control.HostListeningSocket
	err       error
}

func (c *hostPortsTestController) CanProbeHostPorts(string) bool { return c.supported }
func (c *hostPortsTestController) ProbeHostPorts(context.Context, string) ([]control.HostListeningSocket, error) {
	return c.sockets, c.err
}

func TestAgentHostPortsEndpoint(t *testing.T) {
	t.Parallel()

	fixture := newWebFixture(t)
	h := fixture.handler.(*Handler)
	enrollAgent(t, fixture.registry, "edge-online")
	h.controller = &hostPortsTestController{
		testAgentController: fixture.controller,
		supported:           true,
		sockets: []control.HostListeningSocket{
			{Network: "tcp", Address: "::", Port: 443, Managed: false},
			{Network: "udp", Address: "45.131.71.16", Port: 8443, Managed: true},
		},
	}

	req := fixture.authenticatedRequest(http.MethodGet, "/api/agents/edge-online/host-ports", "")
	rec := httptest.NewRecorder()
	fixture.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET host-ports status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body hostPortsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Online || !body.Supported || len(body.Sockets) != 2 {
		t.Fatalf("hostPortsResponse = %+v", body)
	}
	if body.Sockets[0].Address != "::" || body.Sockets[0].Port != 443 || body.Sockets[0].Managed {
		t.Fatalf("socket[0] = %+v", body.Sockets[0])
	}
}
