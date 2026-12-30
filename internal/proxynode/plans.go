package proxynode

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

type PlanNodeInput struct {
	ProxyNodeID            string
	TrafficMultiplierMilli uint32
}

type CreatePlanInput struct {
	Name              string
	MonthlyQuotaBytes uint64
	Nodes             []PlanNodeInput
}

type UpdatePlanInput struct {
	Name              string
	MonthlyQuotaBytes uint64
	Nodes             []PlanNodeInput
}

type AssignPlanInput struct {
	UserID            string
	PlanID            string
	SubscriptionValue int
	SubscriptionUnit  SubscriptionUnit
}

type SyncPlanSubscribersInput struct {
	UserIDs           []string
	SubscriptionValue int
	SubscriptionUnit  SubscriptionUnit
}

type SyncUserPlansInput struct {
	PlanIDs           []string
	SubscriptionValue int
	SubscriptionUnit  SubscriptionUnit
}

// PlanQuotaResetAt returns the scheduled instant when a PlanSubscription's
// current inclusive quota period is cleared (UTC+8 midnight after QuotaResetsAfter).
func PlanQuotaResetAt(sub PlanSubscription) time.Time {
	return sub.QuotaResetsAfter.AddDate(0, 0, 1)
}

// FormatTrafficMultiplier formats a milli-unit multiplier (1000 = 1×) cleanly
// for display (e.g. "0×", "0.5×", "1×", "1.25×", "2×").
func FormatTrafficMultiplier(milli uint32) string {
	whole := milli / 1000
	frac := milli % 1000
	if frac == 0 {
		return strconv.FormatUint(uint64(whole), 10) + "×"
	}
	fracStr := fmt.Sprintf("%03d", frac)
	fracStr = strings.TrimRight(fracStr, "0")
	return strconv.FormatUint(uint64(whole), 10) + "." + fracStr + "×"
}

// FormatTrafficMultiplierInput formats a milli-unit multiplier as a clean
// numeric string suitable for HTML inputs (e.g. "1", "0.5", "1.25").
func FormatTrafficMultiplierInput(milli uint32) string {
	return strings.TrimSuffix(FormatTrafficMultiplier(milli), "×")
}

// ParseTrafficMultiplier parses a non-negative decimal multiplier string
// ("0", "0.5", "1", "1.5", "2.25", up to "100") with up to 2 decimal places
// into milli-units (1000 = 1.0x).
func ParseTrafficMultiplier(raw string) (uint32, error) {
	text := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(raw), "×"))
	text = strings.TrimSuffix(text, "x")
	text = strings.TrimSuffix(text, "X")
	text = strings.TrimSpace(text)
	if text == "" {
		return DefaultTrafficMultiplierMilli, nil
	}
	if strings.HasPrefix(text, "-") || strings.HasPrefix(text, "+") {
		return 0, fmt.Errorf("%w: traffic multiplier must be non-negative", ErrInvalidState)
	}
	parts := strings.Split(text, ".")
	if len(parts) > 2 || parts[0] == "" {
		return 0, fmt.Errorf("%w: invalid traffic multiplier", ErrInvalidState)
	}
	whole, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil || whole > uint64(MaxTrafficMultiplierMilli/1000) {
		return 0, fmt.Errorf("%w: traffic multiplier must be between 0 and 100", ErrInvalidState)
	}
	var frac uint64
	if len(parts) == 2 {
		if len(parts[1]) == 0 || len(parts[1]) > 2 {
			return 0, fmt.Errorf("%w: traffic multiplier supports at most 2 decimal places", ErrInvalidState)
		}
		parsedFrac, fracErr := strconv.ParseUint(parts[1], 10, 32)
		if fracErr != nil {
			return 0, fmt.Errorf("%w: invalid traffic multiplier", ErrInvalidState)
		}
		if len(parts[1]) == 1 {
			frac = parsedFrac * 100
		} else {
			frac = parsedFrac * 10
		}
	}
	total := whole*1000 + frac
	if total > uint64(MaxTrafficMultiplierMilli) {
		return 0, fmt.Errorf("%w: traffic multiplier must be between 0 and 100", ErrInvalidState)
	}
	return uint32(total), nil
}

// weightedTrafficBytes computes round(rawBytes * multiplierMilli / 1000)
// without uint64 overflow or floating-point rounding drift.
func weightedTrafficBytes(rawBytes uint64, multiplierMilli uint32) uint64 {
	if rawBytes == 0 || multiplierMilli == 0 {
		return 0
	}
	if multiplierMilli == DefaultTrafficMultiplierMilli {
		return rawBytes
	}
	hi, lo := bits.Mul64(rawBytes, uint64(multiplierMilli))
	lo2, carry := bits.Add64(lo, 500, 0)
	hi2 := hi + carry
	if hi2 >= 1000 {
		return math.MaxUint64
	}
	quotient, _ := bits.Div64(hi2, lo2, 1000)
	return quotient
}

