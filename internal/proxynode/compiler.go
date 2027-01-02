package proxynode

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"

	"github.com/masterauguste/theatropolis/internal/pool"
	"github.com/masterauguste/theatropolis/internal/singbox"
)

type AddressResolver interface {
	AgentAddressForFamily(agentID string, family pool.Family) (string, bool)
}

type bindAddressResolver interface {
	BindAddress(agentID, publicIP string) string
}

type pinnedAddressResolver interface {
	ResolvePinnedAddress(agentID, pinnedIP string) pool.PinnedAddressResolution
}

func resolveLocalBindAddress(resolver AddressResolver, agentID, addr string) string {
	if addr == "" || addr == "::" || addr == "0.0.0.0" {
		return addr
	}
	if binder, ok := resolver.(bindAddressResolver); ok && binder != nil {
		if local := binder.BindAddress(agentID, addr); local != "" {
			return local
		}
	}
	return addr
}

func resolvePinnedAddress(resolver AddressResolver, agentID, pinnedIP string) pool.PinnedAddressResolution {
	pinnedIP = strings.TrimSpace(pinnedIP)
	if pinnedIP == "" {
		return pool.PinnedAddressResolution{}
	}
	if pinned, ok := resolver.(pinnedAddressResolver); ok && pinned != nil {
		return pinned.ResolvePinnedAddress(agentID, pinnedIP)
	}
	return pool.PinnedAddressResolution{
		Known:     false,
		Available: true,
		PublicIP:  pinnedIP,
		BindIP:    resolveLocalBindAddress(resolver, agentID, pinnedIP),
	}
}

// resolveEffectiveEndpoint reconciles pinned ListenV4/ListenV6 addresses
// against the agent's live interface/reflected addresses:
//   - If a 1:1 NAT local interface IP kept its local bind while its reflected
//     public IP changed, PublicIP updates to the new reflected public IP (while
//     BindAddress still resolves to the exact same local NAT interface IP).
//   - If a pinned listen IP disappeared completely, only that broken family
//     falls back to the agent's current primary address for that family (or
//     clears to "::" if no address of that family remains).
func resolveEffectiveEndpoint(agentID string, endpoint Endpoint, resolver AddressResolver) Endpoint {
	if endpoint.Protocol == ProtocolReverseWireGuard || (endpoint.ListenV4 == "" && endpoint.ListenV6 == "") {
		return endpoint
	}
	next := endpoint
	if endpoint.ListenV4 != "" {
		res := resolvePinnedAddress(resolver, agentID, endpoint.ListenV4)
		if res.Available {
			next.ListenV4 = res.PublicIP
		} else if fallbackV4, ok := resolver.AgentAddressForFamily(agentID, pool.FamilyIPv4); ok {
			next.ListenV4 = fallbackV4
		} else {
			next.ListenV4 = ""
		}
	}
	if endpoint.ListenV6 != "" {
		res := resolvePinnedAddress(resolver, agentID, endpoint.ListenV6)
		if res.Available {
			next.ListenV6 = res.PublicIP
		} else if fallbackV6, ok := resolver.AgentAddressForFamily(agentID, pool.FamilyIPv6); ok {
			next.ListenV6 = fallbackV6
		} else {
			next.ListenV6 = ""
		}
	}
	switch {
	case next.ListenV4 != "" && next.ListenV6 == "":
		next.Listen = next.ListenV4
	case next.ListenV6 != "" && next.ListenV4 == "":
		next.Listen = next.ListenV6
	default:
		next.Listen = "::"
	}
	return next
}

func resolveEffectivePinnedEndpoints(state *State, resolver AddressResolver) {
	for nodeIndex := range state.ProxyNodes {
		node := &state.ProxyNodes[nodeIndex]
		hopAgents := make(map[string]string, len(node.Hops))
		for _, hop := range node.Hops {
			hopAgents[hop.ID] = hop.AgentID
		}
		if rootAgent := hopAgents[node.Entrance.HopID]; rootAgent != "" {
			node.Entrance.Endpoint = resolveEffectiveEndpoint(rootAgent, node.Entrance.Endpoint, resolver)
		}
		for linkIndex := range node.Links {
			link := &node.Links[linkIndex]
			if childAgent := hopAgents[link.ChildHopID]; childAgent != "" {
				link.Endpoint = resolveEffectiveEndpoint(childAgent, link.Endpoint, resolver)
			}
		}
	}
}

// ErrAgentAddressUnavailable marks a topology which is structurally valid but
// cannot yet be rendered because a relay destination has no routable address.
// Callers may keep that topology as a pending desired revision and retry after
// the Agent reports or probes an address.
var ErrAgentAddressUnavailable = errors.New("Proxy Node Agent address is unavailable")

// AgentAddressUnavailableError identifies the exact relay whose destination
// address is temporarily unavailable. It deliberately carries stable entity
// IDs in addition to the operator-facing diagnostic so retry classification
// never depends on matching error text.
type AgentAddressUnavailableError struct {
	ProxyNodeID   string
	ProxyNodeName string
	LinkID        string
	AgentID       string
	Family        pool.Family
}

func (e *AgentAddressUnavailableError) Error() string {
	return fmt.Sprintf(
		"Link %q in Proxy Node %q has no routable %s address for Agent %q",
		e.LinkID,
		e.ProxyNodeName,
		e.Family.String(),
		e.AgentID,
	)
}

func (e *AgentAddressUnavailableError) Unwrap() error {
	return ErrAgentAddressUnavailable
}

type CompileResult struct {
	Configs    map[string][]byte
	AgentDepth map[string]int
}

type renderUser struct {
	Name   string
	Secret string
}

type ingressCandidate struct {
	node           *ProxyNode
	hop            *Hop
	endpoint       Endpoint
	users          []renderUser
	link           *Link
	inboundTags    []string
	routeByInbound bool
}

type listenerBinding struct {
	tag    string
	listen string
}

type listenerGroup struct {
	agentID    string
	key        string
	socket     string
	endpoint   Endpoint
	tag        string
	bindings   []listenerBinding
	candidates []*ingressCandidate
}

