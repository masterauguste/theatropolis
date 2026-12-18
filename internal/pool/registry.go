// Package pool tracks the fleet-wide outbound pool: shared manual outbounds,
// per-agent reachable addresses, and per-agent render state. It also derives
// pool entries from deployed agent configurations and renders logical configs
// containing theatropolis-pool-ref outbounds into concrete sing-box configs.
package pool

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	// MaxRegistryFileBytes caps the on-disk registry document.
	MaxRegistryFileBytes = 4 << 20
	// MaxManualOutboundBytes caps one stored manual outbound object.
	MaxManualOutboundBytes = 64 << 10
	// MaxAddressesPerFamily caps reported addresses per IP family per agent.
	MaxAddressesPerFamily = 8

	diskRegistryVersion = 1
)

var (
	ErrInvalidName       = errors.New("pool: invalid name")
	ErrInvalidOutbound   = errors.New("pool: invalid manual outbound")
	ErrInvalidRemark     = errors.New("pool: invalid manual remark")
	ErrManualNotFound    = errors.New("pool: manual outbound not found")
	ErrInvalidAddress    = errors.New("pool: invalid address")
	ErrInvalidDomain     = errors.New("pool: invalid subscription domain")
	ErrInvalidTLSAddress = errors.New("pool: invalid TLS address")
	ErrInvalidFamily     = errors.New("pool: invalid address family")
)

// Family identifies an IP address family, or FamilyAuto for the automatic
// family chain used by address resolution.
type Family int

const (
	// FamilyAuto resolves IPv4 first, then IPv6 (see AddressSourceForFamily).
	FamilyAuto Family = iota
	FamilyIPv4
	FamilyIPv6
)

// ParseFamily parses a family selector: "" and "auto" select FamilyAuto,
// "ipv4" and "ipv6" select the respective family.
func ParseFamily(value string) (Family, error) {
	switch strings.TrimSpace(value) {
	case "", "auto":
		return FamilyAuto, nil
	case "ipv4":
		return FamilyIPv4, nil
	case "ipv6":
		return FamilyIPv6, nil
	default:
		return FamilyAuto, ErrInvalidFamily
	}
}

func (f Family) String() string {
	switch f {
	case FamilyAuto:
		return "auto"
	case FamilyIPv4:
		return "ipv4"
	case FamilyIPv6:
		return "ipv6"
	default:
		return "unknown"
	}
}

// AddressSource identifies which address source won resolution.
type AddressSource int

const (
	SourceOverride AddressSource = iota
	SourceObserved
	SourceProbed
	SourceReported
)

func (s AddressSource) String() string {
	switch s {
	case SourceOverride:
		return "override"
	case SourceObserved:
		return "observed"
	case SourceProbed:
		return "probed"
	case SourceReported:
		return "reported"
	default:
		return "unknown"
	}
}

// componentPattern is shared by manual names, agent IDs, inbound tags, and
// legacy ASCII user components. It is the same charset as agent IDs in
// internal/identity. New user names outside this grammar use the explicit
// encoding in ref.go rather than weakening the slash-delimited ref grammar.
var componentPattern = regexp.MustCompile(`\A[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}\z`)

// cgnatPrefix is the shared carrier-grade NAT space (RFC 6598) and
// reserved240Prefix the reserved former class-E space (RFC 1112). netip's
// IsGlobalUnicast/IsPrivate cover neither, but both are never publicly
// routable, so globallyRoutable excludes them explicitly. This mirrors the
// agent-side rule in internal/agent, which cannot be imported here.
var (
	cgnatPrefix       = netip.MustParsePrefix("100.64.0.0/10")
	reserved240Prefix = netip.MustParsePrefix("240.0.0.0/4")
)

// globallyRoutable reports whether addr may be used as a pool outbound
// server address: globally reachable, never private/NAT/reserved space.
// TEST-NET/documentation ranges are NOT excluded — they stand in for public
// addresses throughout the test suites. The registry is the last gate for
// this rule: every address source (reported, probed, observed, override) is
// filtered or rejected here even when an upstream check was bypassed.
func globallyRoutable(addr netip.Addr) bool {
	return addr.IsGlobalUnicast() && // drops loopback, link-local, multicast, unspecified
		!addr.IsPrivate() && // RFC 1918 v4 + ULA fc00::/7
		!cgnatPrefix.Contains(addr) && // 100.64.0.0/10
		!reserved240Prefix.Contains(addr) // 240.0.0.0/4
}

// isBindableUnicast reports whether addr may be bound locally on a host
// network interface (including private RFC 1918, ULA, and CGNAT addresses used
// on cloud 1:1 NAT VNICs, while rejecting loopback, link-local, multicast,
// unspecified, and reserved 240/4 space).
func isBindableUnicast(addr netip.Addr) bool {
	return addr.IsGlobalUnicast() && !reserved240Prefix.Contains(addr)
}

// ReflectedAddress pairs one globally routable public IP discovered via
// reflection with the local interface IP bound on the host that maps to it.
type ReflectedAddress struct {
	Public string
	Local  string
}

func validComponent(component string) bool {
	return componentPattern.MatchString(component)
}

// ManualEntry is one operator-provided shared outbound.
type ManualEntry struct {
	Name      string
	Remark    string
	Outbound  json.RawMessage
	CreatedAt time.Time
	UpdatedAt time.Time
}

type manualRecord struct {
	remark    string
	outbound  json.RawMessage
	createdAt time.Time
	updatedAt time.Time
}

type agentRecord struct {
	reportedV4           []string
	reportedV6           []string
	reportedInterfaces   map[string]string
	directAliases        map[string]string
	observed             string
	probedV4             []string
	probedV6             []string
	probedBindings       map[string]string
	reflectedAliases     map[string]string
	overrideV4           string
	overrideV6           string
	subscriptionDomainV4 string
	subscriptionDomainV6 string
	updatedAt            time.Time
}

type renderedRecord struct {
	poolVersion uint64
	configSHA   [32]byte
}

// Registry persists the outbound pool at <state-dir>/outbound-pool.json.
// All methods are safe for concurrent use.
type Registry struct {
	mu          sync.RWMutex
	persistPath string
	// Now supplies the current time for created_at/updated_at stamps. It is
	// set to time.Now by Open; tests may replace it before concurrent use.
	Now func() time.Time

	poolVersion uint64
	manual      map[string]manualRecord
	agents      map[string]agentRecord
	rendered    map[string]renderedRecord
}