func validatePlansAndSubscriptions(
	state State,
	userIDs map[string]User,
	proxyIDs map[string]struct{},
	globalIDs map[string]struct{},
	subscriptionTokens map[string]struct{},
) error {
	plansByID := make(map[string]Plan, len(state.Plans))
	planNames := make(map[string]struct{}, len(state.Plans))
	planNodeSet := make(map[string]map[string]uint32, len(state.Plans))
	for _, plan := range state.Plans {
		if !validID(plan.ID, "pln_") || !validStoredDisplayName(plan.Name) || plan.Name != normalizeDisplayName(plan.Name) ||
			plan.CreatedAt.IsZero() || plan.UpdatedAt.IsZero() {
			return fmt.Errorf("%w: invalid Plan identity", ErrInvalidState)
		}
		if _, exists := globalIDs[plan.ID]; exists {
			return fmt.Errorf("%w: entity ID is reused", ErrInvalidState)
		}
		key := displayNameKey(plan.Name)
		if _, exists := planNames[key]; exists {
			return fmt.Errorf("%w: duplicate Plan name", ErrInvalidState)
		}
		globalIDs[plan.ID] = struct{}{}
		planNames[key] = struct{}{}
		plansByID[plan.ID] = plan
		nodes := make(map[string]uint32, len(plan.Nodes))
		for _, node := range plan.Nodes {
			if _, exists := proxyIDs[node.ProxyNodeID]; !exists {
				return fmt.Errorf("%w: Plan %q references a missing Proxy Node", ErrInvalidState, plan.Name)
			}
			if _, dup := nodes[node.ProxyNodeID]; dup {
				return fmt.Errorf("%w: Plan %q lists a Proxy Node twice", ErrInvalidState, plan.Name)
			}
			if node.TrafficMultiplierMilli > MaxTrafficMultiplierMilli {
				return fmt.Errorf("%w: Plan %q has an invalid traffic multiplier", ErrInvalidState, plan.Name)
			}
			nodes[node.ProxyNodeID] = node.TrafficMultiplierMilli
		}
		planNodeSet[plan.ID] = nodes
	}

	subsByID := make(map[string]PlanSubscription, len(state.PlanSubscriptions))
	userPlanPairs := make(map[string]struct{}, len(state.PlanSubscriptions))
	for _, sub := range state.PlanSubscriptions {
		if !validID(sub.ID, "usp_") || sub.CreatedAt.IsZero() || sub.UpdatedAt.IsZero() ||
			sub.QuotaAnchorDay < 1 || sub.QuotaAnchorDay > 31 ||
			sub.QuotaPeriodStartedOn.IsZero() || sub.QuotaResetsAfter.IsZero() ||
			!sub.QuotaPeriodStartedOn.Equal(billingDate(sub.QuotaPeriodStartedOn)) ||
			!sub.QuotaResetsAfter.Equal(billingDate(sub.QuotaResetsAfter)) ||
			!sub.QuotaResetsAfter.After(sub.QuotaPeriodStartedOn) {
			return fmt.Errorf("%w: invalid Plan subscription", ErrInvalidState)
		}
		if !sub.SubscriptionEndsAfter.IsZero() &&
			(sub.SubscriptionStartedAt.IsZero() || sub.SubscriptionStartedAt.Nanosecond() != 0 ||
				sub.SubscriptionEndsAfter.Nanosecond() != 0 ||
				!sub.SubscriptionEndsAfter.After(sub.SubscriptionStartedAt) ||
				!sub.SubscriptionEndsAfter.After(sub.CreatedAt.UTC().Truncate(time.Second))) {
			return fmt.Errorf("%w: invalid Plan subscription expiry", ErrInvalidState)
		}
		if (sub.SubscriptionValue == 0) != sub.SubscriptionEndsAfter.IsZero() ||
			(sub.SubscriptionValue > 0 &&
				(sub.SubscriptionValue > maxSubscriptionValue(sub.SubscriptionUnit) || maxSubscriptionValue(sub.SubscriptionUnit) == 0)) ||
			(sub.SubscriptionValue == 0 && (sub.SubscriptionUnit != "" || !sub.SubscriptionStartedAt.IsZero())) {
			return fmt.Errorf("%w: invalid Plan subscription duration", ErrInvalidState)
		}
		if sub.DisabledReason != MembershipEnabled &&
			sub.DisabledReason != MembershipQuotaReached &&
			sub.DisabledReason != MembershipExpired {
			return fmt.Errorf("%w: invalid Plan subscription status", ErrInvalidState)
		}
		if err := validateUserSubscription(sub.Subscription); err != nil {
			return fmt.Errorf("%w: invalid subscription token for Plan subscription %q: %v", ErrInvalidState, sub.ID, err)
		}
		if sub.Subscription.Token != "" {
			if _, dup := subscriptionTokens[sub.Subscription.Token]; dup {
				return fmt.Errorf("%w: duplicate subscription token", ErrInvalidState)
			}
			subscriptionTokens[sub.Subscription.Token] = struct{}{}
		}
		if _, exists := globalIDs[sub.ID]; exists {
			return fmt.Errorf("%w: entity ID is reused", ErrInvalidState)
		}
		user, userExists := userIDs[sub.UserID]
		if !userExists || IsSystemAdministrator(user) {
			return fmt.Errorf("%w: Plan subscription references an invalid user", ErrInvalidState)
		}
		if _, planExists := plansByID[sub.PlanID]; !planExists {
			return fmt.Errorf("%w: Plan subscription references a missing Plan", ErrInvalidState)
		}
		pair := sub.UserID + "\x00" + sub.PlanID
		if _, dup := userPlanPairs[pair]; dup {
			return fmt.Errorf("%w: user is already assigned to this Plan", ErrInvalidState)
		}
		globalIDs[sub.ID] = struct{}{}
		userPlanPairs[pair] = struct{}{}
		subsByID[sub.ID] = sub
	}

	// Verify 1:1 linkage between PlanSubscriptions, Plan.Nodes, and Memberships.
	subNodesSeen := make(map[string]map[string]struct{}, len(subsByID))
	for _, node := range state.ProxyNodes {
		for _, membership := range node.Memberships {
			if membership.PlanSubscriptionID == "" {
				continue
			}
			sub, exists := subsByID[membership.PlanSubscriptionID]
			if !exists {
				return fmt.Errorf("%w: Membership references a missing Plan subscription", ErrInvalidState)
			}
			if membership.UserID != sub.UserID {
				return fmt.Errorf("%w: Membership user does not match its Plan subscription", ErrInvalidState)
			}
			if _, inPlan := planNodeSet[sub.PlanID][node.ID]; !inPlan {
				return fmt.Errorf("%w: Membership exists on a Proxy Node not in its Plan", ErrInvalidState)
			}
			if subNodesSeen[sub.ID] == nil {
				subNodesSeen[sub.ID] = make(map[string]struct{})
			}
			subNodesSeen[sub.ID][node.ID] = struct{}{}
		}
	}
	for _, sub := range state.PlanSubscriptions {
		expected := planNodeSet[sub.PlanID]
		seen := subNodesSeen[sub.ID]
		if len(seen) != len(expected) {
			return fmt.Errorf("%w: Plan subscription %q is missing node credentials", ErrInvalidState, sub.ID)
		}
	}
	return nil
}