type agentRender struct {
	extraInbounds        []map[string]any
	endpoints            []map[string]any
	agentID              string
	groups               []*listenerGroup
	outbounds            []map[string]any
	directOutbounds      map[string]bool
	rules                []map[string]any
	ruleSets             map[string]map[string]any
	certificateProviders []map[string]any
}

func Compile(state State, resolver AddressResolver) (CompileResult, error) {
	if resolver == nil {
		return CompileResult{}, errors.New("Proxy Node compiler requires an address resolver")
	}
	state = cloneState(state)
	if err := validateState(state); err != nil {
		return CompileResult{}, err
	}
	resolveEffectivePinnedEndpoints(&state, resolver)
	if _, err := reconcileSharedListenerSecrets(&state, nil); err != nil {
		return CompileResult{}, fmt.Errorf("reconcile shared listeners: %w", err)
	}
	if err := validateListenerLayout(&state); err != nil {
		return CompileResult{}, err
	}
	if err := validateReverseSocketLayout(state); err != nil {
		return CompileResult{}, err
	}
	byAgent := make(map[string]*agentRender)
	depths := make(map[string]int)
	allCandidates := make([]*ingressCandidate, 0)

	for nodeIndex := range state.ProxyNodes {
		node := &state.ProxyNodes[nodeIndex]
		hops := make(map[string]*Hop, len(node.Hops))
		for hopIndex := range node.Hops {
			hop := &node.Hops[hopIndex]
			hops[hop.ID] = hop
			ensureAgentRender(byAgent, hop.AgentID)
		}
		depthByHop := topologyDepths(*node)
		for hopID, depth := range depthByHop {
			hop := hops[hopID]
			if depth > depths[hop.AgentID] {
				depths[hop.AgentID] = depth
			}
		}

		root := hops[node.Entrance.HopID]
		rootUsers := make([]renderUser, 0, len(node.Memberships))
		for _, membership := range node.Memberships {
			if membership.DisabledReason != MembershipEnabled {
				continue
			}
			label := AuthenticatedUserLabel(membership.ID)
			rootUsers = append(rootUsers, renderUser{Name: label, Secret: membership.Credential.Secret})
		}
		allCandidates = append(allCandidates, &ingressCandidate{
			node: node, hop: root, endpoint: node.Entrance.Endpoint,
			users: rootUsers,
		})
		for linkIndex := range node.Links {
			link := &node.Links[linkIndex]
			child := hops[link.ChildHopID]
			label := linkUserLabel(link.ID)
			endpoint := link.Endpoint
			if endpoint.Protocol == ProtocolReverseWireGuard {
				endpoint.Listen = "::1"
				endpoint.ListenPort = link.WireGuard.SOCKSPort
			}
			allCandidates = append(allCandidates, &ingressCandidate{
				node: node, hop: child, endpoint: endpoint, link: link,
				users: []renderUser{{Name: label, Secret: link.Credential.Secret}},
			})
		}
	}

	if err := groupListeners(byAgent, allCandidates, resolver); err != nil {
		return CompileResult{}, err
	}
	for _, candidate := range allCandidates {
		render := byAgent[candidate.hop.AgentID]
		if err := renderHopRules(render, candidate, resolver); err != nil {
			return CompileResult{}, err
		}
	}
	for nodeIndex := range state.ProxyNodes {
		node := &state.ProxyNodes[nodeIndex]
		hops := make(map[string]Hop, len(node.Hops))
		for _, hop := range node.Hops {
			hops[hop.ID] = hop
		}
		for _, link := range node.Links {
			parent := hops[link.ParentHopID]
			child := hops[link.ChildHopID]
			if link.Endpoint.Protocol == ProtocolReverseWireGuard {
				if err := renderReverseLink(*node, link, parent, child, resolver, byAgent); err != nil {
					return CompileResult{}, err
				}
				continue
			}
			outbounds, err := renderLinkOutbounds(*node, link, parent.AgentID, child, resolver)
			if err != nil {
				return CompileResult{}, err
			}
			byAgent[parent.AgentID].outbounds = append(byAgent[parent.AgentID].outbounds, outbounds...)
		}
	}

	result := CompileResult{Configs: make(map[string][]byte, len(byAgent)), AgentDepth: depths}
	agents := make([]string, 0, len(byAgent))
	for agentID := range byAgent {
		agents = append(agents, agentID)
	}
	sort.Strings(agents)
	for _, agentID := range agents {
		config, err := renderAgentConfig(byAgent[agentID])
		if err != nil {
			return CompileResult{}, fmt.Errorf("render Agent %q: %w", agentID, err)
		}
		result.Configs[agentID] = config
	}
	return result, nil
}

// CompileTopology renders the draft routing/listener plane without any end
// users. Link credentials remain because they belong to topology. This view is
// used for previews and topology comparison; compileTopologyDeployment adds a
// fresh live-user snapshot when constructing a restart payload.
func CompileTopology(state State, resolver AddressResolver) (CompileResult, error) {
	state = cloneState(state)
	for index := range state.ProxyNodes {
		state.ProxyNodes[index].Memberships = []Membership{}
	}
	state.PlanSubscriptions = nil
	return Compile(state, resolver)
}

// compileTopologyDeployment renders the draft topology with a fresh snapshot
// of the live user plane. A topology change may require a sing-box restart, so
// omitting users from the actual payload would temporarily revoke every user.
// Pending credentials are used only when the draft changes the entrance's
// credential shape; MarkTopologyApplied promotes them after every Agent has
// accepted the topology.
func compileTopologyDeployment(state State, resolver AddressResolver) (CompileResult, error) {
	state = cloneState(state)
	for nodeIndex := range state.ProxyNodes {
		for membershipIndex := range state.ProxyNodes[nodeIndex].Memberships {
			membership := &state.ProxyNodes[nodeIndex].Memberships[membershipIndex]
			if membership.PendingCredential != nil {
				membership.Credential = *membership.PendingCredential
				membership.PendingCredential = nil
			}
		}
	}
	return Compile(state, resolver)
}

