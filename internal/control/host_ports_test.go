package control

import (
	"context"
	"testing"
	"time"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
	"github.com/masterauguste/theatropolis/internal/deployment"
)

func TestHostPortsProbeBoundToAuthenticatedAgent(t *testing.T) {
	server := newTestServer(deployment.NewMemoryStore(), nil)
	session := newSession("agent-a")
	session.capabilities[HostPortsCapability] = struct{}{}
	if err := server.Sessions.Register(session); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type out struct {
		sockets []HostListeningSocket
		err     error
	}
	done := make(chan out, 1)
	go func() {
		sockets, err := server.ProbeHostPorts(ctx, "agent-a")
		done <- out{sockets: sockets, err: err}
	}()
	cmd := <-session.commands
	probe := cmd.GetHostPortsProbe()
	if probe == nil || probe.GetRequestId() == "" {
		t.Fatalf("missing host ports probe command: %+v", cmd)
	}
	// Wrong agent must be rejected.
	if err := server.handleHostPortsProbeReport("agent-other", &controlv1.HostPortsProbeReport{RequestId: probe.GetRequestId()}); err == nil {
		t.Fatal("accepted host ports report from wrong agent")
	}
	if err := server.handleHostPortsProbeReport("agent-a", &controlv1.HostPortsProbeReport{
		RequestId: probe.GetRequestId(),
		Sockets: []*controlv1.HostListeningSocket{
			{Network: "tcp", Address: "::", Port: 443, Managed: false},
			{Network: "udp", Address: "10.0.0.5", Port: 51820, Managed: true},
		},
	}); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil || len(got.sockets) != 2 {
		t.Fatalf("ProbeHostPorts() = %+v, %v", got.sockets, got.err)
	}
	if got.sockets[0].Address != "::" || got.sockets[0].Port != 443 || got.sockets[0].Managed {
		t.Fatalf("socket[0] = %+v", got.sockets[0])
	}
	if got.sockets[1].Address != "10.0.0.5" || got.sockets[1].Port != 51820 || !got.sockets[1].Managed {
		t.Fatalf("socket[1] = %+v", got.sockets[1])
	}
}