func (s *Store) Plans() []Plan {
	s.mu.RLock()
	defer s.mu.RUnlock()
	plans := cloneState(State{Plans: s.state.Plans}).Plans
	sort.Slice(plans, func(i, j int) bool {
		return strings.ToLower(plans[i].Name) < strings.ToLower(plans[j].Name)
	})
	return plans
}

func (s *Store) Plan(planID string) (Plan, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, plan := range s.state.Plans {
		if plan.ID == planID {
			return cloneState(State{Plans: []Plan{plan}}).Plans[0], true
		}
	}
	return Plan{}, false
}

func (s *Store) PlanSubscriptions() []PlanSubscription {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneState(State{PlanSubscriptions: s.state.PlanSubscriptions}).PlanSubscriptions
}

func (s *Store) PlanSubscription(subscriptionID string) (PlanSubscription, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sub := range s.state.PlanSubscriptions {
		if sub.ID == subscriptionID {
			return cloneState(State{PlanSubscriptions: []PlanSubscription{sub}}).PlanSubscriptions[0], true
		}
	}
	return PlanSubscription{}, false
}

func (s *Store) UserPlanSubscriptions(userID string) []PlanSubscription {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []PlanSubscription
	for _, sub := range s.state.PlanSubscriptions {
		if sub.UserID == userID {
			result = append(result, sub)
		}
	}
	return cloneState(State{PlanSubscriptions: result}).PlanSubscriptions
}

func normalizePlanNodes(state State, inputs []PlanNodeInput) ([]PlanNode, error) {
	proxyExists := make(map[string]struct{}, len(state.ProxyNodes))
	for _, node := range state.ProxyNodes {
		proxyExists[node.ID] = struct{}{}
	}
	seen := make(map[string]struct{}, len(inputs))
	nodes := make([]PlanNode, 0, len(inputs))
	for _, item := range inputs {
		id := strings.TrimSpace(item.ProxyNodeID)
		if _, exists := proxyExists[id]; !exists {
			return nil, fmt.Errorf("%w: Proxy Node does not exist", ErrNotFound)
		}
		if _, dup := seen[id]; dup {
			return nil, fmt.Errorf("%w: duplicate Proxy Node in Plan", ErrInvalidState)
		}
		if item.TrafficMultiplierMilli > MaxTrafficMultiplierMilli {
			return nil, fmt.Errorf("%w: traffic multiplier must be between 0 and 100", ErrInvalidState)
		}
		seen[id] = struct{}{}
		nodes = append(nodes, PlanNode{
			ProxyNodeID:            id,
			TrafficMultiplierMilli: item.TrafficMultiplierMilli,
		})
	}
	return nodes, nil
}

func (s *Store) CreatePlan(input CreatePlanInput) (Plan, error) {
	name := normalizeDisplayName(input.Name)
	if !validDisplayName(name) {
		return Plan{}, fmt.Errorf("%w: invalid Plan name", ErrInvalidState)
	}
	id, err := randomID("pln")
	if err != nil {
		return Plan{}, err
	}
	var created Plan
	err = s.mutateUser(func(state *State) error {
		for _, existing := range state.Plans {
			if displayNameKey(existing.Name) == displayNameKey(name) {
				return fmt.Errorf("%w: a Plan with this name already exists", ErrConflict)
			}
		}
		nodes, err := normalizePlanNodes(*state, input.Nodes)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		created = Plan{
			ID:                id,
			Name:              name,
			MonthlyQuotaBytes: input.MonthlyQuotaBytes,
			Nodes:             nodes,
			CreatedAt:         now,
			UpdatedAt:         now,
		}
		state.Plans = append(state.Plans, created)
		return nil
	})
	return created, err
}

func (s *Store) UpdatePlan(planID string, input UpdatePlanInput) (Plan, error) {
	name := normalizeDisplayName(input.Name)
	if !validDisplayName(name) {
		return Plan{}, fmt.Errorf("%w: invalid Plan name", ErrInvalidState)
	}
	var updated Plan
	err := s.mutateUser(func(state *State) error {
		planIndex := slices.IndexFunc(state.Plans, func(p Plan) bool { return p.ID == planID })
		if planIndex < 0 {
			return ErrNotFound
		}
		for _, existing := range state.Plans {
			if existing.ID != planID && displayNameKey(existing.Name) == displayNameKey(name) {
				return fmt.Errorf("%w: a Plan with this name already exists", ErrConflict)
			}
		}
		nodes, err := normalizePlanNodes(*state, input.Nodes)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		plan := &state.Plans[planIndex]
		plan.Name = name
		plan.MonthlyQuotaBytes = input.MonthlyQuotaBytes
		plan.Nodes = nodes
		plan.UpdatedAt = now
		if err := reconcilePlanMemberships(state, planID, now); err != nil {
			return err
		}
		updated = *plan
		return nil
	})
	return updated, err
}

func (s *Store) DeletePlan(planID string) error {
	return s.mutateUser(func(state *State) error {
		planIndex := slices.IndexFunc(state.Plans, func(p Plan) bool { return p.ID == planID })
		if planIndex < 0 {
			return ErrNotFound
		}
		state.Plans = append(state.Plans[:planIndex], state.Plans[planIndex+1:]...)
		removedSubs := make(map[string]struct{})
		state.PlanSubscriptions = slices.DeleteFunc(state.PlanSubscriptions, func(sub PlanSubscription) bool {
			if sub.PlanID == planID {
				removedSubs[sub.ID] = struct{}{}
				return true
			}
			return false
		})
		if len(removedSubs) > 0 {
			now := s.now().UTC()
			for nodeIndex := range state.ProxyNodes {
				node := &state.ProxyNodes[nodeIndex]
				before := len(node.Memberships)
				node.Memberships = slices.DeleteFunc(node.Memberships, func(m Membership) bool {
					_, gone := removedSubs[m.PlanSubscriptionID]
					return gone
				})
				if len(node.Memberships) != before {
					node.UpdatedAt = now
				}
			}
		}
		return nil
	})
}