// CompileAppliedUsers renders the latest live memberships onto only the last
// successfully applied topology. Draft Links, routing Rules, listener fields,
// and Link credentials can therefore never leak into an automatic user sync.
func CompileAppliedUsers(state State, resolver AddressResolver) (CompileResult, error) {
	cloned := cloneState(state)
	liveNodes := make(map[string]ProxyNode, len(cloned.ProxyNodes))
	for _, node := range cloned.ProxyNodes {
		liveNodes[node.ID] = node
	}
	applied := topologySnapshot(cloned.AppliedProxyNodes)
	appliedLiveIDs := make(map[string]bool, len(applied))
	for index := range applied {
		live, exists := liveNodes[applied[index].ID]
		if !exists {
			continue
		}
		appliedLiveIDs[applied[index].ID] = true
		applied[index].Memberships = make([]Membership, len(live.Memberships))
		for membershipIndex, membership := range live.Memberships {
			membership.PendingCredential = nil
			applied[index].Memberships[membershipIndex] = membership
		}
	}
	filteredPlans := make([]Plan, 0, len(cloned.Plans))
	for _, plan := range cloned.Plans {
		filteredNodes := make([]PlanNode, 0, len(plan.Nodes))
		for _, pn := range plan.Nodes {
			if appliedLiveIDs[pn.ProxyNodeID] {
				filteredNodes = append(filteredNodes, pn)
			}
		}
		plan.Nodes = filteredNodes
		filteredPlans = append(filteredPlans, plan)
	}
	compiledState := State{
		Revision:          cloned.AppliedRevision,
		UserRevision:      max(cloned.UserRevision, 1),
		AppliedRevision:   cloned.AppliedRevision,
		Users:             cloned.Users,
		Plans:             filteredPlans,
		PlanSubscriptions: cloned.PlanSubscriptions,
		ReverseOnlyAgents: cloned.ReverseOnlyAgents,
		ProxyNodes:        applied,
		AppliedProxyNodes: topologySnapshot(applied),
	}
	return Compile(compiledState, resolver)
}

func compileAppliedTopology(state State, resolver AddressResolver) (CompileResult, error) {
	return CompileAppliedUsers(state, resolver)
}

func directDomainResolver() map[string]any {
	return map[string]any{
		"server":   "tp-local-dns",
		"strategy": "prefer_ipv4",
	}
}

func ensureAgentRender(rendered map[string]*agentRender, agentID string) *agentRender {
	if rendered[agentID] == nil {
		rendered[agentID] = &agentRender{
			agentID: agentID,
			outbounds: []map[string]any{
				{"type": "direct", "tag": "tp-direct", "domain_resolver": directDomainResolver()},
				{"type": "block", "tag": "tp-reject"},
			},
			directOutbounds: map[string]bool{"tp-direct": true},
			ruleSets:        make(map[string]map[string]any),
		}
	}
	return rendered[agentID]
}

func directOutboundTagForHop(render *agentRender, hop *Hop, resolver AddressResolver) string {
	if hop == nil || (hop.OutboundV4 == "" && hop.OutboundV6 == "") {
		return "tp-direct"
	}
	var bindV4, bindV6 string
	if hop.OutboundV4 != "" {
		if res := resolvePinnedAddress(resolver, hop.AgentID, hop.OutboundV4); res.Available {
			bindV4 = res.BindIP
		}
	}
	if hop.OutboundV6 != "" {
		if res := resolvePinnedAddress(resolver, hop.AgentID, hop.OutboundV6); res.Available {
			bindV6 = res.BindIP
		}
	}
	if bindV4 == "" && bindV6 == "" {
		return "tp-direct"
	}
	tag := "tp-direct-" + shortDigest(bindV4+"|"+bindV6)
	if !render.directOutbounds[tag] {
		outbound := map[string]any{
			"type":            "direct",
			"tag":             tag,
			"domain_resolver": directDomainResolver(),
		}
		if bindV4 != "" {
			outbound["inet4_bind_address"] = bindV4
		}
		if bindV6 != "" {
			outbound["inet6_bind_address"] = bindV6
		}
		render.outbounds = append(render.outbounds, outbound)
		render.directOutbounds[tag] = true
	}
	return tag
}

func resolveListenerBindings(baseTag, agentID string, endpoint Endpoint, resolver AddressResolver) []listenerBinding {
	addrs := EndpointListenAddresses(endpoint)
	if len(addrs) <= 1 {
		listen := endpoint.Listen
		if len(addrs) == 1 {
			listen = resolveLocalBindAddress(resolver, agentID, addrs[0])
		}
		return []listenerBinding{{tag: baseTag, listen: listen}}
	}
	result := make([]listenerBinding, 0, len(addrs))
	for _, addr := range addrs {
		parsed, err := netip.ParseAddr(addr)
		suffix := "-v6"
		if err == nil && parsed.Unmap().Is4() {
			suffix = "-v4"
		}
		result = append(result, listenerBinding{
			tag:    baseTag + suffix,
			listen: resolveLocalBindAddress(resolver, agentID, addr),
		})
	}
	return result
}

