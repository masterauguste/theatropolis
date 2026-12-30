package webui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/masterauguste/theatropolis/internal/proxynode"
)

type planView struct {
	ID                    string
	Name                  string
	Initial               string
	Tone                  string
	QuotaMode             string
	QuotaGiB              string
	QuotaLabel            string
	MonthlyQuotaBytes     uint64
	Nodes                 []planNodeView
	Subscribers           []planSubscriberView
	SubscriberCount       int
	FiniteSubscriberCount int
	CompensationSelected  int
}

type planNodeView struct {
	ProxyID         string
	ProxyName       string
	ProxyURL        string
	EntranceLabel   string
	EntranceAgent   string
	Initial         string
	Tone            string
	MultiplierMilli uint32
	MultiplierLabel string
	MultiplierInput string
}

type planNodeOptionView struct {
	ProxyID       string
	ProxyName     string
	EntranceLabel string
	EntranceAgent string
	Initial       string
	Tone          string
}

type planOptionView struct {
	PlanID     string
	Name       string
	Initial    string
	Tone       string
	QuotaLabel string
	NodeCount  int
}

type planSubscriberView struct {
	SubscriptionID        string
	UserID                string
	UserName              string
	UserURL               string
	Initial               string
	UsageBytes            uint64
	QuotaBytes            uint64
	UsagePercent          int
	UsageLabel            string
	QuotaLabel            string
	ResetLabel            string
	ResetAt               string
	ExpirationMode        string
	ExpirationLabel       string
	ExpirationAt          string
	SubscriptionValue     string
	SubscriptionUnit      string
	CanExtend             bool
	StatusLabel           string
	StatusClass           string
	SubscriptionStartedAt string
	SubscriptionEndsAfter string
	CompensationSelected  bool
}

type userPlanSubscriptionView struct {
	SubscriptionID    string
	PlanID            string
	PlanName          string
	Initial           string
	Tone              string
	UsageBytes        uint64
	QuotaBytes        uint64
	UsagePercent      int
	UsageLabel        string
	QuotaLabel        string
	ResetLabel        string
	ResetAt           string
	ExpirationMode    string
	ExpirationLabel   string
	ExpirationAt      string
	SubscriptionValue string
	SubscriptionUnit  string
	CanExtend         bool
	StatusLabel       string
	StatusClass       string
	Nodes             []userPlanNodeView
}

type userPlanNodeView struct {
	ProxyID         string
	ProxyName       string
	ProxyURL        string
	Initial         string
	Tone            string
	EntranceLabel   string
	EntranceAgent   string
	MultiplierLabel string
	AuthUser        string
	URIs            []credentialURIView
}

type endUserPortalPlanView struct {
	SubscriptionID      string
	PlanID              string
	PlanName            string
	Initial             string
	Tone                string
	SubscriptionEnabled bool
	ClashURL            string
	SurgeURL            string
	SingBoxURL          string
	QuotaBytes          uint64
	UsageLabel      string
	QuotaLabel      string
	UsagePercent    int
	ResetLabel      string
	ResetAt         string
	ExpirationLabel string
	ExpirationAt    string
	StatusLabel     string
	StatusClass     string
	Nodes           []endUserPortalNodeView
}

func planUsagePercent(used, quota uint64) int {
	if quota == 0 {
		return 0
	}
	if used >= quota {
		return 100
	}
	pct := int((used * 100) / quota)
	if used > 0 && pct == 0 {
		return 1
	}
	return pct
}

func planQuotaFields(monthlyQuotaBytes uint64) (mode, gb, label string) {
	if monthlyQuotaBytes == 0 {
		return "unlimited", "", "Unlimited"
	}
	gbValue := (monthlyQuotaBytes + quotaUnitBytes/2) / quotaUnitBytes
	if gbValue == 0 {
		gbValue = 1
	}
	return "limited", strconv.FormatUint(gbValue, 10), formatByteCount(monthlyQuotaBytes) + " / month"
}