func (s *Store) AssignPlan(input AssignPlanInput) (PlanSubscription, error) {
	if input.UserID == SystemAdministratorUserID {
		return PlanSubscription{}, fmt.Errorf("%w: administrator user is immutable", ErrConflict)
	}
	if err := validateMembershipPlan(MembershipPlan{
		SubscriptionValue: input.SubscriptionValue,
		SubscriptionUnit:  input.SubscriptionUnit,
	}); err != nil {
		return PlanSubscription{}, err
	}
	subID, err := randomID("usp")
	if err != nil {
		return PlanSubscription{}, err
	}
	var created PlanSubscription
	err = s.mutateUser(func(state *State) error {
		if !slices.ContainsFunc(state.Users, func(u User) bool { return u.ID == input.UserID }) {
			return ErrNotFound
		}
		planIndex := slices.IndexFunc(state.Plans, func(p Plan) bool { return p.ID == input.PlanID })
		if planIndex < 0 {
			return ErrNotFound
		}
		if slices.ContainsFunc(state.PlanSubscriptions, func(sub PlanSubscription) bool {
			return sub.UserID == input.UserID && sub.PlanID == input.PlanID
		}) {
			return fmt.Errorf("%w: user is already assigned to this Plan", ErrConflict)
		}
		now := s.now().UTC()
		today := billingDate(now)
		subToken, err := uniqueSubscriptionTokenForState(state)
		if err != nil {
			return err
		}
		created = PlanSubscription{
			ID:                   subID,
			UserID:               input.UserID,
			PlanID:               input.PlanID,
			Subscription:         UserSubscription{Token: subToken, UpdatedAt: now},
			QuotaAnchorDay:       today.Day(),
			QuotaPeriodStartedOn: today,
			QuotaResetsAfter:     addCalendarMonths(today, 1),
			CreatedAt:            now,
			UpdatedAt:            now,
		}
		if input.SubscriptionValue > 0 {
			created.SubscriptionStartedAt = now.Truncate(time.Second)
			created.SubscriptionEndsAfter = subscriptionDeadline(now, input.SubscriptionValue, input.SubscriptionUnit)
			created.SubscriptionValue = input.SubscriptionValue
			created.SubscriptionUnit = input.SubscriptionUnit
		}
		state.PlanSubscriptions = append(state.PlanSubscriptions, created)
		return reconcilePlanMemberships(state, input.PlanID, now)
	})
	return created, err
}

func (s *Store) RemovePlanSubscription(subscriptionID string) error {
	return s.mutateUser(func(state *State) error {
		index := slices.IndexFunc(state.PlanSubscriptions, func(sub PlanSubscription) bool { return sub.ID == subscriptionID })
		if index < 0 {
			return ErrNotFound
		}
		state.PlanSubscriptions = append(state.PlanSubscriptions[:index], state.PlanSubscriptions[index+1:]...)
		now := s.now().UTC()
		for nodeIndex := range state.ProxyNodes {
			node := &state.ProxyNodes[nodeIndex]
			before := len(node.Memberships)
			node.Memberships = slices.DeleteFunc(node.Memberships, func(m Membership) bool {
				return m.PlanSubscriptionID == subscriptionID
			})
			if len(node.Memberships) != before {
				node.UpdatedAt = now
			}
		}
		return nil
	})
}

// SyncPlanSubscribers atomically reconciles the set of users subscribed to a
// Plan: existing subscribers remaining in the set are preserved untouched,
// unchecked subscribers are removed with their memberships, and newly checked
// users are assigned using the provided expiration settings.
func (s *Store) SyncPlanSubscribers(planID string, input SyncPlanSubscribersInput) error {
	if err := validateMembershipPlan(MembershipPlan{
		SubscriptionValue: input.SubscriptionValue,
		SubscriptionUnit:  input.SubscriptionUnit,
	}); err != nil {
		return err
	}
	desired := make([]string, 0, len(input.UserIDs))
	desiredSet := make(map[string]struct{}, len(input.UserIDs))
	for _, raw := range input.UserIDs {
		userID := strings.TrimSpace(raw)
		if userID == "" {
			continue
		}
		if userID == SystemAdministratorUserID {
			return fmt.Errorf("%w: administrator user is immutable", ErrConflict)
		}
		if _, dup := desiredSet[userID]; dup {
			continue
		}
		desiredSet[userID] = struct{}{}
		desired = append(desired, userID)
	}
	return s.mutateUser(func(state *State) error {
		if !slices.ContainsFunc(state.Plans, func(p Plan) bool { return p.ID == planID }) {
			return ErrNotFound
		}
		existingUsers := make(map[string]struct{}, len(state.Users))
		for _, u := range state.Users {
			existingUsers[u.ID] = struct{}{}
		}
		for _, userID := range desired {
			if _, ok := existingUsers[userID]; !ok {
				return ErrNotFound
			}
		}
		now := s.now().UTC()
		today := billingDate(now)
		removedSubIDs := make(map[string]struct{})
		alreadyAssigned := make(map[string]struct{})
		kept := state.PlanSubscriptions[:0]
		for _, sub := range state.PlanSubscriptions {
			if sub.PlanID != planID {
				kept = append(kept, sub)
				continue
			}
			if _, want := desiredSet[sub.UserID]; want {
				alreadyAssigned[sub.UserID] = struct{}{}
				kept = append(kept, sub)
			} else {
				removedSubIDs[sub.ID] = struct{}{}
			}
		}
		state.PlanSubscriptions = kept
		if len(removedSubIDs) > 0 {
			for nodeIndex := range state.ProxyNodes {
				node := &state.ProxyNodes[nodeIndex]
				before := len(node.Memberships)
				node.Memberships = slices.DeleteFunc(node.Memberships, func(m Membership) bool {
					_, gone := removedSubIDs[m.PlanSubscriptionID]
					return gone
				})
				if len(node.Memberships) != before {
					node.UpdatedAt = now
				}
			}
		}
		addedAny := false
		for _, userID := range desired {
			if _, exists := alreadyAssigned[userID]; exists {
				continue
			}
			subID, err := randomID("usp")
			if err != nil {
				return err
			}
			subToken, err := uniqueSubscriptionTokenForState(state)
			if err != nil {
				return err
			}
			created := PlanSubscription{
				ID:                   subID,
				UserID:               userID,
				PlanID:               planID,
				Subscription:         UserSubscription{Token: subToken, UpdatedAt: now},
				QuotaAnchorDay:       today.Day(),
				QuotaPeriodStartedOn: today,
				QuotaResetsAfter:     addCalendarMonths(today, 1),
				CreatedAt:            now,
				UpdatedAt:            now,
			}
			if input.SubscriptionValue > 0 {
				created.SubscriptionStartedAt = now.Truncate(time.Second)
				created.SubscriptionEndsAfter = subscriptionDeadline(now, input.SubscriptionValue, input.SubscriptionUnit)
				created.SubscriptionValue = input.SubscriptionValue
				created.SubscriptionUnit = input.SubscriptionUnit
			}
			state.PlanSubscriptions = append(state.PlanSubscriptions, created)
			addedAny = true
		}
		if addedAny {
			return reconcilePlanMemberships(state, planID, now)
		}
		return nil
	})
}