func groupListeners(byAgent map[string]*agentRender, candidates []*ingressCandidate, resolver AddressResolver) error {
	groups := make(map[string]*listenerGroup)
	portClaims := make(map[string][]claimedListener)
	for _, candidate := range candidates {
		key, socket, err := listenerKeys(candidate.hop.AgentID, candidate.endpoint)
		if err != nil {
			return err
		}
		checkEndpoint := candidate.endpoint
		if checkEndpoint.Protocol == ProtocolReverseWireGuard {
			checkEndpoint.Protocol = ProtocolAnyTLS // SOCKS claims TCP; public WG claims UDP on the parent.
		}
		claims, err := listenerPortClaims(candidate.hop.AgentID, checkEndpoint)
		if err != nil {
			return err
		}
		for _, claim := range claims {
			for _, existing := range portClaims[claim] {
				if existing.key != key && endpointAddressesOverlap(existing.endpoint, checkEndpoint) {
					return fmt.Errorf("Agent %q has incompatible logical inbounds on %s (%s)", candidate.hop.AgentID, socket, claim)
				}
			}
			portClaims[claim] = append(portClaims[claim], claimedListener{key: key, endpoint: checkEndpoint})
		}
		group := groups[key]
		if group == nil {
			baseTag := "tp-in-" + shortDigest(key)
			group = &listenerGroup{
				agentID:  candidate.hop.AgentID,
				key:      key,
				socket:   socket,
				endpoint: candidate.endpoint,
				tag:      baseTag,
				bindings: resolveListenerBindings(baseTag, candidate.hop.AgentID, candidate.endpoint, resolver),
			}
			groups[key] = group
			byAgent[candidate.hop.AgentID].groups = append(byAgent[candidate.hop.AgentID].groups, group)
		}
		for _, user := range candidate.users {
			for _, existingCandidate := range group.candidates {
				for _, existing := range existingCandidate.users {
					if existing.Name == user.Name || existing.Secret == user.Secret {
						return fmt.Errorf("combined listener %s has duplicate user identity or credential", socket)
					}
				}
			}
		}
		tags := make([]string, 0, len(group.bindings)*2)
		for _, binding := range group.bindings {
			tags = append(tags, binding.tag)
			if group.endpoint.Protocol == ProtocolSmart {
				tags = append(tags, binding.tag+"-udp")
			}
		}
		candidate.inboundTags = tags
		group.candidates = append(group.candidates, candidate)
	}
	for _, render := range byAgent {
		sort.Slice(render.groups, func(left, right int) bool { return render.groups[left].key < render.groups[right].key })
		for _, group := range render.groups {
			if len(group.candidates) == 1 {
				group.candidates[0].routeByInbound = true
			}
		}
	}
	return nil
}

func renderAgentConfig(render *agentRender) ([]byte, error) {
	inbounds := make([]map[string]any, 0, len(render.groups))
	for _, group := range render.groups {
		groupInbounds, provider, err := renderListenerBindings(group)
		if err != nil {
			return nil, err
		}
		inbounds = append(inbounds, groupInbounds...)
		if provider != nil {
			render.certificateProviders = append(render.certificateProviders, provider)
		}
	}
	inbounds = append(inbounds, render.extraInbounds...)
	rules := insertRequiredRouteActions(render.rules)
	ruleSetTags := make([]string, 0, len(render.ruleSets))
	for tag := range render.ruleSets {
		ruleSetTags = append(ruleSetTags, tag)
	}
	sort.Strings(ruleSetTags)
	ruleSets := make([]map[string]any, 0, len(ruleSetTags))
	for _, tag := range ruleSetTags {
		ruleSets = append(ruleSets, render.ruleSets[tag])
	}
	route := map[string]any{
		"rules":                   rules,
		"final":                   "tp-reject",
		"default_domain_resolver": "tp-local-dns",
	}
	if len(ruleSets) > 0 {
		route["rule_set"] = ruleSets
		route["default_http_client"] = "tp-rule-set-http"
	}
	config := map[string]any{
		"dns": map[string]any{
			"strategy": "prefer_ipv4",
			"servers": []map[string]any{{
				"type": "local", "tag": "tp-local-dns",
			}},
		},
		"inbounds":  inbounds,
		"outbounds": render.outbounds,
		"route":     route,
	}
	if len(ruleSets) > 0 {
		config["http_clients"] = []map[string]any{{
			"tag":    "tp-rule-set-http",
			"detour": "tp-direct",
		}}
	}
	if len(render.endpoints) > 0 {
		config["endpoints"] = render.endpoints
	}
	if len(render.groups) > 0 {
		servers := make(map[string]string, len(render.groups))
		for _, group := range render.groups {
			if group.endpoint.Protocol == ProtocolReverseWireGuard {
				continue
			}
			for _, binding := range group.bindings {
				servers["/"+binding.tag] = binding.tag
				if group.endpoint.Protocol == ProtocolSmart {
					servers["/"+binding.tag+"-udp"] = binding.tag + "-udp"
				}
			}
		}
		if len(servers) > 0 {
			config["services"] = []map[string]any{{
				"type": "ssm-api", "tag": singbox.ManagedUserAPIServiceTag,
				"listen": "127.0.0.1", "listen_port": singbox.ManagedUserAPIListenPort,
				"servers": servers,
			}}
		}
	}
	if len(render.certificateProviders) > 0 {
		config["certificate_providers"] = render.certificateProviders
	}
	encoded, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(encoded, '\n'), nil
}

func renderListenerBindings(group *listenerGroup) ([]map[string]any, map[string]any, error) {
	bindings := group.bindings
	if len(bindings) == 0 {
		bindings = []listenerBinding{{tag: group.tag, listen: group.endpoint.Listen}}
	}
	inbounds := make([]map[string]any, 0, len(bindings)*2)
	var provider map[string]any
	for _, binding := range bindings {
		rendered, certProvider, err := renderListenerInbounds(group, binding)
		if err != nil {
			return nil, nil, err
		}
		inbounds = append(inbounds, rendered...)
		if provider == nil && certProvider != nil {
			provider = certProvider
		}
	}
	return inbounds, provider, nil
}

func renderListenerInbounds(group *listenerGroup, binding listenerBinding) ([]map[string]any, map[string]any, error) {
	if group.endpoint.Protocol != ProtocolSmart {
		inbound, provider, err := renderListener(group, binding)
		if err != nil {
			return nil, nil, err
		}
		return []map[string]any{inbound}, provider, nil
	}
	users := sortedListenerUsers(group)
	endpoint := group.endpoint
	tls, provider := renderInboundTLS(group)
	tcpInbound := map[string]any{
		"type":                    ProtocolAnyTLS,
		"tag":                     binding.tag,
		"listen":                  binding.listen,
		"listen_port":             endpoint.ListenPort,
		"tcp_keep_alive":          "30s",
		"tcp_keep_alive_interval": "15s",
		"users":                   users,
		"tls":                     tls,
	}
	udpUsers := make([]map[string]any, len(users))
	for index, user := range users {
		udpUsers[index] = map[string]any{"name": user["name"], "password": user["password"]}
	}
	udpInbound := map[string]any{
		"type":        ProtocolShadowsocks,
		"tag":         binding.tag + "-udp",
		"listen":      binding.listen,
		"listen_port": endpoint.ListenPort,
		"network":     "udp",
		"method":      endpoint.Method,
		"password":    endpoint.ServerKey,
		"users":       udpUsers,
	}
	if len(udpUsers) == 0 {
		udpInbound["managed"] = true
	}
	return []map[string]any{tcpInbound, udpInbound}, provider, nil
}