// Open loads the registry from path, or returns an empty registry persisting
// to path when the file does not exist yet.
func Open(path string) (*Registry, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("pool: registry path is required")
	}
	registry := &Registry{
		persistPath: filepath.Clean(path),
		Now:         time.Now,
		manual:      make(map[string]manualRecord),
		agents:      make(map[string]agentRecord),
		rendered:    make(map[string]renderedRecord),
	}

	info, err := os.Lstat(registry.persistPath)
	if errors.Is(err, os.ErrNotExist) {
		return registry, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pool: inspect registry: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("pool: registry is not a regular file")
	}
	if info.Size() > MaxRegistryFileBytes {
		return nil, errors.New("pool: registry exceeds the size limit")
	}
	if err := os.Chmod(registry.persistPath, 0o600); err != nil {
		return nil, fmt.Errorf("pool: secure registry: %w", err)
	}

	file, err := os.Open(registry.persistPath)
	if err != nil {
		return nil, fmt.Errorf("pool: open registry: %w", err)
	}
	defer file.Close()
	decoder := json.NewDecoder(io.LimitReader(file, MaxRegistryFileBytes+1))
	decoder.DisallowUnknownFields()
	var stored diskRegistry
	if err := decoder.Decode(&stored); err != nil {
		return nil, fmt.Errorf("pool: decode registry: %w", err)
	}
	if stored.Version != diskRegistryVersion {
		return nil, fmt.Errorf("pool: unsupported registry version %d", stored.Version)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, errors.New("pool: registry contains trailing JSON data")
		}
		return nil, fmt.Errorf("pool: decode trailing registry data: %w", err)
	}

	seenManual := make(map[string]struct{}, len(stored.Manual))
	for _, manual := range stored.Manual {
		if !validComponent(manual.Name) {
			return nil, errors.New("pool: registry contains an invalid manual name")
		}
		if _, duplicate := seenManual[manual.Name]; duplicate {
			return nil, errors.New("pool: registry contains a duplicate manual name")
		}
		seenManual[manual.Name] = struct{}{}
		outbound, err := validateManualOutbound(manual.Outbound)
		if err != nil {
			return nil, fmt.Errorf("pool: registry contains an invalid manual outbound: %w", err)
		}
		if len(manual.Remark) > 256 {
			return nil, errors.New("pool: registry contains an invalid manual remark")
		}
		registry.manual[manual.Name] = manualRecord{
			remark:    manual.Remark,
			outbound:  outbound,
			createdAt: manual.CreatedAt.UTC(),
			updatedAt: manual.UpdatedAt.UTC(),
		}
	}
	legacyDefaultTLSAddress := false
	for agentID, agent := range stored.Agents {
		if !validComponent(agentID) {
			return nil, errors.New("pool: registry contains an invalid agent ID")
		}
		record, err := validateDiskAgent(agent)
		if err != nil {
			return nil, err
		}
		legacyDefaultTLSAddress = legacyDefaultTLSAddress || agent.DefaultTLSAddress != ""
		registry.agents[agentID] = record
	}
	for agentID, rendered := range stored.Rendered {
		if !validComponent(agentID) {
			return nil, errors.New("pool: registry contains an invalid agent ID")
		}
		digest, err := hex.DecodeString(rendered.ConfigSHA256)
		if err != nil || len(digest) != 32 {
			return nil, errors.New("pool: registry contains an invalid rendered digest")
		}
		var sha [32]byte
		copy(sha[:], digest)
		registry.rendered[agentID] = renderedRecord{
			poolVersion: rendered.PoolVersion,
			configSHA:   sha,
		}
	}
	registry.poolVersion = stored.PoolVersion
	if legacyDefaultTLSAddress {
		if err := registry.persistLocked(); err != nil {
			return nil, fmt.Errorf("pool: discard removed default TLS address: %w", err)
		}
	}
	return registry, nil
}

func (r *Registry) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

// MigrationSnapshot returns the exact logical pool state needed by a restored
// Master, including address observations and subscription domains.
func (r *Registry) MigrationSnapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.marshalLocked()
}

// UpsertManual creates or replaces a manual outbound. Updating an existing
// name keeps its original creation time. The pool version is bumped.
func (r *Registry) UpsertManual(name string, outbound json.RawMessage) error {
	return r.UpsertManualWithRemark(name, "", outbound)
}

// UpsertManualWithRemark creates or replaces a manual outbound and its
// optional display remark. The stable name remains the pool reference.
func (r *Registry) UpsertManualWithRemark(name, remark string, outbound json.RawMessage) error {
	if !validComponent(name) {
		return ErrInvalidName
	}
	remark = strings.TrimSpace(remark)
	if len(remark) > 256 {
		return ErrInvalidRemark
	}
	outbound, err := validateManualOutbound(outbound)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.manual[name]
	record := manualRecord{
		remark:    remark,
		outbound:  outbound,
		createdAt: r.now(),
		updatedAt: r.now(),
	}
	if existed {
		record.createdAt = previous.createdAt
	}
	r.manual[name] = record
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.manual[name] = previous
		} else {
			delete(r.manual, name)
		}
		r.poolVersion = previousVersion
		return err
	}
	return nil
}

// RemoveManual deletes a manual outbound and bumps the pool version.
func (r *Registry) RemoveManual(name string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.manual[name]
	if !existed {
		return ErrManualNotFound
	}
	delete(r.manual, name)
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		r.manual[name] = previous
		r.poolVersion = previousVersion
		return err
	}
	return nil
}

// Manual returns all manual entries sorted by name.
func (r *Registry) Manual() []ManualEntry {
	r.mu.RLock()
	defer r.mu.RUnlock()

	entries := make([]ManualEntry, 0, len(r.manual))
	for name, record := range r.manual {
		entries = append(entries, ManualEntry{
			Name:      name,
			Remark:    record.remark,
			Outbound:  append(json.RawMessage(nil), record.outbound...),
			CreatedAt: record.createdAt,
			UpdatedAt: record.updatedAt,
		})
	}
	sort.Slice(entries, func(left, right int) bool {
		return entries[left].Name < entries[right].Name
	})
	return entries
}

// ManualByName returns one manual entry by name.
func (r *Registry) ManualByName(name string) (ManualEntry, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	record, exists := r.manual[name]
	if !exists {
		return ManualEntry{}, false
	}
	return ManualEntry{
		Name:      name,
		Remark:    record.remark,
		Outbound:  append(json.RawMessage(nil), record.outbound...),
		CreatedAt: record.createdAt,
		UpdatedAt: record.updatedAt,
	}, true
}

// DiscardLegacyConfiguration removes old manual outbounds and render stamps
// while preserving Agent address and TLS-hostname metadata used by the Proxy
// Node compiler. The master calls it only during the one-time format cutover.
func (r *Registry) DiscardLegacyConfiguration() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.manual) == 0 && len(r.rendered) == 0 {
		return nil
	}
	previousManual := r.manual
	previousRendered := r.rendered
	previousVersion := r.poolVersion
	r.manual = make(map[string]manualRecord)
	r.rendered = make(map[string]renderedRecord)
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		r.manual = previousManual
		r.rendered = previousRendered
		r.poolVersion = previousVersion
		return err
	}
	return nil
}

// SetReported stores the addresses an agent reported for itself. Entries
// that are not globally routable are silently dropped (see
// normalizeAddresses). A non-empty reported family clears that family's
// probed addresses: a routable address bound to the agent is authoritative
// over an older NAT-discovery result. It persists only when the effective
// address state changed, so callers may invoke it on every heartbeat. A
// change bumps the pool version.
func (r *Registry) SetReported(agentID string, v4, v6 []string) (bool, error) {
	return r.SetReportedWithInterfaces(agentID, v4, v6, nil)
}

// SetReportedWithInterfaces stores an agent's reported addresses along with an
// optional ip -> host-interface-name map. When a direct IP is replaced on the
// same interface (or unambiguously 1-to-1 within an address family when no
// interface metadata is available), directAliases records the old -> new
// mapping so pinned configurations automatically follow the new address instead
// of falling back to default. Outright removals clear stale aliases so callers
// fall back cleanly.
func (r *Registry) SetReportedWithInterfaces(agentID string, v4, v6 []string, interfaces map[string]string) (bool, error) {
	if !validComponent(agentID) {
		return false, ErrInvalidName
	}
	normalizedV4, err := normalizeAddresses(v4, true)
	if err != nil {
		return false, err
	}
	normalizedV6, err := normalizeAddresses(v6, false)
	if err != nil {
		return false, err
	}
	normalizedInterfaces := filterReportedInterfaces(interfaces, normalizedV4, normalizedV6)

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	probedV4 := previous.probedV4
	if len(normalizedV4) > 0 {
		probedV4 = nil
	}
	probedV6 := previous.probedV6
	if len(normalizedV6) > 0 {
		probedV6 = nil
	}
	probedBindings := filterProbedBindings(previous.probedBindings, probedV4, probedV6)
	reflectedAliases := updateReflectedAliases(previous.reflectedAliases, previous.probedBindings, probedBindings)
	directAliases := updateDirectAliases(
		previous.directAliases,
		previous.reportedV4, previous.reportedV6,
		normalizedV4, normalizedV6,
		previous.reportedInterfaces, normalizedInterfaces,
	)
	if existed &&
		stringSlicesEqual(previous.reportedV4, normalizedV4) &&
		stringSlicesEqual(previous.reportedV6, normalizedV6) &&
		stringMapsEqual(previous.reportedInterfaces, normalizedInterfaces) &&
		stringMapsEqual(previous.directAliases, directAliases) &&
		stringSlicesEqual(previous.probedV4, probedV4) &&
		stringSlicesEqual(previous.probedV6, probedV6) &&
		stringMapsEqual(previous.probedBindings, probedBindings) &&
		stringMapsEqual(previous.reflectedAliases, reflectedAliases) {
		return false, nil
	}
	if !existed && len(normalizedV4) == 0 && len(normalizedV6) == 0 {
		return false, nil
	}

	r.agents[agentID] = agentRecord{
		reportedV4:           normalizedV4,
		reportedV6:           normalizedV6,
		reportedInterfaces:   normalizedInterfaces,
		directAliases:        directAliases,
		observed:             previous.observed,
		probedV4:             probedV4,
		probedV6:             probedV6,
		probedBindings:       probedBindings,
		reflectedAliases:     reflectedAliases,
		overrideV4:           previous.overrideV4,
		overrideV6:           previous.overrideV6,
		subscriptionDomainV4: previous.subscriptionDomainV4,
		subscriptionDomainV6: previous.subscriptionDomainV6,
		updatedAt:            r.now(),
	}
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		r.poolVersion = previousVersion
		return false, err
	}
	return true, nil
}

