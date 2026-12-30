package control

import (
	"context"
	"errors"
	"net/netip"
	"strings"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	HostPortsCapability    = "host-ports-v1"
	maxHostPortsSocketRows = 4096
)

var ErrHostPortsProbeUnsupported = errors.New("agent does not support host port scanning")

type HostListeningSocket struct {
	Network string `json:"network"`
	Address string `json:"address"`
	Port    uint16 `json:"port"`
	Managed bool   `json:"managed"`
}

type hostPortsProbeResult struct {
	sockets []HostListeningSocket
	err     error
}

func (s *Server) CanProbeHostPorts(agentID string) bool {
	return s.Sessions.SupportsReady(agentID, HostPortsCapability)
}

func (s *Server) ProbeHostPorts(ctx context.Context, agentID string) ([]HostListeningSocket, error) {
	if !s.CanProbeHostPorts(agentID) {
		return nil, ErrHostPortsProbeUnsupported
	}
	id, err := randomOpaqueID("hport")
	if err != nil {
		return nil, err
	}
	key := agentID + "\x00" + id
	waiter := make(chan hostPortsProbeResult, 1)
	s.hostPortsProbeMu.Lock()
	s.hostPortsProbeWaiters[key] = waiter
	s.hostPortsProbeMu.Unlock()
	defer func() {
		s.hostPortsProbeMu.Lock()
		delete(s.hostPortsProbeWaiters, key)
		s.hostPortsProbeMu.Unlock()
	}()
	if err := s.Sessions.Send(ctx, agentID, &controlv1.MasterFrame{
		Payload: &controlv1.MasterFrame_HostPortsProbe{
			HostPortsProbe: &controlv1.HostPortsProbeCommand{RequestId: id},
		},
	}); err != nil {
		return nil, err
	}
	select {
	case res := <-waiter:
		return res.sockets, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) handleHostPortsProbeReport(agentID string, report *controlv1.HostPortsProbeReport) error {
	if report == nil || !s.Sessions.Supports(agentID, HostPortsCapability) ||
		report.GetRequestId() == "" || len(report.GetRequestId()) > 128 ||
		strings.ContainsRune(report.GetRequestId(), '\x00') ||
		len(report.GetSockets()) > maxHostPortsSocketRows {
		return status.Error(codes.InvalidArgument, "invalid host ports probe report")
	}
	var res hostPortsProbeResult
	if errMsg := strings.TrimSpace(report.GetError()); errMsg != "" {
		if len(errMsg) > 256 {
			errMsg = errMsg[:256]
		}
		res.err = errors.New(errMsg)
	} else {
		sockets := make([]HostListeningSocket, 0, len(report.GetSockets()))
		for _, item := range report.GetSockets() {
			if item == nil {
				return status.Error(codes.InvalidArgument, "invalid host socket entry")
			}
			network := strings.ToLower(strings.TrimSpace(item.GetNetwork()))
			if network != "tcp" && network != "udp" {
				return status.Error(codes.InvalidArgument, "invalid host socket network")
			}
			addr, err := netip.ParseAddr(strings.TrimSpace(item.GetAddress()))
			if err != nil {
				return status.Error(codes.InvalidArgument, "invalid host socket address")
			}
			port := item.GetPort()
			if port == 0 || port > 65535 {
				return status.Error(codes.InvalidArgument, "invalid host socket port")
			}
			sockets = append(sockets, HostListeningSocket{
				Network: network,
				Address: addr.Unmap().String(),
				Port:    uint16(port),
				Managed: item.GetManaged(),
			})
		}
		res.sockets = sockets
	}
	s.hostPortsProbeMu.Lock()
	waiter := s.hostPortsProbeWaiters[agentID+"\x00"+report.GetRequestId()]
	s.hostPortsProbeMu.Unlock()
	if waiter != nil {
		select {
		case waiter <- res:
		default:
		}
	}
	return nil
}