func sortedListenerUsers(group *listenerGroup) []map[string]any {
	users := make([]map[string]any, 0)
	for _, candidate := range group.candidates {
		for _, user := range candidate.users {
			users = append(users, map[string]any{"name": user.Name, "password": user.Secret})
		}
	}
	sort.Slice(users, func(left, right int) bool { return users[left]["name"].(string) < users[right]["name"].(string) })
	return users
}

func renderListener(group *listenerGroup, binding listenerBinding) (map[string]any, map[string]any, error) {
	users := sortedListenerUsers(group)
	endpoint := group.endpoint
	inbound := map[string]any{
		"type":        endpoint.Protocol,
		"tag":         binding.tag,
		"listen":      binding.listen,
		"listen_port": endpoint.ListenPort,
		"users":       users,
	}
	var provider map[string]any
	switch endpoint.Protocol {
	case ProtocolReverseWireGuard:
		inbound["type"] = "socks"
		inbound["users"] = []map[string]any{}
		for _, user := range users {
			inbound["users"] = append(inbound["users"].([]map[string]any), map[string]any{"username": user["name"], "password": user["password"]})
		}
	case ProtocolShadowsocks:
		inbound["method"] = endpoint.Method
		inbound["password"] = endpoint.ServerKey
		if len(users) == 0 {
			// Upstream selects its API-capable multi-user implementation for an
			// empty Shadowsocks listener only when managed mode is explicit.
			// Once the first desired user exists the users array selects the same
			// implementation and this flag must be omitted.
			inbound["managed"] = true
		}
		if multiplex := renderInboundMultiplex(listenerMultiplex(group)); multiplex != nil {
			inbound["multiplex"] = multiplex
			inbound["tcp_keep_alive"] = "30s"
			inbound["tcp_keep_alive_interval"] = "15s"
		}
	case ProtocolAnyTLS, ProtocolHysteria2:
		tls, certificateProvider := renderInboundTLS(group)
		inbound["tls"] = tls
		provider = certificateProvider
		if endpoint.Protocol == ProtocolHysteria2 {
			inbound["bbr_profile"] = "aggressive"
			if endpoint.UpMbps > 0 {
				inbound["up_mbps"] = endpoint.UpMbps
			}
			if endpoint.DownMbps > 0 {
				inbound["down_mbps"] = endpoint.DownMbps
			}
			if endpoint.ObfsType != "" {
				inbound["obfs"] = map[string]any{"type": endpoint.ObfsType, "password": endpoint.ObfsSecret}
			}
		}
	default:
		return nil, nil, errors.New("unsupported listener protocol")
	}
	return inbound, provider, nil
}

// listenerMultiplex enables inbound support when any logical Link attached to
// the shared listener requests it. Each parent outbound still decides
// independently whether to send multiplexed sessions.
func listenerMultiplex(group *listenerGroup) *MultiplexConfig {
	for _, candidate := range group.candidates {
		if candidate.endpoint.Multiplex == nil {
			continue
		}
		config := *candidate.endpoint.Multiplex
		if config.Brutal != nil {
			brutal := *config.Brutal
			config.Brutal = &brutal
		}
		return &config
	}
	return nil
}

func renderInboundTLS(group *listenerGroup) (map[string]any, map[string]any) {
	config := group.endpoint.TLS
	switch config.Mode {
	case TLSModeACME:
		tag := "tp-acme-" + shortDigest(group.key)
		return map[string]any{"enabled": true, "certificate_provider": tag}, map[string]any{
			"type": "acme", "tag": tag, "domain": []string{config.ServerName},
			"email": config.Email, "provider": "letsencrypt", "disable_tls_alpn_challenge": true,
		}
	case TLSModeSelfSigned:
		base := "certificates/theatropolis-self-signed/" + shortDigest(group.key)
		return map[string]any{
			"enabled": true, "server_name": config.ServerName,
			"certificate_path": base + "/certificate.pem", "key_path": base + "/private-key.pem",
		}, nil
	default:
		return map[string]any{
			"enabled": true, "certificate_path": config.CertificatePath, "key_path": config.KeyPath,
		}, nil
	}
}

func renderHopRules(render *agentRender, candidate *ingressCandidate, resolver AddressResolver) error {
	allLabels := make([]string, 0, len(candidate.users))
	for _, user := range candidate.users {
		allLabels = append(allLabels, user.Name)
	}
	links := make([]*Link, 0)
	for index := range candidate.node.Links {
		link := &candidate.node.Links[index]
		if link.ParentHopID == candidate.hop.ID {
			links = append(links, link)
		}
	}
	sort.Slice(links, func(left, right int) bool { return links[left].Order < links[right].Order })
	type routedRule struct {
		link        *Link
		localAction TargetType
		rule        Rule
	}
	rules := make([]routedRule, 0)
	for _, link := range links {
		for _, rule := range link.Rules {
			rules = append(rules, routedRule{link: link, rule: rule})
		}
	}
	for index := range candidate.node.BlockBranches {
		branch := &candidate.node.BlockBranches[index]
		if branch.ParentHopID == candidate.hop.ID {
			rules = append(rules, routedRule{localAction: branch.EffectiveAction(), rule: branch.Rule})
		}
	}
	sort.SliceStable(rules, func(left, right int) bool { return rules[left].rule.Order < rules[right].rule.Order })
	for _, route := range rules {
		if len(allLabels) == 0 && !candidate.routeByInbound {
			continue
		}
		rendered := map[string]any{"inbound": append([]string(nil), candidate.inboundTags...)}
		if !candidate.routeByInbound {
			rendered["auth_user"] = allLabels
		}
		if err := renderRuleMatch(render, candidate.node, route.rule, rendered); err != nil {
			return err
		}
		switch route.localAction {
		case TargetReject:
			rendered["action"] = "reject"
			render.rules = append(render.rules, rendered)
		case TargetDirect:
			rendered["action"] = "route"
			rendered["outbound"] = directOutboundTagForHop(render, candidate.hop, resolver)
			render.rules = append(render.rules, rendered)
		default:
			appendLinkRouteRules(render, rendered, route.link, &route.rule)
		}
	}
	for _, link := range links {
		if link.Fallback && (len(allLabels) > 0 || candidate.routeByInbound) {
			fallback := map[string]any{
				"inbound": append([]string(nil), candidate.inboundTags...),
			}
			if !candidate.routeByInbound {
				fallback["auth_user"] = allLabels
			}
			appendLinkRouteRules(render, fallback, link, nil)
			break
		}
	}
	if len(allLabels) > 0 || candidate.routeByInbound {
		final := map[string]any{"inbound": append([]string(nil), candidate.inboundTags...)}
		if !candidate.routeByInbound {
			final["auth_user"] = allLabels
		}
		applyTarget(final, candidate.hop.Final, directOutboundTagForHop(render, candidate.hop, resolver))
		render.rules = append(render.rules, final)
	}
	return nil
}