// SetProbed stores the addresses an agent probe returned. It shares
// SetReported's validation semantics. A family with a routable interface
// address already reported ignores probe results, preserving the invariant
// that probing is only a fallback for families without a usable bound
// address. Otherwise unchanged sets are a no-op and changes persist with a
// pool-version bump.
func (r *Registry) SetProbed(agentID string, v4, v6 []string) (bool, error) {
	if !validComponent(agentID) {
		return false, ErrInvalidName
	}
	normalizedV4, err := normalizeAddresses(v4, true)
	if err != nil {
		return false, err
	}
	normalizedV6, err := normalizeAddresses(v6, false)
	if err != nil {
		return false, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	if len(previous.reportedV4) > 0 {
		normalizedV4 = nil
	}
	if len(previous.reportedV6) > 0 {
		normalizedV6 = nil
	}
	probedBindings := filterProbedBindings(previous.probedBindings, normalizedV4, normalizedV6)
	reflectedAliases := updateReflectedAliases(previous.reflectedAliases, previous.probedBindings, probedBindings)
	if existed &&
		stringSlicesEqual(previous.probedV4, normalizedV4) &&
		stringSlicesEqual(previous.probedV6, normalizedV6) &&
		stringMapsEqual(previous.probedBindings, probedBindings) &&
		stringMapsEqual(previous.reflectedAliases, reflectedAliases) {
		return false, nil
	}
	if !existed && len(normalizedV4) == 0 && len(normalizedV6) == 0 {
		return false, nil
	}

	r.agents[agentID] = agentRecord{
		reportedV4:           previous.reportedV4,
		reportedV6:           previous.reportedV6,
		reportedInterfaces:   cloneStringMap(previous.reportedInterfaces),
		directAliases:        cloneStringMap(previous.directAliases),
		observed:             previous.observed,
		probedV4:             normalizedV4,
		probedV6:             normalizedV6,
		probedBindings:       probedBindings,
		reflectedAliases:     reflectedAliases,
		overrideV4:           previous.overrideV4,
		overrideV6:           previous.overrideV6,
		subscriptionDomainV4: previous.subscriptionDomainV4,
		subscriptionDomainV6: previous.subscriptionDomainV6,
		updatedAt:            r.now(),
	}
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		r.poolVersion = previousVersion
		return false, err
	}
	return true, nil
}

// SetProbedReflected atomically replaces one family's probed public addresses
// and their local interface bind addresses (1:1 NAT / cloud IP reflection).
// When the agent already has directly-bound routable interface addresses for
// that family, the probe update is ignored.
func (r *Registry) SetProbedReflected(agentID string, family Family, reflected []ReflectedAddress) (bool, error) {
	if !validComponent(agentID) {
		return false, ErrInvalidName
	}
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return false, ErrInvalidAddress
	}
	wantV4 := family == FamilyIPv4
	publics := make([]string, 0, len(reflected))
	seen := make(map[string]struct{}, len(reflected))
	familyBindings := make(map[string]string, len(reflected))
	for _, entry := range reflected {
		pub, err := netip.ParseAddr(strings.TrimSpace(entry.Public))
		if err != nil {
			return false, ErrInvalidAddress
		}
		pub = pub.Unmap()
		if pub.Is4() != wantV4 {
			return false, ErrInvalidAddress
		}
		if !globallyRoutable(pub) {
			continue
		}
		pubStr := pub.String()
		if _, dup := seen[pubStr]; dup {
			continue
		}
		if len(publics) >= MaxAddressesPerFamily {
			break
		}
		localStr := strings.TrimSpace(entry.Local)
		if localStr != "" {
			localAddr, localErr := netip.ParseAddr(localStr)
			if localErr != nil {
				return false, ErrInvalidAddress
			}
			localAddr = localAddr.Unmap()
			if localAddr.Is4() != wantV4 || !isBindableUnicast(localAddr) {
				return false, ErrInvalidAddress
			}
			localStr = localAddr.String()
		}
		seen[pubStr] = struct{}{}
		publics = append(publics, pubStr)
		if localStr != "" {
			familyBindings[pubStr] = localStr
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	if (wantV4 && len(previous.reportedV4) > 0) || (!wantV4 && len(previous.reportedV6) > 0) {
		return false, nil
	}
	probedV4 := previous.probedV4
	probedV6 := previous.probedV6
	if wantV4 {
		probedV4 = publics
	} else {
		probedV6 = publics
	}
	mergedBindings := make(map[string]string, len(previous.probedBindings)+len(familyBindings))
	for pub, loc := range previous.probedBindings {
		if parsed, err := netip.ParseAddr(pub); err == nil && parsed.Unmap().Is4() != wantV4 {
			mergedBindings[pub] = loc
		}
	}
	for pub, loc := range familyBindings {
		mergedBindings[pub] = loc
	}
	mergedBindings = filterProbedBindings(mergedBindings, probedV4, probedV6)
	reflectedAliases := updateReflectedAliases(previous.reflectedAliases, previous.probedBindings, mergedBindings)

	if existed &&
		stringSlicesEqual(previous.probedV4, probedV4) &&
		stringSlicesEqual(previous.probedV6, probedV6) &&
		stringMapsEqual(previous.probedBindings, mergedBindings) &&
		stringMapsEqual(previous.reflectedAliases, reflectedAliases) {
		return false, nil
	}
	if !existed && len(probedV4) == 0 && len(probedV6) == 0 {
		return false, nil
	}

	r.agents[agentID] = agentRecord{
		reportedV4:           previous.reportedV4,
		reportedV6:           previous.reportedV6,
		reportedInterfaces:   cloneStringMap(previous.reportedInterfaces),
		directAliases:        cloneStringMap(previous.directAliases),
		observed:             previous.observed,
		probedV4:             probedV4,
		probedV6:             probedV6,
		probedBindings:       mergedBindings,
		reflectedAliases:     reflectedAliases,
		overrideV4:           previous.overrideV4,
		overrideV6:           previous.overrideV6,
		subscriptionDomainV4: previous.subscriptionDomainV4,
		subscriptionDomainV6: previous.subscriptionDomainV6,
		updatedAt:            r.now(),
	}
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		r.poolVersion = previousVersion
		return false, err
	}
	return true, nil
}

