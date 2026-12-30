package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/masterauguste/theatropolis/internal/control"
)

type hostPortsController interface {
	CanProbeHostPorts(agentID string) bool
	ProbeHostPorts(ctx context.Context, agentID string) ([]control.HostListeningSocket, error)
}

type hostPortsResponse struct {
	Online    bool                          `json:"online"`
	Supported bool                          `json:"supported"`
	Sockets   []control.HostListeningSocket `json:"sockets"`
	Error     string                        `json:"error,omitempty"`
}

func (h *Handler) agentHostPorts(response http.ResponseWriter, request *http.Request) {
	if _, ok := h.requireAuthentication(response, request); !ok {
		return
	}
	agentID := request.PathValue("agent_id")
	if agentID == "" || h.registry == nil || !h.registry.HasRecord(agentID) {
		http.NotFound(response, request)
		return
	}
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")

	if h.sessions == nil || !h.sessions.IsOnline(agentID) {
		_ = json.NewEncoder(response).Encode(hostPortsResponse{
			Online: false, Supported: false, Sockets: []control.HostListeningSocket{},
		})
		return
	}
	prober, ok := h.controller.(hostPortsController)
	if !ok || !prober.CanProbeHostPorts(agentID) {
		_ = json.NewEncoder(response).Encode(hostPortsResponse{
			Online: true, Supported: false, Sockets: []control.HostListeningSocket{},
		})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	sockets, err := prober.ProbeHostPorts(ctx, agentID)
	if errors.Is(err, control.ErrHostPortsProbeUnsupported) {
		_ = json.NewEncoder(response).Encode(hostPortsResponse{
			Online: true, Supported: false, Sockets: []control.HostListeningSocket{},
		})
		return
	}
	if err != nil {
		_ = json.NewEncoder(response).Encode(hostPortsResponse{
			Online: true, Supported: true, Sockets: []control.HostListeningSocket{}, Error: err.Error(),
		})
		return
	}
	if sockets == nil {
		sockets = []control.HostListeningSocket{}
	}
	_ = json.NewEncoder(response).Encode(hostPortsResponse{
		Online: true, Supported: true, Sockets: sockets,
	})
}
