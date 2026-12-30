package control

import (
	"context"
	"net/netip"
	"strings"

	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
)

// cloudflareProxyPrefixes lists Cloudflare's published edge proxy ranges
// (https://www.cloudflare.com/ips-v4 and https://www.cloudflare.com/ips-v6).
// CF-Connecting-IP is trusted only when the immediate peer seen by the local
// reverse proxy belongs to one of these prefixes, so direct callers cannot
// spoof client addresses when Cloudflare Proxy is disabled or bypassed.
var cloudflareProxyPrefixes = []netip.Prefix{
	// IPv4
	netip.MustParsePrefix("173.245.48.0/20"),
	netip.MustParsePrefix("103.21.244.0/22"),
	netip.MustParsePrefix("103.22.200.0/22"),
	netip.MustParsePrefix("103.31.4.0/22"),
	netip.MustParsePrefix("141.101.64.0/18"),
	netip.MustParsePrefix("108.162.192.0/18"),
	netip.MustParsePrefix("190.93.240.0/20"),
	netip.MustParsePrefix("188.114.96.0/20"),
	netip.MustParsePrefix("197.234.240.0/22"),
	netip.MustParsePrefix("198.41.128.0/17"),
	netip.MustParsePrefix("162.158.0.0/15"),
	netip.MustParsePrefix("104.16.0.0/13"),
	netip.MustParsePrefix("104.24.0.0/14"),
	netip.MustParsePrefix("172.64.0.0/13"),
	netip.MustParsePrefix("131.0.72.0/22"),
	// IPv6
	netip.MustParsePrefix("2400:cb00::/32"),
	netip.MustParsePrefix("2606:4700::/32"),
	netip.MustParsePrefix("2803:f800::/32"),
	netip.MustParsePrefix("2405:b500::/32"),
	netip.MustParsePrefix("2405:8100::/32"),
	netip.MustParsePrefix("2a06:98c0::/29"),
	netip.MustParsePrefix("2c0f:f248::/32"),
}

// IsCloudflareProxy reports whether addr belongs to Cloudflare's published
// reverse-proxy edge ranges.
func IsCloudflareProxy(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range cloudflareProxyPrefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// ResolveCloudflareClientAddr parses Cloudflare's client-IP headers once the
// immediate peer has already been verified as a Cloudflare edge proxy. When
// Pseudo IPv4 ("Overwrite Headers") rewrote CF-Connecting-IP into the Class E
// 240.0.0.0/4 space, Cf-Connecting-IPv6 recovers the real client IPv6 address.
func ResolveCloudflareClientAddr(cfConnectingIP, cfConnectingIPv6 string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(cfConnectingIP))
	if err != nil {
		return netip.Addr{}, false
	}
	addr = addr.Unmap()
	if reserved240Prefix.Contains(addr) {
		if v6, err := netip.ParseAddr(strings.TrimSpace(cfConnectingIPv6)); err == nil {
			v6 = v6.Unmap()
			if v6.Is6() {
				return v6, true
			}
		}
	}
	return addr, true
}

func lastMetadataValue(md metadata.MD, key string) string {
	values := md.Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

// observedAddress extracts the address the agent's control connection
// arrives from. Only authenticated, enrolled agents reach syncObservedAddress:
//   - When Cloudflare Proxy is enabled, Cloudflare sets CF-Connecting-IP (and
//     Cf-Connecting-IPv6 if Pseudo IPv4 "Overwrite Headers" rewrote it into
//     240.0.0.0/4), which Caddy forwards untouched in HTTP/2 metadata. Using
//     it directly avoids hardcoding Cloudflare edge CIDRs that could go stale
//     or accidentally reject WARP/Cloudflare-routed addresses; if the header
//     is present but not globally routable, return "" rather than falling back
//     to Cloudflare's edge IP in X-Forwarded-For.
//   - When Cloudflare Proxy is not used, CF-Connecting-IP is absent and we
//     use the immediate peer Caddy appended as the LAST comma-separated
//     element of X-Forwarded-For (or the transport peer in direct dev setups).
//
// Only globally routable addresses are returned; loopback/private/CGNAT/reserved
// candidates return "".
func observedAddress(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	if cfIP := strings.TrimSpace(lastMetadataValue(md, "cf-connecting-ip")); cfIP != "" {
		clientAddr, ok := ResolveCloudflareClientAddr(
			cfIP,
			lastMetadataValue(md, "cf-connecting-ipv6"),
		)
		if ok && globallyRoutable(clientAddr) {
			return clientAddr.String()
		}
		return ""
	}
	if xff := lastMetadataValue(md, "x-forwarded-for"); xff != "" {
		parts := strings.Split(xff, ",")
		candidate := strings.TrimSpace(parts[len(parts)-1])
		if addr, err := netip.ParseAddr(candidate); err == nil {
			addr = addr.Unmap()
			if globallyRoutable(addr) {
				return addr.String()
			}
		}
	}
	if p, ok := peer.FromContext(ctx); ok && p.Addr != nil {
		if addrPort, err := netip.ParseAddrPort(p.Addr.String()); err == nil {
			addr := addrPort.Addr().Unmap()
			if globallyRoutable(addr) {
				return addr.String()
			}
		} else if addr, err := netip.ParseAddr(p.Addr.String()); err == nil {
			addr = addr.Unmap()
			if globallyRoutable(addr) {
				return addr.String()
			}
		}
	}
	return ""
}

// syncObservedAddress stores the control-connection address on the session
// and persists it into the pool registry, propagating to dependents when it
// changed. Called from Connect after the session is registered. An empty
// addr (no X-Forwarded-For, unusable peer) clears any previously stored
// observation for the agent.
func (s *Server) syncObservedAddress(ctx context.Context, agentID, addr string) {
	s.Sessions.SetObservedAddress(agentID, addr)
	if s.poolRegistry == nil {
		return
	}
	changed, err := s.poolRegistry.SetObserved(agentID, addr)
	if err != nil {
		s.Logger.Error(
			"outbound pool observed-address persistence failed",
			"agent_id", agentID,
			"error", err,
		)
		return
	}
	if changed {
		s.propagatePoolChange(ctx, "observed address changed", agentID)
		s.notifyProxyNodeAddressChange()
	}
}