// SetObserved sets or clears (empty addr) the address observed from the
// agent's control connection. A non-empty addr must parse as an IP address.
// A parsed address that is not globally routable is IGNORED — the call
// reports changed=false and keeps the previous value rather than storing or
// clearing anything: the control plane already maps unusable observations to
// "", so a non-routable value here means a caller bypassed that check, and
// silently discarding it is safer than either persisting it or treating it
// as a clear. Changes bump the pool version; setting the already-current
// value is a no-op.
func (r *Registry) SetObserved(agentID, addr string) (bool, error) {
	if !validComponent(agentID) {
		return false, ErrInvalidName
	}
	addr = strings.TrimSpace(addr)
	if addr != "" {
		parsed, err := netip.ParseAddr(addr)
		if err != nil {
			return false, ErrInvalidAddress
		}
		if !globallyRoutable(parsed) {
			return false, nil
		}
		addr = parsed.String()
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	if existed && previous.observed == addr {
		return false, nil
	}
	if !existed && addr == "" {
		return false, nil
	}

	record := agentRecord{observed: addr, updatedAt: r.now()}
	if existed {
		record.reportedV4 = previous.reportedV4
		record.reportedV6 = previous.reportedV6
		record.reportedInterfaces = cloneStringMap(previous.reportedInterfaces)
		record.directAliases = cloneStringMap(previous.directAliases)
		record.probedV4 = previous.probedV4
		record.probedV6 = previous.probedV6
		record.probedBindings = cloneStringMap(previous.probedBindings)
		record.reflectedAliases = cloneStringMap(previous.reflectedAliases)
		record.overrideV4 = previous.overrideV4
		record.overrideV6 = previous.overrideV6
		record.subscriptionDomainV4 = previous.subscriptionDomainV4
		record.subscriptionDomainV6 = previous.subscriptionDomainV6
	}
	r.agents[agentID] = record
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		r.poolVersion = previousVersion
		return false, err
	}
	return true, nil
}

// SetOverrides sets or clears the operator-pinned address independently for
// each family. Non-empty values must be globally routable addresses of the
// corresponding family. Changes bump the pool version; setting the already
// current pair is a no-op.
func (r *Registry) SetOverrides(agentID, v4, v6 string) error {
	if !validComponent(agentID) {
		return ErrInvalidName
	}
	normalizedV4, err := normalizeOverride(v4, FamilyIPv4)
	if err != nil {
		return err
	}
	normalizedV6, err := normalizeOverride(v6, FamilyIPv6)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	if existed &&
		previous.overrideV4 == normalizedV4 &&
		previous.overrideV6 == normalizedV6 {
		return nil
	}
	if !existed && normalizedV4 == "" && normalizedV6 == "" {
		return nil
	}

	record := agentRecord{
		overrideV4: normalizedV4,
		overrideV6: normalizedV6,
		updatedAt:  r.now(),
	}
	if existed {
		record.reportedV4 = previous.reportedV4
		record.reportedV6 = previous.reportedV6
		record.reportedInterfaces = cloneStringMap(previous.reportedInterfaces)
		record.directAliases = cloneStringMap(previous.directAliases)
		record.observed = previous.observed
		record.probedV4 = previous.probedV4
		record.probedV6 = previous.probedV6
		record.probedBindings = cloneStringMap(previous.probedBindings)
		record.reflectedAliases = cloneStringMap(previous.reflectedAliases)
		record.subscriptionDomainV4 = previous.subscriptionDomainV4
		record.subscriptionDomainV6 = previous.subscriptionDomainV6
	}
	r.agents[agentID] = record
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		r.poolVersion = previousVersion
		return err
	}
	return nil
}

// SetOverride preserves the original single-address API for callers and
// older tests. Setting one address clears the other family's override, while
// an empty address clears both.
func (r *Registry) SetOverride(agentID, addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return r.SetOverrides(agentID, "", "")
	}
	parsed, err := netip.ParseAddr(addr)
	if err != nil || !globallyRoutable(parsed) {
		return ErrInvalidAddress
	}
	if parsed.Is4() {
		return r.SetOverrides(agentID, parsed.String(), "")
	}
	return r.SetOverrides(agentID, "", parsed.String())
}

// Overrides returns the raw operator-pinned addresses for display in the web
// interface. Empty values mean that family is using automatic resolution.
func (r *Registry) Overrides(agentID string) (v4, v6 string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.agents[agentID]
	if !ok {
		return "", ""
	}
	return record.overrideV4, record.overrideV6
}

// InterfaceAddresses returns the globally routable IPv4 and IPv6 addresses
// usable as per-IP bind targets on the agent: directly-bound interface
// addresses reported by the agent, or 1:1 NAT reflected public addresses whose
// local interface bind IP has been discovered.
func (r *Registry) InterfaceAddresses(agentID string) (v4, v6 []string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.agents[agentID]
	if !ok {
		return nil, nil
	}
	if len(record.reportedV4) > 0 {
		v4 = append([]string(nil), record.reportedV4...)
	} else {
		for _, ip := range record.probedV4 {
			if record.probedBindings[ip] != "" {
				v4 = append(v4, ip)
			}
		}
	}
	if len(record.reportedV6) > 0 {
		v6 = append([]string(nil), record.reportedV6...)
	} else {
		for _, ip := range record.probedV6 {
			if record.probedBindings[ip] != "" {
				v6 = append(v6, ip)
			}
		}
	}
	return v4, v6
}

// PinnedAddressResolution describes how a stored pinned public IP maps to an
// agent's current live interface or 1:1 NAT reflected addresses.
type PinnedAddressResolution struct {
	// Known is true when the agent has a live interface or probed address
	// inventory for the pinned IP's address family.
	Known bool
	// Available is true when the pinned IP is still usable — directly on an
	// interface, via its current 1:1 NAT binding, or via a remapped 1:1 NAT
	// binding on the exact same local interface IP.
	Available bool
	// PublicIP is the current public IP to dial or publish (equal to the pinned
	// IP when unchanged, or the new reflected public IP when remapped).
	PublicIP string
	// BindIP is the local IP sing-box should bind on the agent.
	BindIP string
	// Remapped is true when a 1:1 NAT private interface IP stayed active while
	// its public IP changed.
	Remapped bool
}

// ResolvePinnedAddress checks whether a pinned public IP is still active on
// agentID. If a 1:1 NAT private interface IP kept its local binding while its
// reflected public IP changed, it resolves to the same local BindIP and the
// new PublicIP with Remapped=true. When the agent has a known inventory for
// that address family and the IP disappeared completely, Available is false.
func (r *Registry) ResolvePinnedAddress(agentID, pinnedIP string) PinnedAddressResolution {
	pinnedIP = strings.TrimSpace(pinnedIP)
	if pinnedIP == "" {
		return PinnedAddressResolution{}
	}
	parsed, err := netip.ParseAddr(pinnedIP)
	if err != nil {
		return PinnedAddressResolution{Available: true, PublicIP: pinnedIP, BindIP: pinnedIP}
	}
	parsed = parsed.Unmap()
	pinnedIP = parsed.String()
	isV4 := parsed.Is4()

	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.agents[agentID]
	if !ok {
		return PinnedAddressResolution{Known: false, Available: true, PublicIP: pinnedIP, BindIP: pinnedIP}
	}
	reported := record.reportedV6
	probed := record.probedV6
	if isV4 {
		reported = record.reportedV4
		probed = record.probedV4
	}
	if len(reported) > 0 {
		if slices.Contains(reported, pinnedIP) {
			return PinnedAddressResolution{Known: true, Available: true, PublicIP: pinnedIP, BindIP: pinnedIP}
		}
		if target := record.directAliases[pinnedIP]; target != "" && slices.Contains(reported, target) {
			return PinnedAddressResolution{
				Known:     true,
				Available: true,
				PublicIP:  target,
				BindIP:    target,
				Remapped:  true,
			}
		}
		return PinnedAddressResolution{Known: true, Available: false}
	}
	if len(probed) > 0 {
		if local := record.probedBindings[pinnedIP]; local != "" {
			return PinnedAddressResolution{Known: true, Available: true, PublicIP: pinnedIP, BindIP: local}
		}
		if aliasLocal := record.reflectedAliases[pinnedIP]; aliasLocal != "" {
			for _, pub := range probed {
				if record.probedBindings[pub] == aliasLocal {
					return PinnedAddressResolution{
						Known:     true,
						Available: true,
						PublicIP:  pub,
						BindIP:    aliasLocal,
						Remapped:  true,
					}
				}
			}
		}
		hasFamilyBindings := false
		for _, pub := range probed {
			if record.probedBindings[pub] != "" {
				hasFamilyBindings = true
				break
			}
		}
		if !hasFamilyBindings && slices.Contains(probed, pinnedIP) {
			return PinnedAddressResolution{Known: true, Available: true, PublicIP: pinnedIP, BindIP: pinnedIP}
		}
		return PinnedAddressResolution{Known: true, Available: false}
	}
	return PinnedAddressResolution{Known: false, Available: true, PublicIP: pinnedIP, BindIP: pinnedIP}
}