// SyncUserPlans atomically reconciles the set of Plans assigned to a user:
// existing subscriptions remaining in the set are preserved untouched,
// unchecked Plans are removed with their memberships, and newly checked Plans
// are assigned using the provided expiration settings.
func (s *Store) SyncUserPlans(userID string, input SyncUserPlansInput) error {
	if userID == SystemAdministratorUserID {
		return fmt.Errorf("%w: administrator user is immutable", ErrConflict)
	}
	if err := validateMembershipPlan(MembershipPlan{
		SubscriptionValue: input.SubscriptionValue,
		SubscriptionUnit:  input.SubscriptionUnit,
	}); err != nil {
		return err
	}
	desired := make([]string, 0, len(input.PlanIDs))
	desiredSet := make(map[string]struct{}, len(input.PlanIDs))
	for _, raw := range input.PlanIDs {
		planID := strings.TrimSpace(raw)
		if planID == "" {
			continue
		}
		if _, dup := desiredSet[planID]; dup {
			continue
		}
		desiredSet[planID] = struct{}{}
		desired = append(desired, planID)
	}
	return s.mutateUser(func(state *State) error {
		if !slices.ContainsFunc(state.Users, func(u User) bool { return u.ID == userID }) {
			return ErrNotFound
		}
		existingPlans := make(map[string]struct{}, len(state.Plans))
		for _, p := range state.Plans {
			existingPlans[p.ID] = struct{}{}
		}
		for _, planID := range desired {
			if _, ok := existingPlans[planID]; !ok {
				return ErrNotFound
			}
		}
		now := s.now().UTC()
		today := billingDate(now)
		removedSubIDs := make(map[string]struct{})
		alreadyAssigned := make(map[string]struct{})
		kept := state.PlanSubscriptions[:0]
		for _, sub := range state.PlanSubscriptions {
			if sub.UserID != userID {
				kept = append(kept, sub)
				continue
			}
			if _, want := desiredSet[sub.PlanID]; want {
				alreadyAssigned[sub.PlanID] = struct{}{}
				kept = append(kept, sub)
			} else {
				removedSubIDs[sub.ID] = struct{}{}
			}
		}
		state.PlanSubscriptions = kept
		if len(removedSubIDs) > 0 {
			for nodeIndex := range state.ProxyNodes {
				node := &state.ProxyNodes[nodeIndex]
				before := len(node.Memberships)
				node.Memberships = slices.DeleteFunc(node.Memberships, func(m Membership) bool {
					_, gone := removedSubIDs[m.PlanSubscriptionID]
					return gone
				})
				if len(node.Memberships) != before {
					node.UpdatedAt = now
				}
			}
		}
		addedPlanIDs := make([]string, 0)
		for _, planID := range desired {
			if _, exists := alreadyAssigned[planID]; exists {
				continue
			}
			subID, err := randomID("usp")
			if err != nil {
				return err
			}
			subToken, err := uniqueSubscriptionTokenForState(state)
			if err != nil {
				return err
			}
			created := PlanSubscription{
				ID:                   subID,
				UserID:               userID,
				PlanID:               planID,
				Subscription:         UserSubscription{Token: subToken, UpdatedAt: now},
				QuotaAnchorDay:       today.Day(),
				QuotaPeriodStartedOn: today,
				QuotaResetsAfter:     addCalendarMonths(today, 1),
				CreatedAt:            now,
				UpdatedAt:            now,
			}
			if input.SubscriptionValue > 0 {
				created.SubscriptionStartedAt = now.Truncate(time.Second)
				created.SubscriptionEndsAfter = subscriptionDeadline(now, input.SubscriptionValue, input.SubscriptionUnit)
				created.SubscriptionValue = input.SubscriptionValue
				created.SubscriptionUnit = input.SubscriptionUnit
			}
			state.PlanSubscriptions = append(state.PlanSubscriptions, created)
			addedPlanIDs = append(addedPlanIDs, planID)
		}
		for _, planID := range addedPlanIDs {
			if err := reconcilePlanMemberships(state, planID, now); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) PlanSubscriptionByToken(token string) (PlanSubscription, bool) {
	token = strings.TrimSpace(token)
	if !validID(token, "sub_") {
		return PlanSubscription{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	index, exists := s.planSubscriptionTokenIndex[token]
	if !exists || index < 0 || index >= len(s.state.PlanSubscriptions) {
		return PlanSubscription{}, false
	}
	return cloneState(State{PlanSubscriptions: []PlanSubscription{s.state.PlanSubscriptions[index]}}).PlanSubscriptions[0], true
}

func (s *Store) PlanSubscriptionProjection(subscriptionID string) (SubscriptionProjection, PlanSubscription, Plan, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	subIndex := slices.IndexFunc(s.state.PlanSubscriptions, func(sub PlanSubscription) bool { return sub.ID == subscriptionID })
	if subIndex < 0 {
		return SubscriptionProjection{}, PlanSubscription{}, Plan{}, false
	}
	sub := cloneState(State{PlanSubscriptions: []PlanSubscription{s.state.PlanSubscriptions[subIndex]}}).PlanSubscriptions[0]
	userIndex, userExists := s.userIndex[sub.UserID]
	if !userExists || userIndex < 0 || userIndex >= len(s.state.Users) {
		return SubscriptionProjection{}, PlanSubscription{}, Plan{}, false
	}
	planIndex := slices.IndexFunc(s.state.Plans, func(p Plan) bool { return p.ID == sub.PlanID })
	if planIndex < 0 {
		return SubscriptionProjection{}, PlanSubscription{}, Plan{}, false
	}
	plan := cloneState(State{Plans: []Plan{s.state.Plans[planIndex]}}).Plans[0]
	projection := SubscriptionProjection{
		User:              cloneState(State{Users: []User{s.state.Users[userIndex]}}).Users[0],
		Plans:             []Plan{plan},
		PlanSubscriptions: []PlanSubscription{sub},
		Policy:            cloneState(State{SubscriptionPolicy: s.state.SubscriptionPolicy}).SubscriptionPolicy,
		AppliedProxyNodes: make(map[string]ProxyNode),
	}
	if projection.Policy.DefaultAction == "" {
		projection.Policy.DefaultAction = SubscriptionProxy
	}
	for _, node := range s.state.ProxyNodes {
		if !slices.ContainsFunc(node.Memberships, func(m Membership) bool { return m.PlanSubscriptionID == subscriptionID }) {
			continue
		}
		projection.ProxyNodes = append(projection.ProxyNodes, cloneProxyNode(node))
	}
	for _, node := range s.state.AppliedProxyNodes {
		if slices.ContainsFunc(projection.ProxyNodes, func(candidate ProxyNode) bool { return candidate.ID == node.ID }) {
			projection.AppliedProxyNodes[node.ID] = cloneProxyNode(node)
		}
	}
	return projection, sub, plan, true
}

func (s *Store) RotatePlanSubscriptionToken(subscriptionID string) (UserSubscription, error) {
	var updated UserSubscription
	err := s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		token, err := uniqueSubscriptionTokenForState(state)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		sub.Subscription = UserSubscription{Token: token, UpdatedAt: now}
		sub.UpdatedAt = now
		updated = sub.Subscription
		return nil
	})
	return updated, err
}

func (s *Store) RevokePlanSubscriptionToken(subscriptionID string) error {
	return s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		now := s.now().UTC()
		sub.Subscription.Token = ""
		sub.Subscription.UpdatedAt = now
		sub.UpdatedAt = now
		return nil
	})
}

func (s *Store) ResetPlanSubscriptionLinkAndCredentials(subscriptionID string) (UserSubscription, int, error) {
	var updated UserSubscription
	rotated := 0
	err := s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		token, err := uniqueSubscriptionTokenForState(state)
		if err != nil {
			return err
		}
		now := s.now().UTC()
		sub.Subscription = UserSubscription{Token: token, UpdatedAt: now}
		sub.UpdatedAt = now
		updated = sub.Subscription
		for nodeIndex := range state.ProxyNodes {
			node := &state.ProxyNodes[nodeIndex]
			nodeChanged := false
			for mIndex := range node.Memberships {
				if node.Memberships[mIndex].PlanSubscriptionID != subscriptionID {
					continue
				}
				if err := resetSpecificMembershipCredential(state, node, &node.Memberships[mIndex]); err != nil {
					return err
				}
				rotated++
				nodeChanged = true
			}
			if nodeChanged {
				node.UpdatedAt = now
			}
		}
		return nil
	})
	return updated, rotated, err
}

