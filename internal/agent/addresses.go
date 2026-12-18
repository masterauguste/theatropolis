package agent

import (
	"fmt"
	"net"
	"net/netip"
	"sort"
	"strings"
)

// cgnatPrefix is the shared carrier-grade NAT space (RFC 6598) and
// reserved240Prefix the reserved former class-E space (RFC 1112). netip's
// IsGlobalUnicast/IsPrivate cover neither, but both are never publicly
// routable, so globallyRoutable excludes them explicitly.
var (
	cgnatPrefix       = netip.MustParsePrefix("100.64.0.0/10")
	reserved240Prefix = netip.MustParsePrefix("240.0.0.0/4")
)

// globallyRoutable reports whether addr may be used as a pool outbound
// server address: globally reachable, never private/NAT/reserved space.
// TEST-NET/documentation ranges are NOT excluded — they stand in for public
// addresses throughout the test suites.
func globallyRoutable(addr netip.Addr) bool {
	return addr.IsGlobalUnicast() && // drops loopback, link-local, multicast, unspecified
		!addr.IsPrivate() && // RFC 1918 v4 + ULA fc00::/7
		!cgnatPrefix.Contains(addr) && // 100.64.0.0/10
		!reserved240Prefix.Contains(addr) // 240.0.0.0/4
}

// isBindableUnicast reports whether addr is a valid local unicast IP that can
// be bound on a host interface (including RFC 1918, ULA, and CGNAT space used
// on cloud 1:1 NAT VNICs, while excluding loopback, link-local, multicast,
// unspecified, and reserved 240/4 ranges).
func isBindableUnicast(addr netip.Addr) bool {
	return addr.IsGlobalUnicast() && !reserved240Prefix.Contains(addr)
}

var ignoredPrivateInterfacePrefixes = []string{
	"lo", "docker", "br-", "veth", "virbr", "cni", "flannel", "kube",
	"podman", "cali", "weave", "tun", "tap", "wg", "tailscale", "zt",
	"utun", "awdl", "llw", "anpi", "bridge",
}

func isIgnoredPrivateInterface(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, prefix := range ignoredPrivateInterfacePrefixes {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return false
}

// CollectPrivateInterfaceAddresses returns non-globally-routable bindable
// unicast addresses on active, non-virtual host interfaces for one IP family
// (e.g. cloud 1:1 NAT secondary private IPs on OCI/AWS/GCP VNICs).
func CollectPrivateInterfaceAddresses(is6 bool) []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return collectPrivateInterfaceAddresses(ifaces, func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	}, is6)
}

func collectPrivateInterfaceAddresses(
	ifaces []net.Interface,
	addrsOf func(net.Interface) ([]net.Addr, error),
	is6 bool,
) []netip.Addr {
	seen := make(map[netip.Addr]struct{})
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if isIgnoredPrivateInterface(iface.Name) {
			continue
		}
		addrs, err := addrsOf(iface)
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			default:
				continue
			}
			parsed, parseErr := netip.ParseAddr(ip.String())
			if parseErr != nil {
				continue
			}
			parsed = parsed.Unmap()
			if parsed.Is6() != is6 || globallyRoutable(parsed) || !isBindableUnicast(parsed) {
				continue
			}
			seen[parsed] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]netip.Addr, 0, len(seen))
	for addr := range seen {
		out = append(out, addr)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Compare(out[j]) < 0
	})
	const maxPrivateProbeAddrs = 16
	if len(out) > maxPrivateProbeAddrs {
		out = out[:maxPrivateProbeAddrs]
	}
	return out
}

// CollectAddresses returns the globally routable IPv4 and IPv6 addresses
// reported by src (net.InterfaceAddrs in production, injected in tests).
//
// Only globallyRoutable addresses are kept: pool outbound server addresses
// must be reachable by other fleet members, so private (RFC 1918/ULA),
// CGNAT, reserved, loopback, link-local, multicast, and unspecified
// addresses are all dropped at collection. The same rule is re-applied at
// master-side sanitization and in the pool registry.
//
// The output is sorted and deduplicated so heartbeats produce a stable value
// the master can compare cheaply.
func CollectAddresses(src func() ([]net.Addr, error)) (v4, v6 []string, err error) {
	addrs, err := src()
	if err != nil {
		return nil, nil, fmt.Errorf("list interface addresses: %w", err)
	}
	seen4 := make(map[netip.Addr]struct{})
	seen6 := make(map[netip.Addr]struct{})
	for _, addr := range addrs {
		var ip net.IP
		switch value := addr.(type) {
		case *net.IPNet:
			ip = value.IP
		case *net.IPAddr:
			ip = value.IP
		default:
			continue
		}
		parsed, parseErr := netip.ParseAddr(ip.String())
		if parseErr != nil {
			continue
		}
		// Unmap IPv4-in-IPv6 forms so each address lands in exactly one
		// family bucket.
		parsed = parsed.Unmap()
		if !globallyRoutable(parsed) {
			continue
		}
		if parsed.Is4() {
			seen4[parsed] = struct{}{}
		} else {
			seen6[parsed] = struct{}{}
		}
	}
	return sortedAddrs(seen4), sortedAddrs(seen6), nil
}

// InterfaceAddress pairs one globally routable host IP with its interface name.
type InterfaceAddress struct {
	Interface string
	Address   string
}

// CollectInterfaceAddresses returns globally routable unicast addresses paired
// with their active non-loopback host interface name.
func CollectInterfaceAddresses(
	ifaces []net.Interface,
	addrsOf func(net.Interface) ([]net.Addr, error),
) []InterfaceAddress {
	seen := make(map[netip.Addr]string)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := strings.TrimSpace(iface.Name)
		if name == "" || len(name) > 64 {
			continue
		}
		addrs, err := addrsOf(iface)
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			default:
				continue
			}
			parsed, parseErr := netip.ParseAddr(ip.String())
			if parseErr != nil {
				continue
			}
			parsed = parsed.Unmap()
			if !globallyRoutable(parsed) {
				continue
			}
			if _, exists := seen[parsed]; !exists {
				seen[parsed] = name
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	addrs := make([]netip.Addr, 0, len(seen))
	for addr := range seen {
		addrs = append(addrs, addr)
	}
	sort.Slice(addrs, func(i, j int) bool {
		return addrs[i].Compare(addrs[j]) < 0
	})
	out := make([]InterfaceAddress, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, InterfaceAddress{
			Interface: seen[addr],
			Address:   addr.String(),
		})
	}
	return out
}

// SystemInterfaceAddresses collects globally routable host addresses paired
// with their Linux/OS network interface names.
func SystemInterfaceAddresses() []InterfaceAddress {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return CollectInterfaceAddresses(ifaces, func(iface net.Interface) ([]net.Addr, error) {
		return iface.Addrs()
	})
}

// SystemAddresses collects addresses from the host's network interfaces.
func SystemAddresses() (v4, v6 []string) {
	v4, v6, err := CollectAddresses(net.InterfaceAddrs)
	if err != nil {
		return nil, nil
	}
	return v4, v6
}

func sortedAddrs(set map[netip.Addr]struct{}) []string {
	if len(set) == 0 {
		return nil
	}
	addrs := make([]netip.Addr, 0, len(set))
	for addr := range set {
		addrs = append(addrs, addr)
	}
	sort.Slice(addrs, func(i, j int) bool {
		return addrs[i].Compare(addrs[j]) < 0
	})
	out := make([]string, len(addrs))
	for i, addr := range addrs {
		out[i] = addr.String()
	}
	return out
}