func renderRuleMatch(render *agentRender, node *ProxyNode, rule Rule, output map[string]any) error {
	switch rule.Match {
	case MatchNone:
		return nil
	case MatchGeosite, MatchGeoIP:
		prefix := string(rule.Match)
		tags := make([]string, 0, len(rule.Values))
		for _, value := range rule.Values {
			tag := prefix + "-" + value
			tags = append(tags, tag)
			render.ruleSets[tag] = map[string]any{
				"type": "remote", "format": "binary", "tag": tag,
				"url":             fmt.Sprintf("https://raw.githubusercontent.com/SagerNet/sing-%s/rule-set/%s.srs", prefix, tag),
				"update_interval": "1d",
			}
		}
		output["rule_set"] = tags
	case MatchRuleSet:
		tags := make([]string, 0, len(rule.Values))
		for _, value := range rule.Values {
			custom, exists := customRuleSet(*node, value)
			if !exists {
				return fmt.Errorf("Proxy Node %q references undefined custom Rule Set %q", node.Name, value)
			}
			tag := "tp-rs-" + shortID(node.ID) + "-" + custom.Tag
			tags = append(tags, tag)
			render.ruleSets[tag] = map[string]any{
				"type": "remote", "format": custom.Format, "tag": tag,
				"url": custom.URL, "update_interval": custom.UpdateInterval,
			}
		}
		output["rule_set"] = tags
	default:
		output[string(rule.Match)] = rule.Values
	}
	return nil
}

type routeMetadataNeeds struct {
	sniff   bool
	resolve bool
}

// insertRequiredRouteActions delays metadata work until the first rule that
// needs it. A final rule before that point can therefore route a connection
// without paying for protocol sniffing or DNS resolution. The actions are
// global and need to run only once because sing-box retains both the original
// destination domain and any resolved destination addresses in route metadata.
func insertRequiredRouteActions(rules []map[string]any) []map[string]any {
	normalized := make([]map[string]any, 0, len(rules)+2)
	seenSniff := false
	seenResolve := false
	for _, rule := range rules {
		needs := compiledRouteMetadataNeeds(rule)
		// Use the same ordering as sing-box's legacy-field migration when a
		// single rule can depend on both forms of metadata.
		if needs.resolve && !seenResolve {
			normalized = append(normalized, map[string]any{"action": "resolve"})
			seenResolve = true
		}
		if needs.sniff && !seenSniff {
			normalized = append(normalized, map[string]any{"action": "sniff"})
			seenSniff = true
		}
		normalized = append(normalized, rule)
	}
	return normalized
}

func compiledRouteMetadataNeeds(rule map[string]any) routeMetadataNeeds {
	needs := routeMetadataNeeds{}
	for _, field := range []string{"protocol", "client", "domain", "domain_suffix", "domain_keyword", "domain_regex"} {
		if _, exists := rule[field]; exists {
			needs.sniff = true
		}
	}
	for _, field := range []string{"ip_version", "ip_is_private", "ip_cidr", "geoip"} {
		if _, exists := rule[field]; exists {
			needs.resolve = true
		}
	}
	tags, _ := rule["rule_set"].([]string)
	for _, tag := range tags {
		switch {
		case strings.HasPrefix(tag, "geoip-"):
			needs.resolve = true
		case strings.HasPrefix(tag, "geosite-"):
			needs.sniff = true
		default:
			// The contents of a custom binary Rule Set are opaque to the
			// master, so prepare both metadata forms before evaluating it.
			needs.sniff = true
			needs.resolve = true
		}
	}
	return needs
}

func applyTarget(rule map[string]any, target Target, directTag string) {
	if target.Type == TargetReject {
		rule["action"] = "reject"
		return
	}
	rule["action"] = "route"
	if target.Type == TargetLink {
		rule["outbound"] = linkOutboundTag(target.LinkID)
	} else {
		if directTag == "" {
			directTag = "tp-direct"
		}
		rule["outbound"] = directTag
	}
}

func resolveEndpointDialAddress(endpoint Endpoint, agentID string, family pool.Family, resolver AddressResolver) (string, bool) {
	if endpoint.ListenV4 != "" || endpoint.ListenV6 != "" {
		switch family {
		case pool.FamilyIPv4:
			return endpoint.ListenV4, endpoint.ListenV4 != ""
		case pool.FamilyIPv6:
			return endpoint.ListenV6, endpoint.ListenV6 != ""
		default:
			if endpoint.ListenV4 != "" {
				return endpoint.ListenV4, true
			}
			return endpoint.ListenV6, endpoint.ListenV6 != ""
		}
	}
	return resolver.AgentAddressForFamily(agentID, family)
}

const (
	smartMinIdlePerUser = 10
	smartMinIdleFloor   = 10
	smartMinIdleCeiling = 512
)

func smartLinkMinIdleSession(node ProxyNode, link Link) int {
	if link.AppliedMinIdleSession > 0 {
		return link.AppliedMinIdleSession
	}
	activeUsers := make(map[string]struct{}, len(node.Memberships))
	for _, membership := range node.Memberships {
		if membership.DisabledReason == MembershipEnabled {
			activeUsers[membership.UserID] = struct{}{}
		}
	}
	sessions := len(activeUsers) * smartMinIdlePerUser
	if sessions < smartMinIdleFloor {
		sessions = smartMinIdleFloor
	}
	if sessions > smartMinIdleCeiling {
		sessions = smartMinIdleCeiling
	}
	return sessions
}