func (s *Store) ExtendPlanSubscription(subscriptionID string, value int, unit SubscriptionUnit) error {
	if value <= 0 {
		return fmt.Errorf("%w: invalid subscription extension", ErrInvalidState)
	}
	if err := validateMembershipPlan(MembershipPlan{SubscriptionValue: value, SubscriptionUnit: unit}); err != nil {
		return err
	}
	return s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		now := s.now().UTC()
		if sub.SubscriptionEndsAfter.IsZero() {
			return fmt.Errorf("%w: non-expiring subscription cannot be extended", ErrConflict)
		}
		if !now.Before(sub.SubscriptionEndsAfter) {
			return ErrNotFound
		}
		sub.SubscriptionEndsAfter = extendSubscriptionDeadline(sub.SubscriptionEndsAfter, value, unit)
		sub.UpdatedAt = now
		syncPlanSubscriptionMirrors(state, *sub, now)
		return nil
	})
}

func (s *Store) UpdatePlanSubscriptionExpiry(subscriptionID string, value int, unit SubscriptionUnit) error {
	if err := validateMembershipPlan(MembershipPlan{SubscriptionValue: value, SubscriptionUnit: unit}); err != nil {
		return err
	}
	return s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		now := s.now().UTC()
		if !sub.SubscriptionEndsAfter.IsZero() && !now.Before(sub.SubscriptionEndsAfter) {
			return ErrNotFound
		}
		if value > 0 {
			sub.SubscriptionStartedAt = now.Truncate(time.Second)
			sub.SubscriptionEndsAfter = subscriptionDeadline(now, value, unit)
			sub.SubscriptionValue = value
			sub.SubscriptionUnit = unit
		} else {
			sub.SubscriptionStartedAt = time.Time{}
			sub.SubscriptionEndsAfter = time.Time{}
			sub.SubscriptionValue = 0
			sub.SubscriptionUnit = ""
		}
		sub.UpdatedAt = now
		syncPlanSubscriptionMirrors(state, *sub, now)
		return nil
	})
}