func (h *Handler) plansPage(response http.ResponseWriter, request *http.Request) {
	session, ok := h.requireAuthentication(response, request)
	if !ok {
		return
	}
	state := h.proxyNodes.Snapshot()
	compensationEnd := h.now().In(proxynode.BillingLocation()).Truncate(time.Minute)
	compensationStart := compensationEnd.Add(-time.Hour)
	compStartStr := compensationStart.Format("2006-01-02T15:04")
	compEndStr := compensationEnd.Format("2006-01-02T15:04")

	nodeOptions := make([]planNodeOptionView, 0, len(state.ProxyNodes))
	nodeByID := make(map[string]planNodeOptionView, len(state.ProxyNodes))
	for _, node := range state.ProxyNodes {
		activeNode, active := h.proxyNodes.AppliedProxyNode(node.ID)
		if !active {
			activeNode = node
		}
		root, _ := proxyHop(activeNode, activeNode.Entrance.HopID)
		opt := planNodeOptionView{
			ProxyID:       node.ID,
			ProxyName:     node.Name,
			EntranceLabel: protocolLabel(activeNode.Entrance.Endpoint.Protocol),
			EntranceAgent: h.agentDisplayName(root.AgentID),
			Initial:       nodeInitial(node.Name),
			Tone:          nodeRoleTone(node.Name),
		}
		nodeOptions = append(nodeOptions, opt)
		nodeByID[node.ID] = opt
	}
	sort.Slice(nodeOptions, func(i, j int) bool {
		return strings.ToLower(nodeOptions[i].ProxyName) < strings.ToLower(nodeOptions[j].ProxyName)
	})

	userByID := make(map[string]proxynode.User, len(state.Users))
	userOptions := make([]nodeUserOptionView, 0, len(state.Users))
	for _, user := range state.Users {
		userByID[user.ID] = user
		if proxynode.IsSystemAdministrator(user) {
			continue
		}
		userOptions = append(userOptions, nodeUserOptionView{UserID: user.ID, Label: user.Name})
	}
	sort.Slice(userOptions, func(i, j int) bool {
		return strings.ToLower(userOptions[i].Label) < strings.ToLower(userOptions[j].Label)
	})

	subsByPlan := make(map[string][]proxynode.PlanSubscription)
	for _, sub := range state.PlanSubscriptions {
		subsByPlan[sub.PlanID] = append(subsByPlan[sub.PlanID], sub)
	}

	plans := make([]planView, 0, len(state.Plans))
	for _, plan := range state.Plans {
		qMode, qGiB, qLabel := planQuotaFields(plan.MonthlyQuotaBytes)
		pv := planView{
			ID:                plan.ID,
			Name:              plan.Name,
			Initial:           nodeInitial(plan.Name),
			Tone:              nodeRoleTone(plan.Name),
			QuotaMode:         qMode,
			QuotaGiB:          qGiB,
			QuotaLabel:        qLabel,
			MonthlyQuotaBytes: plan.MonthlyQuotaBytes,
		}
		for _, pn := range plan.Nodes {
			opt, ok := nodeByID[pn.ProxyNodeID]
			if !ok {
				continue
			}
			pv.Nodes = append(pv.Nodes, planNodeView{
				ProxyID:         pn.ProxyNodeID,
				ProxyName:       opt.ProxyName,
				ProxyURL:        proxyNodeURL(pn.ProxyNodeID),
				EntranceLabel:   opt.EntranceLabel,
				EntranceAgent:   opt.EntranceAgent,
				Initial:         opt.Initial,
				Tone:            opt.Tone,
				MultiplierMilli: pn.TrafficMultiplierMilli,
				MultiplierLabel: proxynode.FormatTrafficMultiplier(pn.TrafficMultiplierMilli),
				MultiplierInput: proxynode.FormatTrafficMultiplierInput(pn.TrafficMultiplierMilli),
			})
		}
		sort.Slice(pv.Nodes, func(i, j int) bool {
			return strings.ToLower(pv.Nodes[i].ProxyName) < strings.ToLower(pv.Nodes[j].ProxyName)
		})
		for _, sub := range subsByPlan[plan.ID] {
			user, exists := userByID[sub.UserID]
			if !exists {
				continue
			}
			sv := planSubscriberViewFor(sub, plan, user, compensationStart, compensationEnd)
			if !sub.SubscriptionEndsAfter.IsZero() {
				pv.FiniteSubscriberCount++
				if sv.CompensationSelected {
					pv.CompensationSelected++
				}
			}
			pv.Subscribers = append(pv.Subscribers, sv)
		}
		sort.Slice(pv.Subscribers, func(i, j int) bool {
			return strings.ToLower(pv.Subscribers[i].UserName) < strings.ToLower(pv.Subscribers[j].UserName)
		})
		pv.SubscriberCount = len(pv.Subscribers)
		plans = append(plans, pv)
	}
	sort.Slice(plans, func(i, j int) bool {
		return strings.ToLower(plans[i].Name) < strings.ToLower(plans[j].Name)
	})

	h.render(response, http.StatusOK, "plans.html", pageData{
		Title:                 "Plans",
		ActiveNav:             "plans",
		CSRFToken:             session.CSRFToken,
		Plans:                 plans,
		PlanNodeOptions:       nodeOptions,
		PlanUserOptions:       userOptions,
		PlanCompensationStart: compStartStr,
		PlanCompensationEnd:   compEndStr,
	})
}