func linkUsesTCPOnlyMultiplex(link Link) bool {
	return link.Endpoint.Protocol == ProtocolShadowsocks &&
		link.Endpoint.Multiplex != nil &&
		link.Endpoint.Multiplex.Enabled
}

func linkUsesSplitTCPUDP(link Link) bool {
	return link.Endpoint.Protocol == ProtocolSmart || linkUsesTCPOnlyMultiplex(link)
}

func cloneRuleMap(rule map[string]any) map[string]any {
	cloned := make(map[string]any, len(rule)+2)
	for key, value := range rule {
		cloned[key] = value
	}
	return cloned
}

// appendLinkRouteRules routes traffic to a Link outbound. For Smart Links
// (AnyTLS TCP + Shadowsocks 2022 UDP) and Shadowsocks Links with smux enabled,
// splitting UDP onto a sibling outbound keeps UDP native (avoiding TCP-over-TCP
// head-of-line blocking) while TCP uses the pooled transport, without altering
// first-match rule priority.
func appendLinkRouteRules(render *agentRender, base map[string]any, link *Link, match *Rule) {
	if link == nil || !linkUsesSplitTCPUDP(*link) {
		base["action"] = "route"
		base["outbound"] = linkOutboundTag(link.ID)
		render.rules = append(render.rules, base)
		return
	}
	if match != nil && match.Match == MatchNetwork {
		hasTCP := false
		hasUDP := false
		for _, value := range match.Values {
			switch strings.ToLower(strings.TrimSpace(value)) {
			case "tcp":
				hasTCP = true
			case "udp":
				hasUDP = true
			}
		}
		if hasUDP && !hasTCP {
			base["action"] = "route"
			base["outbound"] = linkUDPOutboundTag(link.ID)
			render.rules = append(render.rules, base)
			return
		}
		if hasTCP && !hasUDP {
			base["action"] = "route"
			base["outbound"] = linkOutboundTag(link.ID)
			render.rules = append(render.rules, base)
			return
		}
	}
	udpRule := cloneRuleMap(base)
	udpRule["network"] = []string{"udp"}
	udpRule["action"] = "route"
	udpRule["outbound"] = linkUDPOutboundTag(link.ID)
	tcpRule := cloneRuleMap(base)
	tcpRule["network"] = []string{"tcp"}
	tcpRule["action"] = "route"
	tcpRule["outbound"] = linkOutboundTag(link.ID)
	render.rules = append(render.rules, udpRule, tcpRule)
}

func renderLinkOutbounds(node ProxyNode, link Link, parentAgentID string, child Hop, resolver AddressResolver) ([]map[string]any, error) {
	if link.Endpoint.Protocol == ProtocolSmart {
		return renderSmartLinkOutbounds(node, link, parentAgentID, child, resolver)
	}
	outbound, err := renderLinkOutbound(node, link, parentAgentID, child, resolver)
	if err != nil {
		return nil, err
	}
	if !linkUsesTCPOnlyMultiplex(link) {
		return []map[string]any{outbound}, nil
	}
	outbound["network"] = "tcp"
	udpOutbound := cloneRuleMap(outbound)
	udpOutbound["tag"] = linkUDPOutboundTag(link.ID)
	udpOutbound["network"] = "udp"
	delete(udpOutbound, "multiplex")
	outbound["tcp_keep_alive"] = "30s"
	outbound["tcp_keep_alive_interval"] = "15s"
	return []map[string]any{outbound, udpOutbound}, nil
}

func renderSmartLinkOutbounds(node ProxyNode, link Link, parentAgentID string, child Hop, resolver AddressResolver) ([]map[string]any, error) {
	family, err := pool.ParseFamily(link.Endpoint.Family)
	if err != nil {
		return nil, err
	}
	address, ok := resolveEndpointDialAddress(link.Endpoint, child.AgentID, family, resolver)
	if !ok {
		return nil, &AgentAddressUnavailableError{
			ProxyNodeID: node.ID, ProxyNodeName: node.Name,
			LinkID: link.ID, AgentID: child.AgentID, Family: family,
		}
	}
	endpoint := link.Endpoint
	insecure := endpoint.TLS.Mode != TLSModeACME
	tcpOutbound := map[string]any{
		"type":                        ProtocolAnyTLS,
		"tag":                         linkOutboundTag(link.ID),
		"server":                      address,
		"server_port":                 endpoint.ListenPort,
		"password":                    link.Credential.Secret,
		"tcp_keep_alive":              "30s",
		"tcp_keep_alive_interval":     "15s",
		"idle_session_check_interval": "30s",
		"idle_session_timeout":        "5m",
		"min_idle_session":            smartLinkMinIdleSession(node, link),
		"tls": map[string]any{
			"enabled": true, "server_name": endpoint.TLS.ServerName, "insecure": insecure,
		},
	}
	udpOutbound := map[string]any{
		"type":        ProtocolShadowsocks,
		"tag":         linkUDPOutboundTag(link.ID),
		"server":      address,
		"server_port": endpoint.ListenPort,
		"network":     "udp",
		"method":      endpoint.Method,
		"password":    endpoint.ServerKey + ":" + link.Credential.Secret,
	}
	if link.SourceAddress != "" {
		if res := resolvePinnedAddress(resolver, parentAgentID, link.SourceAddress); res.Available && res.BindIP != "" {
			if parsed, parseErr := netip.ParseAddr(res.BindIP); parseErr == nil {
				parsed = parsed.Unmap()
				serverAddr, serverErr := netip.ParseAddr(address)
				if serverErr != nil || serverAddr.Unmap().Is4() == parsed.Is4() {
					if parsed.Is4() {
						tcpOutbound["inet4_bind_address"] = parsed.String()
						udpOutbound["inet4_bind_address"] = parsed.String()
					} else {
						tcpOutbound["inet6_bind_address"] = parsed.String()
						udpOutbound["inet6_bind_address"] = parsed.String()
					}
				}
			}
		}
	}
	return []map[string]any{tcpOutbound, udpOutbound}, nil
}

