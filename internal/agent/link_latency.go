package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	controlv1 "github.com/masterauguste/theatropolis/api/gen/theatropolis/control/v1"
	"github.com/masterauguste/theatropolis/internal/singbox"
)

const (
	defaultLinkLatencyPeriod  = 30 * time.Second
	defaultLinkLatencyTimeout = 3 * time.Second
	maxLinkLatencyEndpoints   = 256
	maxLinkLatencyConcurrency = 32
)

type linkLatencyTargetProvider interface {
	LinkLatencyTargets() ([]singbox.LinkLatencyTarget, error)
}

type linkLatencyCollectionResult struct {
	report *controlv1.LinkLatencyReport
	err    error
}

type linkLatencyProbeResult struct {
	report *controlv1.LinkLatencyProbeReport
}

type linkLatencyProbeTarget struct {
	address       string
	sourceAddress string
	port          uint16
	probeType     controlv1.LinkLatencyProbeType
	transport     string
	probePort     uint16
	username      string
	password      string
}

func collectLinkLatency(ctx context.Context, provider linkLatencyTargetProvider, now time.Time) linkLatencyCollectionResult {
	return collectLinkLatencyWithProbe(ctx, provider, now, probeLinkPath)
}

func probeLinkPath(ctx context.Context, target linkLatencyProbeTarget) (controlv1.LinkLatencyStatus, time.Duration) {
	if target.transport == "reverse_wireguard" {
		return probeReverseWireGuardPath(ctx, target)
	}
	return probeTCPPath(ctx, target)
}

func collectLinkLatencyWithProbe(
	ctx context.Context,
	provider linkLatencyTargetProvider,
	now time.Time,
	probe func(context.Context, linkLatencyProbeTarget) (controlv1.LinkLatencyStatus, time.Duration),
) linkLatencyCollectionResult {
	targets, err := provider.LinkLatencyTargets()
	if err != nil {
		return linkLatencyCollectionResult{err: err}
	}
	if len(targets) == 0 {
		return linkLatencyCollectionResult{report: &controlv1.LinkLatencyReport{ObservedAtUnix: now.Unix()}}
	}
	type physicalTarget struct {
		linkLatencyProbeTarget
		tags []string
	}
	byPath := make(map[string]*physicalTarget)
	for _, target := range targets {
		probeType := controlv1.LinkLatencyProbeType_LINK_LATENCY_PROBE_TYPE_TCP
		if target.Transport == "reverse_wireguard" {
			pathKey := "reverse_wireguard\x00" + target.Address + "\x00" + strconv.Itoa(int(target.ProbePort))
			physical := byPath[pathKey]
			if physical == nil {
				physical = &physicalTarget{linkLatencyProbeTarget: linkLatencyProbeTarget{
					address:   target.Address,
					port:      target.Port,
					probeType: probeType,
					transport: "reverse_wireguard",
					probePort: target.ProbePort,
					username:  target.Username,
					password:  target.Password,
				}}
				byPath[pathKey] = physical
			}
			physical.tags = append(physical.tags, target.OutboundTag)
			continue
		}
		port := target.Port
		if port == 0 {
			port = singbox.PeerLatencyListenPort
		}
		pathKey := "tcp\x00" + target.SourceAddress + "\x00" + target.Address
		physical := byPath[pathKey]
		if physical == nil {
			physical = &physicalTarget{linkLatencyProbeTarget: linkLatencyProbeTarget{
				address:       target.Address,
				sourceAddress: target.SourceAddress,
				port:          port,
				probeType:     probeType,
				transport:     "tcp",
			}}
			byPath[pathKey] = physical
		}
		physical.tags = append(physical.tags, target.OutboundTag)
		// Keep one deterministic representative per destination IP. Every
		// logical Link using that physical path receives the same TCP sample.
		if port < physical.port {
			physical.port = port
		}
	}
	if len(byPath) > maxLinkLatencyEndpoints {
		return linkLatencyCollectionResult{err: &linkLatencyLimitError{}}
	}
	type endpointResult struct {
		status   controlv1.LinkLatencyStatus
		duration time.Duration
	}
	results := make(map[string]endpointResult, len(byPath))
	var mu sync.Mutex
	semaphore := make(chan struct{}, maxLinkLatencyConcurrency)
	var group sync.WaitGroup
	for pathKey, target := range byPath {
		pathKey, target := pathKey, target
		group.Add(1)
		go func() {
			defer group.Done()
			select {
			case semaphore <- struct{}{}:
				defer func() { <-semaphore }()
			case <-ctx.Done():
				return
			}
			status, duration := probe(ctx, target.linkLatencyProbeTarget)
			mu.Lock()
			results[pathKey] = endpointResult{status: status, duration: duration}
			mu.Unlock()
		}()
	}
	group.Wait()
	report := &controlv1.LinkLatencyReport{ObservedAtUnix: now.Unix()}
	paths := make([]string, 0, len(byPath))
	for pathKey := range byPath {
		paths = append(paths, pathKey)
	}
	sort.Strings(paths)
	for _, pathKey := range paths {
		result, exists := results[pathKey]
		if !exists {
			continue
		}
		target := byPath[pathKey]
		tags := append([]string(nil), target.tags...)
		sort.Strings(tags)
		report.Samples = append(report.Samples, &controlv1.LinkLatencySample{
			OutboundTag:          tags[0],
			OutboundTags:         tags,
			TargetId:             linkLatencyTargetID(target.probeType, target.sourceAddress, target.address),
			ProbeType:            target.probeType,
			Status:               result.status,
			DurationMilliseconds: uint64(result.duration.Milliseconds()),
		})
	}
	return linkLatencyCollectionResult{report: report}
}