func planSubscriberViewFor(
	sub proxynode.PlanSubscription,
	plan proxynode.Plan,
	user proxynode.User,
	compStart, compEnd time.Time,
) planSubscriberView {
	_, _, qLabel := planQuotaFields(plan.MonthlyQuotaBytes)
	resetAt := proxynode.PlanQuotaResetAt(sub)
	sv := planSubscriberView{
		SubscriptionID:    sub.ID,
		UserID:            user.ID,
		UserName:          user.Name,
		UserURL:           "/users/" + url.PathEscape(user.ID),
		Initial:           nodeInitial(user.Name),
		UsageBytes:        sub.UsedBytes,
		QuotaBytes:        plan.MonthlyQuotaBytes,
		UsagePercent:      planUsagePercent(sub.UsedBytes, plan.MonthlyQuotaBytes),
		UsageLabel:        formatByteCount(sub.UsedBytes),
		QuotaLabel:        qLabel,
		ResetLabel:        resetAt.In(proxynode.BillingLocation()).Format("Jan 2, 2006 15:04"),
		ResetAt:           resetAt.Format(time.RFC3339),
		ExpirationMode:    "none",
		ExpirationLabel:   "No expiration",
		SubscriptionValue: "1",
		SubscriptionUnit:  "months",
		StatusLabel:       "Active",
		StatusClass:       "active",
	}
	if !sub.SubscriptionEndsAfter.IsZero() {
		sv.ExpirationMode = "finite"
		sv.SubscriptionValue = strconv.Itoa(sub.SubscriptionValue)
		sv.SubscriptionUnit = string(sub.SubscriptionUnit)
		sv.CanExtend = true
		sv.ExpirationLabel = sub.SubscriptionEndsAfter.In(proxynode.BillingLocation()).Format("Jan 2, 2006 15:04")
		sv.ExpirationAt = sub.SubscriptionEndsAfter.Format(time.RFC3339)
		sv.SubscriptionStartedAt = sub.SubscriptionStartedAt.In(proxynode.BillingLocation()).Format(time.RFC3339)
		sv.SubscriptionEndsAfter = sub.SubscriptionEndsAfter.In(proxynode.BillingLocation()).Format(time.RFC3339)
		if !compStart.IsZero() && !compEnd.IsZero() {
			sv.CompensationSelected = sub.SubscriptionStartedAt.Before(compEnd) && sub.SubscriptionEndsAfter.After(compStart)
		}
	}
	switch sub.DisabledReason {
	case proxynode.MembershipQuotaReached:
		sv.StatusLabel, sv.StatusClass = "Quota reached", "warning"
	case proxynode.MembershipExpired:
		sv.StatusLabel, sv.StatusClass = "Expired", "disabled"
	}
	return sv
}

func parsePlanForm(form url.Values) (name string, monthlyQuotaBytes uint64, nodes []proxynode.PlanNodeInput, err error) {
	name = strings.TrimSpace(form.Get("name"))
	switch form.Get("quota_mode") {
	case "unlimited":
		monthlyQuotaBytes = 0
	case "limited":
		gb, parseErr := strconv.ParseUint(strings.TrimSpace(form.Get("monthly_quota_gib")), 10, 32)
		if parseErr != nil || gb == 0 || gb > 1_000_000 {
			return "", 0, nil, errors.New("monthly quota must be between 1 and 1,000,000 GB")
		}
		monthlyQuotaBytes = gb * quotaUnitBytes
	default:
		return "", 0, nil, errors.New("quota mode is invalid")
	}
	rawNodes := strings.TrimSpace(form.Get("nodes_json"))
	if rawNodes != "" {
		var parsed []struct {
			ProxyNodeID string `json:"proxy_node_id"`
			Multiplier  string `json:"multiplier"`
		}
		if err := json.Unmarshal([]byte(rawNodes), &parsed); err != nil {
			return "", 0, nil, errors.New("Plan node list is invalid")
		}
		nodes = make([]proxynode.PlanNodeInput, 0, len(parsed))
		for _, item := range parsed {
			milli, mErr := proxynode.ParseTrafficMultiplier(item.Multiplier)
			if mErr != nil {
				return "", 0, nil, mErr
			}
			nodes = append(nodes, proxynode.PlanNodeInput{
				ProxyNodeID:            strings.TrimSpace(item.ProxyNodeID),
				TrafficMultiplierMilli: milli,
			})
		}
	}
	return name, monthlyQuotaBytes, nodes, nil
}