func renderLinkOutbound(node ProxyNode, link Link, parentAgentID string, child Hop, resolver AddressResolver) (map[string]any, error) {
	family, err := pool.ParseFamily(link.Endpoint.Family)
	if err != nil {
		return nil, err
	}
	address, ok := resolveEndpointDialAddress(link.Endpoint, child.AgentID, family, resolver)
	if !ok {
		return nil, &AgentAddressUnavailableError{
			ProxyNodeID: node.ID, ProxyNodeName: node.Name,
			LinkID: link.ID, AgentID: child.AgentID, Family: family,
		}
	}
	endpoint := link.Endpoint
	outbound := map[string]any{
		"type": endpoint.Protocol, "tag": linkOutboundTag(link.ID),
		"server": address, "server_port": endpoint.ListenPort,
	}
	if link.SourceAddress != "" {
		if res := resolvePinnedAddress(resolver, parentAgentID, link.SourceAddress); res.Available && res.BindIP != "" {
			if parsed, parseErr := netip.ParseAddr(res.BindIP); parseErr == nil {
				parsed = parsed.Unmap()
				serverAddr, serverErr := netip.ParseAddr(address)
				if serverErr != nil || serverAddr.Unmap().Is4() == parsed.Is4() {
					if parsed.Is4() {
						outbound["inet4_bind_address"] = parsed.String()
					} else {
						outbound["inet6_bind_address"] = parsed.String()
					}
				}
			}
		}
	}
	switch endpoint.Protocol {
	case ProtocolShadowsocks:
		outbound["method"] = endpoint.Method
		outbound["password"] = endpoint.ServerKey + ":" + link.Credential.Secret
		if multiplex := renderOutboundMultiplex(endpoint.Multiplex); multiplex != nil {
			outbound["multiplex"] = multiplex
		}
	case ProtocolAnyTLS, ProtocolHysteria2:
		outbound["password"] = link.Credential.Secret
		insecure := endpoint.TLS.Mode != TLSModeACME
		outbound["tls"] = map[string]any{
			"enabled": true, "server_name": endpoint.TLS.ServerName, "insecure": insecure,
		}
		if endpoint.Protocol == ProtocolHysteria2 {
			if endpoint.UpMbps > 0 {
				outbound["up_mbps"] = endpoint.UpMbps
			}
			if endpoint.DownMbps > 0 {
				outbound["down_mbps"] = endpoint.DownMbps
			}
			if endpoint.ObfsType != "" {
				outbound["obfs"] = map[string]any{"type": endpoint.ObfsType, "password": endpoint.ObfsSecret}
			}
		}
	default:
		return nil, errors.New("unsupported Link protocol")
	}
	return outbound, nil
}

func renderInboundMultiplex(config *MultiplexConfig) map[string]any {
	if config == nil {
		return nil
	}
	multiplex := map[string]any{"enabled": true}
	if config.Padding {
		multiplex["padding"] = true
	}
	if config.Brutal != nil {
		multiplex["brutal"] = map[string]any{
			"enabled": true, "up_mbps": config.Brutal.UpMbps, "down_mbps": config.Brutal.DownMbps,
		}
	}
	return multiplex
}

func renderOutboundMultiplex(config *MultiplexConfig) map[string]any {
	if config == nil || !config.Enabled {
		return nil
	}
	multiplex := renderInboundMultiplex(config)
	if multiplex != nil {
		// The protocol is selected by the dialing side. Set it explicitly so a
		// sing-box default change cannot silently alter managed relay Links.
		multiplex["protocol"] = "smux"
		// Relay Links keep a warm smux pool of up to 32 TCP connections with
		// min_streams=1 so concurrent TCP streams spread immediately across
		// pooled connections while UDP bypasses smux on a sibling outbound.
		// Render these defaults for every enabled Link so topologies created
		// before this policy receive them retroactively.
		multiplex["max_connections"] = 32
		multiplex["min_streams"] = 1
	}
	return multiplex
}

func topologyDepths(node ProxyNode) map[string]int {
	children := make(map[string][]string)
	for _, link := range node.Links {
		children[link.ParentHopID] = append(children[link.ParentHopID], link.ChildHopID)
	}
	depths := make(map[string]int, len(node.Hops))
	var visit func(string, int)
	visit = func(hopID string, depth int) {
		depths[hopID] = depth
		for _, child := range children[hopID] {
			visit(child, depth+1)
		}
	}
	visit(node.Entrance.HopID, 0)
	return depths
}

func customRuleSet(node ProxyNode, tag string) (CustomRuleSet, bool) {
	for _, ruleSet := range node.RuleSets {
		if ruleSet.Tag == tag {
			return ruleSet, true
		}
	}
	return CustomRuleSet{}, false
}

// AuthenticatedUserLabel is derived only from the immutable Membership ID.
// The complete ID is retained without truncation; the 12-character tail is a
// rolling-upgrade marker understood by Agents released before full IDs were
// embedded in managed-user labels.
func AuthenticatedUserLabel(membershipID string) string {
	return membershipID + "-m-" + shortID(membershipID)
}

// linkUserLabel follows the same rule for topology-owned relay credentials.
// Link users are not part of the managed end-user authority, but retaining the
// legacy tail lets saved pool references resolve across a rolling upgrade.
func linkUserLabel(linkID string) string {
	return linkID + "-link-l-" + shortID(linkID)
}

func linkOutboundTag(linkID string) string {
	return LinkOutboundTag(linkID)
}

// LinkOutboundTag is stable across compiler, telemetry, and UI processes.
func LinkOutboundTag(linkID string) string { return "tp-out-" + shortID(linkID) }

// linkUDPOutboundTag identifies the companion native-UDP outbound emitted for
// TCP-only smux Shadowsocks Links. It intentionally uses a distinct prefix from
// LinkOutboundTag so TCP Link latency probes do not double-probe the same Link.
func linkUDPOutboundTag(linkID string) string { return "tp-udp-out-" + shortID(linkID) }

func shortID(id string) string {
	if separator := strings.IndexByte(id, '_'); separator >= 0 {
		id = id[separator+1:]
	}
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func shortDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:8])
}