func linkLatencyTargetID(probeType controlv1.LinkLatencyProbeType, sourceAddress, address string) string {
	key := probeType.String() + "\x00" + address
	if sourceAddress != "" {
		key = probeType.String() + "\x00" + sourceAddress + "\x00" + address
	}
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:16])
}

func probeReverseWireGuardPath(ctx context.Context, target linkLatencyProbeTarget) (controlv1.LinkLatencyStatus, time.Duration) {
	if target.probePort == 0 || len(target.username) < 1 || len(target.username) > 255 || len(target.password) < 1 || len(target.password) > 255 {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	probeContext, cancel := context.WithTimeout(ctx, defaultLinkLatencyTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(probeContext, "tcp", net.JoinHostPort("::1", strconv.Itoa(int(target.probePort))))
	if err != nil {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	defer conn.Close()
	if deadline, ok := probeContext.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(probeContext, func() { _ = conn.Close() })
	defer stop()
	// Complete SOCKS5 method negotiation first so the gVisor TCP stream across
	// the WireGuard tunnel is already open before timing one clean RTT.
	if _, err := conn.Write([]byte{5, 1, 2}); err != nil {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil || reply[0] != 5 || reply[1] != 2 {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	auth := make([]byte, 0, 3+len(target.username)+len(target.password))
	auth = append(auth, 1, byte(len(target.username)))
	auth = append(auth, target.username...)
	auth = append(auth, byte(len(target.password)))
	auth = append(auth, target.password...)
	started := time.Now()
	if _, err := conn.Write(auth); err != nil {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	if _, err := io.ReadFull(conn, reply); err != nil || reply[0] != 1 || reply[1] != 0 {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, 0
	}
	return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_REACHABLE, time.Since(started)
}

func probeTCPPath(ctx context.Context, target linkLatencyProbeTarget) (controlv1.LinkLatencyStatus, time.Duration) {
	probeContext, cancel := context.WithTimeout(ctx, defaultLinkLatencyTimeout)
	defer cancel()
	started := time.Now()
	dialer := net.Dialer{}
	if target.sourceAddress != "" {
		if ip := net.ParseIP(target.sourceAddress); ip != nil {
			dialer.LocalAddr = &net.TCPAddr{IP: ip}
		}
	}
	connection, dialErr := dialer.DialContext(
		probeContext,
		"tcp",
		net.JoinHostPort(target.address, strconv.Itoa(int(target.port))),
	)
	duration := time.Since(started)
	if dialErr == nil {
		_ = connection.Close()
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_REACHABLE, duration
	}
	if errors.Is(dialErr, syscall.ECONNREFUSED) {
		return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_REFUSED, duration
	}
	return controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE, duration
}

func runLinkLatencyProbe(
	ctx context.Context,
	command *controlv1.LinkLatencyProbeCommand,
	output chan<- linkLatencyProbeResult,
) {
	report := &controlv1.LinkLatencyProbeReport{}
	if command != nil {
		report.RequestId = command.GetRequestId()
	}
	address := netip.Addr{}
	if command != nil {
		address, _ = netip.ParseAddr(command.GetAddress())
	}
	if command == nil || report.RequestId == "" || len(report.RequestId) > 128 ||
		!globallyRoutable(address) || command.GetPort() < 1 || command.GetPort() > 65535 {
		report.Status = controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE
		select {
		case output <- linkLatencyProbeResult{report: report}:
		case <-ctx.Done():
		}
		return
	}
	address = address.Unmap()
	var sourceAddress string
	if rawSource := command.GetSourceAddress(); rawSource != "" {
		parsedSource, err := netip.ParseAddr(rawSource)
		if err != nil {
			report.Status = controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE
			select {
			case output <- linkLatencyProbeResult{report: report}:
			case <-ctx.Done():
			}
			return
		}
		parsedSource = parsedSource.Unmap()
		if !isBindableUnicast(parsedSource) || parsedSource.Is4() != address.Is4() {
			report.Status = controlv1.LinkLatencyStatus_LINK_LATENCY_STATUS_UNREACHABLE
			select {
			case output <- linkLatencyProbeResult{report: report}:
			case <-ctx.Done():
			}
			return
		}
		sourceAddress = parsedSource.String()
	}
	target := linkLatencyProbeTarget{
		address:       address.String(),
		sourceAddress: sourceAddress,
		port:          uint16(command.GetPort()),
		probeType:     controlv1.LinkLatencyProbeType_LINK_LATENCY_PROBE_TYPE_TCP,
	}
	status, duration := probeTCPPath(ctx, target)
	report.Status = status
	report.DurationMilliseconds = uint64(duration.Milliseconds())
	select {
	case output <- linkLatencyProbeResult{report: report}:
	case <-ctx.Done():
	}
}

type linkLatencyLimitError struct{}

func (*linkLatencyLimitError) Error() string {
	return "active configuration has too many Link latency endpoints"
}