func (h *Handler) createPlan(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "name", "quota_mode", "monthly_quota_gib", "nodes_json")
	if !ok {
		return
	}
	name, quota, nodes, err := parsePlanForm(form)
	if err != nil {
		writeUserError(response, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := h.proxyNodes.CreatePlan(proxynode.CreatePlanInput{
		Name: name, MonthlyQuotaBytes: quota, Nodes: nodes,
	}); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	http.Redirect(response, request, "/plans", http.StatusSeeOther)
}

func (h *Handler) updatePlan(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "name", "quota_mode", "monthly_quota_gib", "nodes_json")
	if !ok {
		return
	}
	name, quota, nodes, err := parsePlanForm(form)
	if err != nil {
		writeUserError(response, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := h.proxyNodes.UpdatePlan(request.PathValue("plan_id"), proxynode.UpdatePlanInput{
		Name: name, MonthlyQuotaBytes: quota, Nodes: nodes,
	}); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, "/plans", http.StatusSeeOther)
}

func (h *Handler) deletePlan(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "confirm_delete")
	if !ok {
		return
	}
	if form.Get("confirm_delete") != "yes" {
		writeUserError(response, "deletion was not confirmed", http.StatusBadRequest)
		return
	}
	if err := h.proxyNodes.DeletePlan(request.PathValue("plan_id")); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, "/plans", http.StatusSeeOther)
}