func (s *Store) CompensatePlanSubscriptions(planID string, subscriptionIDs []string, value int, unit SubscriptionUnit) (int, error) {
	if value <= 0 {
		return 0, fmt.Errorf("%w: invalid subscription extension", ErrInvalidState)
	}
	if err := validateMembershipPlan(MembershipPlan{SubscriptionValue: value, SubscriptionUnit: unit}); err != nil {
		return 0, err
	}
	if len(subscriptionIDs) == 0 {
		return 0, fmt.Errorf("%w: select at least one subscription to compensate", ErrInvalidState)
	}
	selected := make(map[string]struct{}, len(subscriptionIDs))
	for _, id := range subscriptionIDs {
		id = strings.TrimSpace(id)
		if !validID(id, "usp_") {
			return 0, fmt.Errorf("%w: invalid Plan subscription ID", ErrInvalidState)
		}
		selected[id] = struct{}{}
	}
	extended := 0
	err := s.mutateUser(func(state *State) error {
		if !slices.ContainsFunc(state.Plans, func(p Plan) bool { return p.ID == planID }) {
			return ErrNotFound
		}
		now := s.now().UTC()
		targets := make([]*PlanSubscription, 0, len(selected))
		for index := range state.PlanSubscriptions {
			sub := &state.PlanSubscriptions[index]
			if sub.PlanID != planID {
				continue
			}
			if _, want := selected[sub.ID]; !want {
				continue
			}
			if sub.SubscriptionEndsAfter.IsZero() || !now.Before(sub.SubscriptionEndsAfter) {
				return fmt.Errorf("%w: selected subscription is no longer eligible for compensation", ErrConflict)
			}
			targets = append(targets, sub)
		}
		if len(targets) != len(selected) {
			return fmt.Errorf("%w: selected subscription is no longer eligible for compensation", ErrConflict)
		}
		for _, sub := range targets {
			sub.SubscriptionEndsAfter = extendSubscriptionDeadline(sub.SubscriptionEndsAfter, value, unit)
			sub.UpdatedAt = now
			syncPlanSubscriptionMirrors(state, *sub, now)
			extended++
		}
		return nil
	})
	return extended, err
}

func (s *Store) CompensateProxyNodePlanSubscriptions(nodeID string, subscriptionIDs []string, value int, unit SubscriptionUnit) (int, error) {
	if value <= 0 {
		return 0, fmt.Errorf("%w: invalid subscription extension", ErrInvalidState)
	}
	if err := validateMembershipPlan(MembershipPlan{SubscriptionValue: value, SubscriptionUnit: unit}); err != nil {
		return 0, err
	}
	if len(subscriptionIDs) == 0 {
		return 0, fmt.Errorf("%w: select at least one subscription to compensate", ErrInvalidState)
	}
	selected := make(map[string]struct{}, len(subscriptionIDs))
	for _, id := range subscriptionIDs {
		id = strings.TrimSpace(id)
		if !validID(id, "usp_") {
			return 0, fmt.Errorf("%w: invalid Plan subscription ID", ErrInvalidState)
		}
		selected[id] = struct{}{}
	}
	extended := 0
	err := s.mutateUser(func(state *State) error {
		nodeIndex := slices.IndexFunc(state.ProxyNodes, func(n ProxyNode) bool { return n.ID == nodeID })
		if nodeIndex < 0 {
			return ErrNotFound
		}
		allowedOnNode := make(map[string]struct{})
		for _, m := range state.ProxyNodes[nodeIndex].Memberships {
			if m.PlanSubscriptionID != "" {
				allowedOnNode[m.PlanSubscriptionID] = struct{}{}
			}
		}
		now := s.now().UTC()
		targets := make([]*PlanSubscription, 0, len(selected))
		for index := range state.PlanSubscriptions {
			sub := &state.PlanSubscriptions[index]
			if _, want := selected[sub.ID]; !want {
				continue
			}
			if _, onNode := allowedOnNode[sub.ID]; !onNode {
				return fmt.Errorf("%w: selected subscription does not include this Proxy Node", ErrConflict)
			}
			if sub.SubscriptionEndsAfter.IsZero() || !now.Before(sub.SubscriptionEndsAfter) {
				return fmt.Errorf("%w: selected subscription is no longer eligible for compensation", ErrConflict)
			}
			targets = append(targets, sub)
		}
		if len(targets) != len(selected) {
			return fmt.Errorf("%w: selected subscription is no longer eligible for compensation", ErrConflict)
		}
		for _, sub := range targets {
			sub.SubscriptionEndsAfter = extendSubscriptionDeadline(sub.SubscriptionEndsAfter, value, unit)
			sub.UpdatedAt = now
			syncPlanSubscriptionMirrors(state, *sub, now)
			extended++
		}
		return nil
	})
	return extended, err
}

func (s *Store) ResetPlanSubscriptionTraffic(subscriptionID string) (bool, error) {
	configurationChanged := false
	err := s.mutateBilling(func(state *State) (bool, error) {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return false, ErrNotFound
		}
		now := s.now().UTC()
		if !sub.SubscriptionEndsAfter.IsZero() && !now.Before(sub.SubscriptionEndsAfter) {
			return false, ErrNotFound
		}
		sub.UsedBytes = 0
		if sub.DisabledReason == MembershipQuotaReached {
			sub.DisabledReason = MembershipEnabled
			configurationChanged = true
		}
		sub.UpdatedAt = now
		syncPlanSubscriptionMirrors(state, *sub, now)
		return configurationChanged, nil
	})
	return configurationChanged, err
}

func (s *Store) ResetPlanSubscriptionCredentials(subscriptionID string) (int, error) {
	rotated := 0
	err := s.mutateUser(func(state *State) error {
		sub := planSubscriptionByID(state, subscriptionID)
		if sub == nil {
			return ErrNotFound
		}
		now := s.now().UTC()
		for nodeIndex := range state.ProxyNodes {
			node := &state.ProxyNodes[nodeIndex]
			for mIndex := range node.Memberships {
				if node.Memberships[mIndex].PlanSubscriptionID != subscriptionID {
					continue
				}
				if err := resetSpecificMembershipCredential(state, node, &node.Memberships[mIndex]); err != nil {
					return err
				}
				node.UpdatedAt = now
				rotated++
			}
		}
		sub.UpdatedAt = now
		return nil
	})
	return rotated, err
}

func planByID(state *State, planID string) *Plan {
	for index := range state.Plans {
		if state.Plans[index].ID == planID {
			return &state.Plans[index]
		}
	}
	return nil
}

func planSubscriptionByID(state *State, subscriptionID string) *PlanSubscription {
	for index := range state.PlanSubscriptions {
		if state.PlanSubscriptions[index].ID == subscriptionID {
			return &state.PlanSubscriptions[index]
		}
	}
	return nil
}

func planNodeMultiplier(plan Plan, nodeID string) (uint32, bool) {
	for _, node := range plan.Nodes {
		if node.ProxyNodeID == nodeID {
			return node.TrafficMultiplierMilli, true
		}
	}
	return 0, false
}