// BindAddress translates a selected public IP into the local interface IP that
// sing-box or the agent should bind on agentID. For directly-bound public IPs,
// it returns publicIP unchanged; for 1:1 NAT reflected public IPs (including
// former public IPs whose local interface IP is still active), it returns the
// corresponding local private interface IP.
func (r *Registry) BindAddress(agentID, publicIP string) string {
	publicIP = strings.TrimSpace(publicIP)
	if publicIP == "" {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.agents[agentID]
	if !ok {
		return publicIP
	}
	if target := record.directAliases[publicIP]; target != "" &&
		(slices.Contains(record.reportedV4, target) || slices.Contains(record.reportedV6, target)) {
		return target
	}
	if local := record.probedBindings[publicIP]; local != "" {
		return local
	}
	if aliasLocal := record.reflectedAliases[publicIP]; aliasLocal != "" {
		for _, loc := range record.probedBindings {
			if loc == aliasLocal {
				return aliasLocal
			}
		}
	}
	return publicIP
}

// InterfaceBindings returns the reflected public -> local bind IP map for
// agentID (only entries where the local bind IP differs from the public IP).
func (r *Registry) InterfaceBindings(agentID string) map[string]string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.agents[agentID]
	if !ok || len(record.probedBindings) == 0 {
		return nil
	}
	var out map[string]string
	add := func(list []string) {
		for _, pub := range list {
			if loc := record.probedBindings[pub]; loc != "" && loc != pub {
				if out == nil {
					out = make(map[string]string)
				}
				out[pub] = loc
			}
		}
	}
	if len(record.reportedV4) == 0 {
		add(record.probedV4)
	}
	if len(record.reportedV6) == 0 {
		add(record.probedV6)
	}
	return out
}

// NormalizeSubscriptionDomain validates and canonicalizes an optional DNS
// hostname used to publish one address family in configuration subscriptions.
// Schemes, ports, paths, IP literals, wildcards, and internationalized labels
// are rejected so the value cannot be confused with a URL or socket address.
func NormalizeSubscriptionDomain(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.TrimSuffix(value, ".")
	if value == "" {
		return "", nil
	}
	if len(value) > 253 || strings.ContainsAny(value, ":/\\[]*@") {
		return "", ErrInvalidDomain
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return "", ErrInvalidDomain
	}
	labels := strings.Split(value, ".")
	if len(labels) < 2 {
		return "", ErrInvalidDomain
	}
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 ||
			label[0] == '-' || label[len(label)-1] == '-' {
			return "", ErrInvalidDomain
		}
		for _, character := range label {
			if (character < 'a' || character > 'z') &&
				(character < '0' || character > '9') &&
				character != '-' {
				return "", ErrInvalidDomain
			}
		}
	}
	return value, nil
}

// NormalizeTLSAddress retains validation for the optional per-reference TLS
// hostname used by logical outbound rendering. It is unrelated to the removed
// agent-wide default TLS address setting.
func NormalizeTLSAddress(value string) (string, error) {
	normalized, err := NormalizeSubscriptionDomain(value)
	if err != nil {
		return "", ErrInvalidTLSAddress
	}
	return normalized, nil
}

// SetSubscriptionDomains atomically sets or clears the DNS destinations used
// for an agent's IPv4 and IPv6 configuration-subscription entries. These
// values do not affect topology rendering, so the pool version is unchanged.
func (r *Registry) SetSubscriptionDomains(agentID, ipv4, ipv6 string) error {
	if !validComponent(agentID) {
		return ErrInvalidName
	}
	normalizedV4, err := NormalizeSubscriptionDomain(ipv4)
	if err != nil {
		return err
	}
	normalizedV6, err := NormalizeSubscriptionDomain(ipv6)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.agents[agentID]
	if existed && previous.subscriptionDomainV4 == normalizedV4 &&
		previous.subscriptionDomainV6 == normalizedV6 {
		return nil
	}
	if !existed && normalizedV4 == "" && normalizedV6 == "" {
		return nil
	}
	record := previous
	record.subscriptionDomainV4 = normalizedV4
	record.subscriptionDomainV6 = normalizedV6
	record.updatedAt = r.now()
	if normalizedV4 == "" && normalizedV6 == "" &&
		len(record.reportedV4) == 0 &&
		len(record.reportedV6) == 0 &&
		record.observed == "" &&
		len(record.probedV4) == 0 &&
		len(record.probedV6) == 0 &&
		record.overrideV4 == "" &&
		record.overrideV6 == "" {
		delete(r.agents, agentID)
	} else {
		r.agents[agentID] = record
	}
	if err := r.persistLocked(); err != nil {
		if existed {
			r.agents[agentID] = previous
		} else {
			delete(r.agents, agentID)
		}
		return err
	}
	return nil
}

// SubscriptionDomains returns an agent's optional IPv4 and IPv6 subscription
// hostnames. Empty values mean the corresponding family uses its resolved IP.
func (r *Registry) SubscriptionDomains(agentID string) (ipv4, ipv6 string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	record := r.agents[agentID]
	return record.subscriptionDomainV4, record.subscriptionDomainV6
}

// SubscriptionDomainForFamily returns the configured subscription hostname
// for one concrete address family. FamilyAuto deliberately has no domain.
func (r *Registry) SubscriptionDomainForFamily(agentID string, family Family) string {
	ipv4, ipv6 := r.SubscriptionDomains(agentID)
	switch family {
	case FamilyIPv4:
		return ipv4
	case FamilyIPv6:
		return ipv6
	default:
		return ""
	}
}

func normalizeOverride(addr string, family Family) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", nil
	}
	parsed, err := netip.ParseAddr(addr)
	if err != nil || !globallyRoutable(parsed) || addressFamily(parsed.String()) != family {
		return "", ErrInvalidAddress
	}
	return parsed.String(), nil
}

// AddressSourceForFamily resolves the usable address for one agent and IP
// family, walking the source hierarchy per family:
//
//	override (operator-pinned, when it matches the family)
//	→ observed (control-connection address, when it matches the family)
//	→ probed (first on-demand probe result of the family)
//	→ reported (first interface-reported address of the family)
//
// FamilyAuto walks the families in order IPv4 then IPv6, applying the full
// per-family chain at each step, and returns the first hit. ok is false when
// the agent is unknown or no source yields an address for the requested
// family.
func (r *Registry) AddressSourceForFamily(agentID string, family Family) (addr string, source AddressSource, ok bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	record, exists := r.agents[agentID]
	if !exists {
		return "", 0, false
	}
	return resolveForFamily(record, family)
}

// resolveForFamily implements AddressSourceForFamily on a record the caller
// already holds. All stored addresses were validated (and thereby carry a
// definite family) when written.
func resolveForFamily(record agentRecord, family Family) (string, AddressSource, bool) {
	if family == FamilyAuto {
		if addr, source, ok := resolveForFamily(record, FamilyIPv4); ok {
			return addr, source, true
		}
		return resolveForFamily(record, FamilyIPv6)
	}
	if family != FamilyIPv4 && family != FamilyIPv6 {
		return "", 0, false
	}
	override := record.overrideV4
	if family == FamilyIPv6 {
		override = record.overrideV6
	}
	if override != "" {
		return override, SourceOverride, true
	}
	if record.observed != "" && addressFamily(record.observed) == family {
		return record.observed, SourceObserved, true
	}
	probed := record.probedV4
	reported := record.reportedV4
	if family == FamilyIPv6 {
		probed = record.probedV6
		reported = record.reportedV6
	}
	if len(probed) > 0 {
		return probed[0], SourceProbed, true
	}
	if len(reported) > 0 {
		return reported[0], SourceReported, true
	}
	return "", 0, false
}

