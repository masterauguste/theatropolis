package singbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

const managedLinkOutboundTagPrefix = "tp-out-"

var (
	linkLatencyCGNAT       = netip.MustParsePrefix("100.64.0.0/10")
	linkLatencyReserved240 = netip.MustParsePrefix("240.0.0.0/4")
)

// LinkLatencyTarget is one generated relay outbound needed for a parent-Agent
// path probe (TCP on PeerLatencyListenPort for direct relays, or authenticated
// SOCKS5 RTT through the local loopback probe bridge for reverse WireGuard).
type LinkLatencyTarget struct {
	OutboundTag   string
	Address       string
	SourceAddress string
	Port          uint16
	Transport     string
	ProbePort     uint16
	Username      string
	Password      string
}

// LinkLatencyTargets returns generated relay outbounds from the currently
// active configuration. Direct relay outbounds are probed via TCP on
// PeerLatencyListenPort (20045), while reverse WireGuard + SOCKS5 outbounds are
// probed through their local loopback readiness bridge; arbitrary user-authored
// outbounds are ignored by tag.
func (m *Manager) LinkLatencyTargets() ([]LinkLatencyTarget, error) {
	config, exists, err := m.loadActiveConfig()
	if err != nil || !exists {
		return nil, err
	}
	defer clear(config)
	return ParseLinkLatencyTargets(config)
}

// ParseLinkLatencyTargets extracts the bounded local monitor view.
func ParseLinkLatencyTargets(config []byte) ([]LinkLatencyTarget, error) {
	var document struct {
		Inbounds []struct {
			Type       string `json:"type"`
			Tag        string `json:"tag"`
			Listen     string `json:"listen"`
			ListenPort int    `json:"listen_port"`
		} `json:"inbounds"`
		Outbounds []struct {
			Type             string `json:"type"`
			Tag              string `json:"tag"`
			Server           string `json:"server"`
			ServerPort       int    `json:"server_port"`
			Username         string `json:"username"`
			Password         string `json:"password"`
			Detour           string `json:"detour"`
			Inet4BindAddress string `json:"inet4_bind_address"`
			Inet6BindAddress string `json:"inet6_bind_address"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(config, &document); err != nil {
		return nil, fmt.Errorf("parse active sing-box configuration for Link monitoring: %w", err)
	}
	if len(document.Outbounds) > 4096 {
		return nil, errors.New("active sing-box configuration has too many outbounds")
	}
	reverseProbePorts := make(map[string]uint16)
	for _, inbound := range document.Inbounds {
		if inbound.Type != "direct" || !strings.HasPrefix(inbound.Tag, "tp-wg-probe-") ||
			inbound.Listen != "::1" || inbound.ListenPort < 1024 || inbound.ListenPort > 65535 {
			continue
		}
		reverseProbePorts[strings.TrimPrefix(inbound.Tag, "tp-wg-probe-")] = uint16(inbound.ListenPort)
	}
	targets := make([]LinkLatencyTarget, 0)
	seen := make(map[string]struct{})
	for _, outbound := range document.Outbounds {
		tag := strings.TrimSpace(outbound.Tag)
		address := strings.TrimSpace(outbound.Server)
		if !strings.HasPrefix(tag, managedLinkOutboundTagPrefix) || len(tag) > 128 ||
			address == "" || len(address) > 253 || outbound.ServerPort < 1 || outbound.ServerPort > 65535 {
			continue
		}
		if outbound.Type == "socks" && strings.HasPrefix(outbound.Detour, "tp-wg-parent-") {
			probePort, ok := reverseProbePorts[strings.TrimPrefix(tag, managedLinkOutboundTagPrefix)]
			if !ok || outbound.Username == "" || outbound.Password == "" {
				continue
			}
			parsedAddress, err := netip.ParseAddr(address)
			if err != nil {
				continue
			}
			if _, duplicate := seen[tag]; duplicate {
				continue
			}
			seen[tag] = struct{}{}
			targets = append(targets, LinkLatencyTarget{
				OutboundTag: tag,
				Address:     parsedAddress.Unmap().String(),
				Port:        uint16(outbound.ServerPort),
				Transport:   "reverse_wireguard",
				ProbePort:   probePort,
				Username:    outbound.Username,
				Password:    outbound.Password,
			})
			continue
		}
		if outbound.Type != "anytls" && outbound.Type != "shadowsocks" && outbound.Type != "hysteria2" {
			continue
		}
		parsedAddress, err := netip.ParseAddr(address)
		if err != nil || !parsedAddress.IsGlobalUnicast() || parsedAddress.IsPrivate() ||
			linkLatencyCGNAT.Contains(parsedAddress) || linkLatencyReserved240.Contains(parsedAddress) {
			continue
		}
		parsedAddress = parsedAddress.Unmap()
		var sourceAddress string
		rawBind := strings.TrimSpace(outbound.Inet4BindAddress)
		if parsedAddress.Is6() {
			rawBind = strings.TrimSpace(outbound.Inet6BindAddress)
		}
		if rawBind != "" {
			if parsedBind, bindErr := netip.ParseAddr(rawBind); bindErr == nil {
				parsedBind = parsedBind.Unmap()
				if parsedBind.Is4() == parsedAddress.Is4() && parsedBind.IsGlobalUnicast() && !parsedBind.IsPrivate() &&
					!linkLatencyCGNAT.Contains(parsedBind) && !linkLatencyReserved240.Contains(parsedBind) {
					sourceAddress = parsedBind.String()
				}
			}
		}
		if _, duplicate := seen[tag]; duplicate {
			continue
		}
		seen[tag] = struct{}{}
		targets = append(targets, LinkLatencyTarget{
			OutboundTag:   tag,
			Address:       address,
			SourceAddress: sourceAddress,
			Port:          PeerLatencyListenPort,
			Transport:     "tcp",
		})
	}
	return targets, nil
}