func syncPlanSubscriptionMirrors(state *State, sub PlanSubscription, now time.Time) {
	plan := planByID(state, sub.PlanID)
	var quota uint64
	if plan != nil {
		quota = plan.MonthlyQuotaBytes
	}
	for nodeIndex := range state.ProxyNodes {
		node := &state.ProxyNodes[nodeIndex]
		changed := false
		for mIndex := range node.Memberships {
			m := &node.Memberships[mIndex]
			if m.PlanSubscriptionID != sub.ID {
				continue
			}
			m.MonthlyQuotaBytes = quota
			m.UsedBytes = sub.UsedBytes
			m.QuotaAnchorDay = sub.QuotaAnchorDay
			m.QuotaPeriodStartedOn = sub.QuotaPeriodStartedOn
			m.QuotaResetsAfter = sub.QuotaResetsAfter
			m.SubscriptionStartedAt = sub.SubscriptionStartedAt
			m.SubscriptionEndsAfter = sub.SubscriptionEndsAfter
			m.SubscriptionValue = sub.SubscriptionValue
			m.SubscriptionUnit = sub.SubscriptionUnit
			m.DisabledReason = sub.DisabledReason
			changed = true
		}
		if changed && !now.IsZero() {
			node.UpdatedAt = now
		}
	}
}

// reconcilePlanMemberships ensures every PlanSubscription for planID has
// exactly one Membership on each ProxyNode in the Plan (adding fresh
// credentials for added nodes, removing stale credentials for removed nodes)
// and re-evaluates quota_reached status against the Plan's current quota.
func reconcilePlanMemberships(state *State, planID string, now time.Time) error {
	plan := planByID(state, planID)
	if plan == nil {
		return ErrNotFound
	}
	wantedNodes := make(map[string]struct{}, len(plan.Nodes))
	for _, pn := range plan.Nodes {
		wantedNodes[pn.ProxyNodeID] = struct{}{}
	}
	for subIndex := range state.PlanSubscriptions {
		sub := &state.PlanSubscriptions[subIndex]
		if sub.PlanID != planID {
			continue
		}
		if sub.DisabledReason != MembershipExpired {
			if plan.MonthlyQuotaBytes > 0 && sub.UsedBytes >= plan.MonthlyQuotaBytes {
				sub.DisabledReason = MembershipQuotaReached
			} else {
				sub.DisabledReason = MembershipEnabled
			}
		}
		sub.UpdatedAt = now
		for nodeIndex := range state.ProxyNodes {
			node := &state.ProxyNodes[nodeIndex]
			_, inPlan := wantedNodes[node.ID]
			existingIdx := slices.IndexFunc(node.Memberships, func(m Membership) bool {
				return m.PlanSubscriptionID == sub.ID
			})
			if !inPlan {
				if existingIdx >= 0 {
					node.Memberships = append(node.Memberships[:existingIdx], node.Memberships[existingIdx+1:]...)
					node.UpdatedAt = now
				}
				continue
			}
			if existingIdx < 0 {
				created, err := newMembershipForPlanSubscription(state, node, *sub, plan.MonthlyQuotaBytes, now)
				if err != nil {
					return err
				}
				administratorIndex := slices.IndexFunc(node.Memberships, func(m Membership) bool {
					return m.UserID == SystemAdministratorUserID
				})
				if administratorIndex < 0 {
					node.Memberships = append(node.Memberships, created)
				} else {
					node.Memberships = slices.Insert(node.Memberships, administratorIndex, created)
				}
				node.UpdatedAt = now
			}
		}
		syncPlanSubscriptionMirrors(state, *sub, now)
	}
	return nil
}

func newMembershipForPlanSubscription(
	state *State,
	node *ProxyNode,
	sub PlanSubscription,
	monthlyQuotaBytes uint64,
	now time.Time,
) (Membership, error) {
	membershipID, err := randomID("mem")
	if err != nil {
		return Membership{}, err
	}
	activeEndpoint := node.Entrance.Endpoint
	if state != nil {
		if appliedEndpoint, exists := appliedEntranceEndpoint(*state, node.ID); exists {
			activeEndpoint = appliedEndpoint
		}
	}
	credential, err := generateCredential(activeEndpoint)
	if err != nil {
		return Membership{}, err
	}
	created := Membership{
		ID:                    membershipID,
		UserID:                sub.UserID,
		PlanSubscriptionID:    sub.ID,
		Credential:            credential,
		MonthlyQuotaBytes:     monthlyQuotaBytes,
		UsedBytes:             sub.UsedBytes,
		QuotaAnchorDay:        sub.QuotaAnchorDay,
		QuotaPeriodStartedOn:  sub.QuotaPeriodStartedOn,
		QuotaResetsAfter:      sub.QuotaResetsAfter,
		SubscriptionStartedAt: sub.SubscriptionStartedAt,
		SubscriptionEndsAfter: sub.SubscriptionEndsAfter,
		SubscriptionValue:     sub.SubscriptionValue,
		SubscriptionUnit:      sub.SubscriptionUnit,
		DisabledReason:        sub.DisabledReason,
		CreatedAt:             now.UTC(),
	}
	if credentialShapeChanged(activeEndpoint, node.Entrance.Endpoint) {
		pending, pendingErr := generateCredential(node.Entrance.Endpoint)
		if pendingErr != nil {
			return Membership{}, pendingErr
		}
		created.PendingCredential = &pending
	}
	return created, nil
}

// migrateSchemaV22 performs the clean cutover to Plan-based shared quotas:
// removes all ordinary end-user per-node Memberships while keeping all Users,
// subscription tokens, login identities, System Administrator access, and
// Proxy Node topologies intact.
func migrateSchemaV22(state *State) bool {
	changed := false
	for nodeIndex := range state.ProxyNodes {
		node := &state.ProxyNodes[nodeIndex]
		before := len(node.Memberships)
		node.Memberships = slices.DeleteFunc(node.Memberships, func(m Membership) bool {
			return m.UserID != SystemAdministratorUserID
		})
		if len(node.Memberships) != before {
			changed = true
		}
	}
	state.Plans = nil
	state.PlanSubscriptions = nil
	return changed
}