// addressFamily returns the family of a normalized stored address.
func addressFamily(addr string) Family {
	parsed, err := netip.ParseAddr(addr)
	if err != nil {
		return FamilyAuto // unreachable for registry-validated addresses
	}
	if parsed.Is4() {
		return FamilyIPv4
	}
	return FamilyIPv6
}

// AgentAddressForFamily resolves the usable address for an agent and family
// via AddressSourceForFamily, discarding the source attribution.
func (r *Registry) AgentAddressForFamily(agentID string, family Family) (string, bool) {
	addr, _, ok := r.AddressSourceForFamily(agentID, family)
	return addr, ok
}

// AgentAddress resolves the usable address for an agent with FamilyAuto:
// override, then observed, then the first probed IPv4, then the first
// reported IPv4, then the same chain for IPv6.
func (r *Registry) AgentAddress(agentID string) (string, bool) {
	return r.AgentAddressForFamily(agentID, FamilyAuto)
}

// PoolVersion is the monotonic content version, bumped by every mutation
// that can change derived entries or rendered output.
func (r *Registry) PoolVersion() uint64 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.poolVersion
}

// MarkRendered records that an agent's config was rendered at the given pool
// version with the given config digest. It does not bump the pool version.
func (r *Registry) MarkRendered(agentID string, poolVersion uint64, sha [32]byte) error {
	if !validComponent(agentID) {
		return ErrInvalidName
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	previous, existed := r.rendered[agentID]
	r.rendered[agentID] = renderedRecord{poolVersion: poolVersion, configSHA: sha}
	if err := r.persistLocked(); err != nil {
		if existed {
			r.rendered[agentID] = previous
		} else {
			delete(r.rendered, agentID)
		}
		return err
	}
	return nil
}

// RenderedVersion returns the pool version and digest of the config last
// rendered for an agent.
func (r *Registry) RenderedVersion(agentID string) (uint64, [32]byte, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	record, exists := r.rendered[agentID]
	if !exists {
		return 0, [32]byte{}, false
	}
	return record.poolVersion, record.configSHA, true
}

// RemoveAgent drops all pool state for an agent (addresses and render
// markers). The pool version is bumped only when something was removed.
func (r *Registry) RemoveAgent(agentID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	previousAgent, hadAgent := r.agents[agentID]
	previousRendered, hadRendered := r.rendered[agentID]
	if !hadAgent && !hadRendered {
		return nil
	}
	delete(r.agents, agentID)
	delete(r.rendered, agentID)
	previousVersion := r.poolVersion
	r.poolVersion++
	if err := r.persistLocked(); err != nil {
		if hadAgent {
			r.agents[agentID] = previousAgent
		}
		if hadRendered {
			r.rendered[agentID] = previousRendered
		}
		r.poolVersion = previousVersion
		return err
	}
	return nil
}

// validateManualOutbound enforces the manual outbound shape: a JSON object
// within the size cap carrying a non-empty string type. It returns a copy.
func validateManualOutbound(outbound json.RawMessage) (json.RawMessage, error) {
	if len(outbound) == 0 || len(outbound) > MaxManualOutboundBytes {
		return nil, ErrInvalidOutbound
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(outbound, &object); err != nil || object == nil {
		return nil, ErrInvalidOutbound
	}
	var outboundType string
	if err := json.Unmarshal(object["type"], &outboundType); err != nil || outboundType == "" {
		return nil, ErrInvalidOutbound
	}
	return append(json.RawMessage(nil), outbound...), nil
}

// normalizeAddresses parses, family-checks, and canonicalizes one address
// list. Unparseable or wrong-family entries are rejected with
// ErrInvalidAddress; parsed addresses that are not globally routable are
// silently DROPPED (machine-provided lists keep their routable entries).
// Used by SetReported/SetProbed and by disk validation, so stale private
// addresses written by older versions are filtered at load too.
func normalizeAddresses(addresses []string, wantV4 bool) ([]string, error) {
	if len(addresses) > MaxAddressesPerFamily {
		return nil, ErrInvalidAddress
	}
	normalized := make([]string, 0, len(addresses))
	for _, address := range addresses {
		parsed, err := netip.ParseAddr(strings.TrimSpace(address))
		if err != nil || parsed.Is4() != wantV4 {
			return nil, ErrInvalidAddress
		}
		if !globallyRoutable(parsed) {
			continue
		}
		normalized = append(normalized, parsed.String())
	}
	return normalized, nil
}

func validateDiskAgent(agent diskAgent) (agentRecord, error) {
	v4, err := normalizeAddresses(agent.ReportedV4, true)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid reported address")
	}
	v6, err := normalizeAddresses(agent.ReportedV6, false)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid reported address")
	}
	probedV4, err := normalizeAddresses(agent.ProbedV4, true)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid probed address")
	}
	probedV6, err := normalizeAddresses(agent.ProbedV6, false)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid probed address")
	}
	observed := strings.TrimSpace(agent.ObservedAddress)
	if observed != "" {
		parsed, err := netip.ParseAddr(observed)
		if err != nil {
			return agentRecord{}, errors.New("pool: registry contains an invalid observed address")
		}
		// Stale non-routable values written before the globally-routable
		// rule are dropped at load rather than resolved.
		if !globallyRoutable(parsed) {
			observed = ""
		} else {
			observed = parsed.String()
		}
	}
	overrideV4, err := normalizeDiskOverride(agent.AddressOverrideV4, FamilyIPv4)
	if err != nil {
		return agentRecord{}, err
	}
	overrideV6, err := normalizeDiskOverride(agent.AddressOverrideV6, FamilyIPv6)
	if err != nil {
		return agentRecord{}, err
	}
	subscriptionDomainV4, err := NormalizeSubscriptionDomain(agent.SubscriptionDomainV4)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid IPv4 subscription domain")
	}
	subscriptionDomainV6, err := NormalizeSubscriptionDomain(agent.SubscriptionDomainV6)
	if err != nil {
		return agentRecord{}, errors.New("pool: registry contains an invalid IPv6 subscription domain")
	}
	// Migrate the original single override field into its matching family.
	// Explicit family fields win if a partially migrated document contains
	// both representations.
	legacyOverride := strings.TrimSpace(agent.AddressOverride)
	if legacyOverride != "" {
		parsed, parseErr := netip.ParseAddr(legacyOverride)
		if parseErr != nil {
			return agentRecord{}, errors.New("pool: registry contains an invalid address override")
		}
		if globallyRoutable(parsed) {
			if parsed.Is4() && overrideV4 == "" {
				overrideV4 = parsed.String()
			}
			if parsed.Is6() && overrideV6 == "" {
				overrideV6 = parsed.String()
			}
		}
	}
	probedBindings := normalizeDiskProbedBindings(agent.ProbedBindings, probedV4, probedV6)
	reflectedAliases := normalizeDiskReflectedAliases(agent.ReflectedAliases, probedBindings)
	reportedInterfaces := filterReportedInterfaces(agent.ReportedInterfaces, v4, v6)
	directAliases := normalizeDiskDirectAliases(agent.DirectAliases, v4, v6)
	return agentRecord{
		reportedV4:           v4,
		reportedV6:           v6,
		reportedInterfaces:   reportedInterfaces,
		directAliases:        directAliases,
		observed:             observed,
		probedV4:             probedV4,
		probedV6:             probedV6,
		probedBindings:       probedBindings,
		reflectedAliases:     reflectedAliases,
		overrideV4:           overrideV4,
		overrideV6:           overrideV6,
		subscriptionDomainV4: subscriptionDomainV4,
		subscriptionDomainV6: subscriptionDomainV6,
		updatedAt:            agent.UpdatedAt.UTC(),
	}, nil
}