func (h *Handler) assignPlanToUser(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(
		response, request,
		"user_id", "expiration_mode", "subscription_value", "subscription_unit", "return_to",
	)
	if !ok {
		return
	}
	planID := request.PathValue("plan_id")
	userID := strings.TrimSpace(form.Get("user_id"))
	var subVal int
	var subUnit proxynode.SubscriptionUnit
	switch form.Get("expiration_mode") {
	case "none":
	case "finite":
		var err error
		subVal, subUnit, err = parseSubscriptionDuration(form.Get("subscription_value"), form.Get("subscription_unit"))
		if err != nil {
			writeUserError(response, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		writeUserError(response, "expiration mode is invalid", http.StatusBadRequest)
		return
	}
	if _, err := h.proxyNodes.AssignPlan(proxynode.AssignPlanInput{
		UserID: userID, PlanID: planID, SubscriptionValue: subVal, SubscriptionUnit: subUnit,
	}); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	target := "/plans"
	if form.Get("return_to") == "user" && userID != "" {
		target = "/users/" + url.PathEscape(userID)
	}
	http.Redirect(response, request, target, http.StatusSeeOther)
}

func (h *Handler) syncPlanSubscribers(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(
		response, request,
		"user_ids_json", "expiration_mode", "subscription_value", "subscription_unit",
	)
	if !ok {
		return
	}
	planID := request.PathValue("plan_id")
	var userIDs []string
	if raw := strings.TrimSpace(form.Get("user_ids_json")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &userIDs); err != nil {
			writeUserError(response, "subscriber list is invalid", http.StatusBadRequest)
			return
		}
	}
	var subVal int
	var subUnit proxynode.SubscriptionUnit
	switch form.Get("expiration_mode") {
	case "", "none":
	case "finite":
		var err error
		subVal, subUnit, err = parseSubscriptionDuration(form.Get("subscription_value"), form.Get("subscription_unit"))
		if err != nil {
			writeUserError(response, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		writeUserError(response, "expiration mode is invalid", http.StatusBadRequest)
		return
	}
	if err := h.proxyNodes.SyncPlanSubscribers(planID, proxynode.SyncPlanSubscribersInput{
		UserIDs:           userIDs,
		SubscriptionValue: subVal,
		SubscriptionUnit:  subUnit,
	}); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, "/plans", http.StatusSeeOther)
}

func (h *Handler) syncUserPlans(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(
		response, request,
		"plan_ids_json", "expiration_mode", "subscription_value", "subscription_unit",
	)
	if !ok {
		return
	}
	userID := request.PathValue("user_id")
	var planIDs []string
	if raw := strings.TrimSpace(form.Get("plan_ids_json")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &planIDs); err != nil {
			writeUserError(response, "plan list is invalid", http.StatusBadRequest)
			return
		}
	}
	var subVal int
	var subUnit proxynode.SubscriptionUnit
	switch form.Get("expiration_mode") {
	case "", "none":
	case "finite":
		var err error
		subVal, subUnit, err = parseSubscriptionDuration(form.Get("subscription_value"), form.Get("subscription_unit"))
		if err != nil {
			writeUserError(response, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		writeUserError(response, "expiration mode is invalid", http.StatusBadRequest)
		return
	}
	if err := h.proxyNodes.SyncUserPlans(userID, proxynode.SyncUserPlansInput{
		PlanIDs:           planIDs,
		SubscriptionValue: subVal,
		SubscriptionUnit:  subUnit,
	}); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, "/users/"+url.PathEscape(userID), http.StatusSeeOther)
}

func (h *Handler) removePlanSubscription(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "return_to")
	if !ok {
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if err := h.proxyNodes.RemovePlanSubscription(subID); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	h.redirectPlanSubscriptionAction(response, request, form.Get("return_to"), sub.UserID)
}

func (h *Handler) extendPlanSubscription(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "return_to", "extension_value", "extension_unit")
	if !ok {
		return
	}
	value, unit, err := parseSubscriptionDuration(form.Get("extension_value"), form.Get("extension_unit"))
	if err != nil {
		writeUserError(response, err.Error(), http.StatusBadRequest)
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if err := h.proxyNodes.ExtendPlanSubscription(subID, value, unit); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	h.redirectPlanSubscriptionAction(response, request, form.Get("return_to"), sub.UserID)
}

func (h *Handler) updatePlanSubscriptionExpiry(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "return_to", "expiration_mode", "subscription_value", "subscription_unit")
	if !ok {
		return
	}
	var value int
	var unit proxynode.SubscriptionUnit
	switch form.Get("expiration_mode") {
	case "none":
	case "finite":
		var err error
		value, unit, err = parseSubscriptionDuration(form.Get("subscription_value"), form.Get("subscription_unit"))
		if err != nil {
			writeUserError(response, err.Error(), http.StatusBadRequest)
			return
		}
	default:
		writeUserError(response, "expiration mode is invalid", http.StatusBadRequest)
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if err := h.proxyNodes.UpdatePlanSubscriptionExpiry(subID, value, unit); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	h.redirectPlanSubscriptionAction(response, request, form.Get("return_to"), sub.UserID)
}

func (h *Handler) resetPlanSubscriptionTraffic(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "return_to")
	if !ok {
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	plan, hasPlan := h.proxyNodes.Plan(sub.PlanID)
	if hasPlan && h.controller != nil {
		sampled := make(map[string]struct{})
		for _, pn := range plan.Nodes {
			agentID, ok := h.appliedEntranceAgent(pn.ProxyNodeID)
			if !ok {
				continue
			}
			if _, done := sampled[agentID]; done {
				continue
			}
			sampled[agentID] = struct{}{}
			ctx, cancel := context.WithTimeout(request.Context(), 15*time.Second)
			err := h.controller.RequestManagedUserTraffic(ctx, agentID)
			cancel()
			if err != nil {
				writeUserError(response, "could not establish a durable traffic-reset boundary: "+err.Error(), http.StatusConflict)
				return
			}
		}
	}
	configurationChanged, err := h.proxyNodes.ResetPlanSubscriptionTraffic(subID)
	if err != nil {
		handleProxyMutationError(response, err)
		return
	}
	if configurationChanged {
		h.triggerProxyUserSync()
	}
	h.redirectPlanSubscriptionAction(response, request, form.Get("return_to"), sub.UserID)
}

func (h *Handler) resetPlanSubscriptionCredentials(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "return_to")
	if !ok {
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if _, err := h.proxyNodes.ResetPlanSubscriptionCredentials(subID); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	h.redirectPlanSubscriptionAction(response, request, form.Get("return_to"), sub.UserID)
}

func (h *Handler) rotatePlanSubscriptionToken(response http.ResponseWriter, request *http.Request) {
	_, _, ok := h.authorizeProxyMutation(response, request)
	if !ok {
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if _, err := h.proxyNodes.RotatePlanSubscriptionToken(subID); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	http.Redirect(response, request, userSubscriptionNodesURL(sub.UserID), http.StatusSeeOther)
}

func (h *Handler) resetPlanSubscriptionLinkAndCredentials(response http.ResponseWriter, request *http.Request) {
	_, form, ok := h.authorizeProxyMutation(response, request, "confirm_reset")
	if !ok {
		return
	}
	if form.Get("confirm_reset") != "yes" {
		writeUserError(response, "subscription reset was not confirmed", http.StatusBadRequest)
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if _, _, err := h.proxyNodes.ResetPlanSubscriptionLinkAndCredentials(subID); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, userSubscriptionNodesURL(sub.UserID), http.StatusSeeOther)
}

func (h *Handler) revokePlanSubscriptionToken(response http.ResponseWriter, request *http.Request) {
	_, _, ok := h.authorizeProxyMutation(response, request)
	if !ok {
		return
	}
	subID := request.PathValue("subscription_id")
	sub, exists := h.proxyNodes.PlanSubscription(subID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	if err := h.proxyNodes.RevokePlanSubscriptionToken(subID); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	http.Redirect(response, request, userSubscriptionNodesURL(sub.UserID), http.StatusSeeOther)
}

func (h *Handler) compensatePlanSubscriptions(response http.ResponseWriter, request *http.Request) {
	if h.proxyNodes == nil {
		writeUserError(response, "Proxy Node manager is unavailable", http.StatusServiceUnavailable)
		return
	}
	token, ok := h.sessionToken(request)
	if !ok {
		h.redirectToLogin(response, request)
		return
	}
	if h.rejectInvalidMutationOrigin(response, request) {
		return
	}
	form, err := readExactFormMulti(
		response, request, maxProxyFormBytes, "subscription_ids",
		"csrf_token", "outage_started_at", "outage_ended_at", "compensation_value", "compensation_unit",
	)
	if err != nil {
		writeUserError(response, "request form is invalid", http.StatusBadRequest)
		return
	}
	if !h.authorizeCSRF(response, token, form.Get("csrf_token")) {
		writeUserError(response, "request was not authorized", http.StatusForbidden)
		return
	}
	if _, err := h.access.Authenticate(token); err != nil {
		h.redirectToLogin(response, request)
		return
	}
	startedAt, err := parseBillingDateTimeLocal(form.Get("outage_started_at"))
	if err != nil {
		writeUserError(response, "outage start time is invalid", http.StatusBadRequest)
		return
	}
	endedAt, err := parseBillingDateTimeLocal(form.Get("outage_ended_at"))
	if err != nil || !startedAt.Before(endedAt) {
		writeUserError(response, "outage end time must be after its start time", http.StatusBadRequest)
		return
	}
	value, unit, err := parseSubscriptionDuration(form.Get("compensation_value"), form.Get("compensation_unit"))
	if err != nil {
		writeUserError(response, err.Error(), http.StatusBadRequest)
		return
	}
	planID := request.PathValue("plan_id")
	subIDs := slices.DeleteFunc(slices.Clone(form["subscription_ids"]), func(id string) bool {
		return strings.TrimSpace(id) == ""
	})
	if _, err := h.proxyNodes.CompensatePlanSubscriptions(planID, subIDs, value, unit); err != nil {
		handleProxyMutationError(response, err)
		return
	}
	h.triggerProxyUserSync()
	http.Redirect(response, request, "/plans", http.StatusSeeOther)
}

func (h *Handler) redirectPlanSubscriptionAction(response http.ResponseWriter, request *http.Request, returnTo, userID string) {
	target := "/plans"
	if returnTo == "user" && userID != "" {
		target = "/users/" + url.PathEscape(userID)
	}
	http.Redirect(response, request, target, http.StatusSeeOther)
}

func (h *Handler) attachUserPlans(detail *endUserDetailView, user proxynode.User, state proxynode.State) {
	planByID := make(map[string]proxynode.Plan, len(state.Plans))
	for _, plan := range state.Plans {
		planByID[plan.ID] = plan
	}
	nodeByID := make(map[string]proxynode.ProxyNode, len(state.ProxyNodes))
	for _, node := range state.ProxyNodes {
		nodeByID[node.ID] = node
	}
	assignedPlanIDs := make(map[string]struct{})
	for _, sub := range state.PlanSubscriptions {
		if sub.UserID != user.ID {
			continue
		}
		assignedPlanIDs[sub.PlanID] = struct{}{}
		plan, exists := planByID[sub.PlanID]
		if !exists {
			continue
		}
		sv := planSubscriberViewFor(sub, plan, user, time.Time{}, time.Time{})
		upv := userPlanSubscriptionView{
			SubscriptionID:    sub.ID,
			PlanID:            plan.ID,
			PlanName:          plan.Name,
			Initial:           nodeInitial(plan.Name),
			Tone:              nodeRoleTone(plan.Name),
			UsageBytes:        sv.UsageBytes,
			QuotaBytes:        sv.QuotaBytes,
			UsagePercent:      sv.UsagePercent,
			UsageLabel:        sv.UsageLabel,
			QuotaLabel:        sv.QuotaLabel,
			ResetLabel:        sv.ResetLabel,
			ResetAt:           sv.ResetAt,
			ExpirationMode:    sv.ExpirationMode,
			ExpirationLabel:   sv.ExpirationLabel,
			ExpirationAt:      sv.ExpirationAt,
			SubscriptionValue: sv.SubscriptionValue,
			SubscriptionUnit:  sv.SubscriptionUnit,
			CanExtend:         sv.CanExtend,
			StatusLabel:       sv.StatusLabel,
			StatusClass:       sv.StatusClass,
		}
		for _, pn := range plan.Nodes {
			node, hasNode := nodeByID[pn.ProxyNodeID]
			if !hasNode {
				continue
			}
			activeNode, active := h.proxyNodes.AppliedProxyNode(node.ID)
			if !active {
				activeNode = node
			}
			root, _ := proxyHop(activeNode, activeNode.Entrance.HopID)
			nv := userPlanNodeView{
				ProxyID:         node.ID,
				ProxyName:       node.Name,
				ProxyURL:        proxyNodeURL(node.ID),
				Initial:         nodeInitial(node.Name),
				Tone:            nodeRoleTone(node.Name),
				EntranceLabel:   protocolLabel(activeNode.Entrance.Endpoint.Protocol),
				EntranceAgent:   h.agentDisplayName(root.AgentID),
				MultiplierLabel: proxynode.FormatTrafficMultiplier(pn.TrafficMultiplierMilli),
			}
			for _, m := range node.Memberships {
				if m.PlanSubscriptionID != sub.ID {
					continue
				}
				nv.AuthUser = proxynode.AuthenticatedUserLabel(m.ID)
				if active {
					nv.URIs = h.membershipURIs(activeNode, node.Name, m)
				}
				break
			}
			upv.Nodes = append(upv.Nodes, nv)
		}
		sort.Slice(upv.Nodes, func(i, j int) bool {
			return strings.ToLower(upv.Nodes[i].ProxyName) < strings.ToLower(upv.Nodes[j].ProxyName)
		})
		detail.AssignedPlans = append(detail.AssignedPlans, upv)
	}
	sort.Slice(detail.AssignedPlans, func(i, j int) bool {
		return strings.ToLower(detail.AssignedPlans[i].PlanName) < strings.ToLower(detail.AssignedPlans[j].PlanName)
	})
	for _, plan := range state.Plans {
		if _, has := assignedPlanIDs[plan.ID]; has {
			continue
		}
		_, _, qLabel := planQuotaFields(plan.MonthlyQuotaBytes)
		detail.AvailablePlans = append(detail.AvailablePlans, planOptionView{
			PlanID:     plan.ID,
			Name:       plan.Name,
			Initial:    nodeInitial(plan.Name),
			Tone:       nodeRoleTone(plan.Name),
			QuotaLabel: qLabel,
			NodeCount:  len(plan.Nodes),
		})
	}
	sort.Slice(detail.AvailablePlans, func(i, j int) bool {
		return strings.ToLower(detail.AvailablePlans[i].Name) < strings.ToLower(detail.AvailablePlans[j].Name)
	})
}