func normalizeDiskProbedBindings(raw map[string]string, probedV4, probedV6 []string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(probedV4)+len(probedV6))
	for _, ip := range probedV4 {
		allowed[ip] = true
	}
	for _, ip := range probedV6 {
		allowed[ip] = false
	}
	var clean map[string]string
	for rawPub, rawLoc := range raw {
		pub, err := netip.ParseAddr(strings.TrimSpace(rawPub))
		if err != nil {
			continue
		}
		pub = pub.Unmap()
		wantV4, exists := allowed[pub.String()]
		if !exists {
			continue
		}
		loc, err := netip.ParseAddr(strings.TrimSpace(rawLoc))
		if err != nil {
			continue
		}
		loc = loc.Unmap()
		if loc.Is4() != wantV4 || !isBindableUnicast(loc) {
			continue
		}
		if clean == nil {
			clean = make(map[string]string)
		}
		clean[pub.String()] = loc.String()
	}
	return clean
}

const maxReflectedAliasesPerAgent = 64

func validInterfaceName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

func filterReportedInterfaces(raw map[string]string, v4, v6 []string) map[string]string {
	if len(raw) == 0 || (len(v4) == 0 && len(v6) == 0) {
		return nil
	}
	allowed := make(map[string]struct{}, len(v4)+len(v6))
	for _, ip := range v4 {
		allowed[ip] = struct{}{}
	}
	for _, ip := range v6 {
		allowed[ip] = struct{}{}
	}
	var out map[string]string
	for rawIP, rawIface := range raw {
		parsed, err := netip.ParseAddr(strings.TrimSpace(rawIP))
		if err != nil {
			continue
		}
		ip := parsed.Unmap().String()
		if _, ok := allowed[ip]; !ok {
			continue
		}
		iface := strings.TrimSpace(rawIface)
		if !validInterfaceName(iface) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[ip] = iface
	}
	return out
}

func normalizeDiskDirectAliases(raw map[string]string, v4, v6 []string) map[string]string {
	if len(raw) == 0 || (len(v4) == 0 && len(v6) == 0) {
		return nil
	}
	active := make(map[string]bool, len(v4)+len(v6))
	for _, ip := range v4 {
		active[ip] = true
	}
	for _, ip := range v6 {
		active[ip] = true
	}
	var out map[string]string
	for rawOld, rawNew := range raw {
		oldAddr, oldErr := netip.ParseAddr(strings.TrimSpace(rawOld))
		newAddr, newErr := netip.ParseAddr(strings.TrimSpace(rawNew))
		if oldErr != nil || newErr != nil {
			continue
		}
		oldAddr = oldAddr.Unmap()
		newAddr = newAddr.Unmap()
		if !globallyRoutable(oldAddr) || !globallyRoutable(newAddr) || oldAddr.Is4() != newAddr.Is4() {
			continue
		}
		oldStr, newStr := oldAddr.String(), newAddr.String()
		if active[oldStr] || !active[newStr] {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[oldStr] = newStr
	}
	return trimAliasMap(out)
}

func inferDirectReplacements(
	prevAddrs, nextAddrs []string,
	prevIfaces, nextIfaces map[string]string,
) map[string]string {
	if len(prevAddrs) == 0 || len(nextAddrs) == 0 {
		return nil
	}
	prevSet := make(map[string]bool, len(prevAddrs))
	for _, ip := range prevAddrs {
		prevSet[ip] = true
	}
	nextSet := make(map[string]bool, len(nextAddrs))
	for _, ip := range nextAddrs {
		nextSet[ip] = true
	}
	var removed, added []string
	for _, ip := range prevAddrs {
		if !nextSet[ip] {
			removed = append(removed, ip)
		}
	}
	for _, ip := range nextAddrs {
		if !prevSet[ip] {
			added = append(added, ip)
		}
	}
	if len(removed) == 0 || len(added) == 0 {
		return nil
	}
	replacements := make(map[string]string)
	matchedRemoved := make(map[string]bool)
	matchedAdded := make(map[string]bool)

	remByIface := make(map[string][]string)
	for _, ip := range removed {
		if iface := prevIfaces[ip]; iface != "" {
			remByIface[iface] = append(remByIface[iface], ip)
		}
	}
	addByIface := make(map[string][]string)
	for _, ip := range added {
		if iface := nextIfaces[ip]; iface != "" {
			addByIface[iface] = append(addByIface[iface], ip)
		}
	}
	for iface, remList := range remByIface {
		addList := addByIface[iface]
		if len(remList) == 1 && len(addList) == 1 {
			replacements[remList[0]] = addList[0]
			matchedRemoved[remList[0]] = true
			matchedAdded[addList[0]] = true
		}
	}
	// Fallback for legacy agents without interface names: if exactly one IP
	// was removed and one added across the family (and they aren't known to be
	// on different interfaces), treat it as an unambiguous 1-to-1 replacement.
	var remLeft, addLeft []string
	for _, ip := range removed {
		if !matchedRemoved[ip] {
			remLeft = append(remLeft, ip)
		}
	}
	for _, ip := range added {
		if !matchedAdded[ip] {
			addLeft = append(addLeft, ip)
		}
	}
	if len(remLeft) == 1 && len(addLeft) == 1 {
		rIface := prevIfaces[remLeft[0]]
		aIface := nextIfaces[addLeft[0]]
		if rIface == "" || aIface == "" || rIface == aIface {
			replacements[remLeft[0]] = addLeft[0]
		}
	}
	if len(replacements) == 0 {
		return nil
	}
	return replacements
}

func updateDirectAliases(
	previousAliases map[string]string,
	prevV4, prevV6, nextV4, nextV6 []string,
	prevIfaces, nextIfaces map[string]string,
) map[string]string {
	active := make(map[string]bool, len(nextV4)+len(nextV6))
	for _, ip := range nextV4 {
		active[ip] = true
	}
	for _, ip := range nextV6 {
		active[ip] = true
	}
	if len(active) == 0 {
		return nil
	}
	replacements := make(map[string]string)
	for oldIP, newIP := range inferDirectReplacements(prevV4, nextV4, prevIfaces, nextIfaces) {
		replacements[oldIP] = newIP
	}
	for oldIP, newIP := range inferDirectReplacements(prevV6, nextV6, prevIfaces, nextIfaces) {
		replacements[oldIP] = newIP
	}
	candidates := make(map[string]string, len(previousAliases)+len(replacements))
	for oldIP, target := range previousAliases {
		if active[oldIP] {
			continue
		}
		if replaced, ok := replacements[target]; ok {
			target = replaced
		}
		if active[target] {
			candidates[oldIP] = target
		}
	}
	for oldIP, newIP := range replacements {
		if !active[oldIP] && active[newIP] {
			candidates[oldIP] = newIP
		}
	}
	return trimAliasMap(candidates)
}

func trimAliasMap(candidates map[string]string) map[string]string {
	if len(candidates) == 0 {
		return nil
	}
	if len(candidates) <= maxReflectedAliasesPerAgent {
		return candidates
	}
	keys := make([]string, 0, len(candidates))
	for k := range candidates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	trimmed := make(map[string]string, maxReflectedAliasesPerAgent)
	for _, k := range keys[len(keys)-maxReflectedAliasesPerAgent:] {
		trimmed[k] = candidates[k]
	}
	return trimmed
}

func normalizeDiskReflectedAliases(raw map[string]string, activeBindings map[string]string) map[string]string {
	if len(raw) == 0 || len(activeBindings) == 0 {
		return nil
	}
	clean := make(map[string]string, len(raw))
	for rawPub, rawLoc := range raw {
		pub, pubErr := netip.ParseAddr(strings.TrimSpace(rawPub))
		loc, locErr := netip.ParseAddr(strings.TrimSpace(rawLoc))
		if pubErr != nil || locErr != nil {
			continue
		}
		pub = pub.Unmap()
		loc = loc.Unmap()
		if !globallyRoutable(pub) || !isBindableUnicast(loc) || pub.Is4() != loc.Is4() {
			continue
		}
		clean[pub.String()] = loc.String()
	}
	return updateReflectedAliases(clean, nil, activeBindings)
}

func updateReflectedAliases(
	previousAliases map[string]string,
	previousBindings map[string]string,
	activeBindings map[string]string,
) map[string]string {
	if len(activeBindings) == 0 {
		return nil
	}
	activeLocals := make(map[string]struct{}, len(activeBindings))
	for _, loc := range activeBindings {
		if loc != "" {
			activeLocals[loc] = struct{}{}
		}
	}
	candidates := make(map[string]string, len(previousAliases)+len(previousBindings))
	for oldPub, loc := range previousAliases {
		if _, isActivePub := activeBindings[oldPub]; isActivePub {
			continue
		}
		if _, localAlive := activeLocals[loc]; localAlive {
			candidates[oldPub] = loc
		}
	}
	for oldPub, loc := range previousBindings {
		if _, isActivePub := activeBindings[oldPub]; isActivePub {
			continue
		}
		if _, localAlive := activeLocals[loc]; localAlive {
			candidates[oldPub] = loc
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	if len(candidates) <= maxReflectedAliasesPerAgent {
		return candidates
	}
	keys := make([]string, 0, len(candidates))
	for k := range candidates {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	trimmed := make(map[string]string, maxReflectedAliasesPerAgent)
	for _, k := range keys[len(keys)-maxReflectedAliasesPerAgent:] {
		trimmed[k] = candidates[k]
	}
	return trimmed
}

func filterProbedBindings(bindings map[string]string, probedV4, probedV6 []string) map[string]string {
	if len(bindings) == 0 {
		return nil
	}
	allowed := make(map[string]struct{}, len(probedV4)+len(probedV6))
	for _, ip := range probedV4 {
		allowed[ip] = struct{}{}
	}
	for _, ip := range probedV6 {
		allowed[ip] = struct{}{}
	}
	var out map[string]string
	for pub, loc := range bindings {
		if _, ok := allowed[pub]; ok && loc != "" {
			if out == nil {
				out = make(map[string]string)
			}
			out[pub] = loc
		}
	}
	return out
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func stringMapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func normalizeDiskOverride(addr string, family Family) (string, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "", nil
	}
	parsed, err := netip.ParseAddr(addr)
	if err != nil || addressFamily(parsed.String()) != family {
		return "", errors.New("pool: registry contains an invalid address override")
	}
	// Stale non-routable overrides written by an older release are dropped
	// rather than made eligible for routing.
	if !globallyRoutable(parsed) {
		return "", nil
	}
	return parsed.String(), nil
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

type diskRegistry struct {
	Version     int                   `json:"version"`
	PoolVersion uint64                `json:"pool_version"`
	Manual      []diskManual          `json:"manual"`
	Agents      map[string]diskAgent  `json:"agents"`
	Rendered    map[string]diskRender `json:"rendered"`
}

type diskManual struct {
	Name      string          `json:"name"`
	Remark    string          `json:"remark,omitempty"`
	Outbound  json.RawMessage `json:"outbound"`
	CreatedAt time.Time       `json:"created_at"`
	UpdatedAt time.Time       `json:"updated_at"`
}

// diskAgent is the on-disk agent record. The observed/probed fields were
// added after version 1 shipped; they are optional, so version-1 documents
// written before them load cleanly (missing fields decode as empty).
type diskAgent struct {
	ReportedV4         []string          `json:"reported_v4"`
	ReportedV6         []string          `json:"reported_v6"`
	ReportedInterfaces map[string]string `json:"reported_interfaces,omitempty"`
	DirectAliases      map[string]string `json:"direct_aliases,omitempty"`
	ObservedAddress    string            `json:"observed_address,omitempty"`
	ProbedV4          []string          `json:"probed_v4,omitempty"`
	ProbedV6          []string          `json:"probed_v6,omitempty"`
	ProbedBindings    map[string]string `json:"probed_bindings,omitempty"`
	ReflectedAliases  map[string]string `json:"reflected_aliases,omitempty"`
	AddressOverride   string   `json:"address_override,omitempty"` // legacy single-family field
	AddressOverrideV4 string   `json:"address_override_v4,omitempty"`
	AddressOverrideV6 string   `json:"address_override_v6,omitempty"`
	// DefaultTLSAddress is decode-only compatibility. Version-1 registries may
	// contain it, but the removed ambiguous value is intentionally discarded.
	DefaultTLSAddress    string    `json:"default_tls_address,omitempty"`
	SubscriptionDomainV4 string    `json:"subscription_domain_ipv4,omitempty"`
	SubscriptionDomainV6 string    `json:"subscription_domain_ipv6,omitempty"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type diskRender struct {
	PoolVersion  uint64 `json:"pool_version"`
	ConfigSHA256 string `json:"config_sha256"`
}

// persistLocked atomically replaces the registry file: temp write + chmod +
// fsync + rename + directory fsync. The caller holds r.mu and owns in-memory
// rollback on error.
func (r *Registry) persistLocked() error {
	encoded, err := r.marshalLocked()
	if err != nil {
		return err
	}

	directory := filepath.Dir(r.persistPath)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return fmt.Errorf("pool: create registry directory: %w", err)
	}
	tempFile, err := os.CreateTemp(directory, ".outbound-pool-*.tmp")
	if err != nil {
		return fmt.Errorf("pool: create temporary registry: %w", err)
	}
	tempPath := tempFile.Name()
	installed := false
	defer func() {
		_ = tempFile.Close()
		if !installed {
			_ = os.Remove(tempPath)
		}
	}()
	if err := tempFile.Chmod(0o600); err != nil {
		return fmt.Errorf("pool: secure temporary registry: %w", err)
	}
	if _, err := tempFile.Write(encoded); err != nil {
		return fmt.Errorf("pool: write temporary registry: %w", err)
	}
	if err := tempFile.Sync(); err != nil {
		return fmt.Errorf("pool: flush temporary registry: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("pool: close temporary registry: %w", err)
	}
	if err := replaceFile(tempPath, r.persistPath); err != nil {
		return fmt.Errorf("pool: replace registry: %w", err)
	}
	installed = true
	return nil
}

func (r *Registry) marshalLocked() ([]byte, error) {
	stored := diskRegistry{
		Version:     diskRegistryVersion,
		PoolVersion: r.poolVersion,
		Manual:      make([]diskManual, 0, len(r.manual)),
		Agents:      make(map[string]diskAgent, len(r.agents)),
		Rendered:    make(map[string]diskRender, len(r.rendered)),
	}
	names := make([]string, 0, len(r.manual))
	for name := range r.manual {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		record := r.manual[name]
		stored.Manual = append(stored.Manual, diskManual{
			Name:      name,
			Remark:    record.remark,
			Outbound:  record.outbound,
			CreatedAt: record.createdAt.UTC(),
			UpdatedAt: record.updatedAt.UTC(),
		})
	}
	for agentID, record := range r.agents {
		stored.Agents[agentID] = diskAgent{
			ReportedV4:           append([]string(nil), record.reportedV4...),
			ReportedV6:           append([]string(nil), record.reportedV6...),
			ReportedInterfaces:   cloneStringMap(record.reportedInterfaces),
			DirectAliases:        cloneStringMap(record.directAliases),
			ObservedAddress:      record.observed,
			ProbedV4:             append([]string(nil), record.probedV4...),
			ProbedV6:             append([]string(nil), record.probedV6...),
			ProbedBindings:       cloneStringMap(record.probedBindings),
			ReflectedAliases:     cloneStringMap(record.reflectedAliases),
			AddressOverrideV4:    record.overrideV4,
			AddressOverrideV6:    record.overrideV6,
			SubscriptionDomainV4: record.subscriptionDomainV4,
			SubscriptionDomainV6: record.subscriptionDomainV6,
			UpdatedAt:            record.updatedAt.UTC(),
		}
	}
	for agentID, record := range r.rendered {
		stored.Rendered[agentID] = diskRender{
			PoolVersion:  record.poolVersion,
			ConfigSHA256: hex.EncodeToString(record.configSHA[:]),
		}
	}
	encoded, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("pool: encode registry: %w", err)
	}
	encoded = append(encoded, '\n')
	return encoded, nil
}
