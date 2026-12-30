package webui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/masterauguste/theatropolis/internal/proxynode"
)

const (
	endUserInvitationResultTTL    = 10 * time.Minute
	endUserClaimRequestsPerMinute = 10
)

type endUserInvitationView struct {
	URL       string
	ExpiresAt string
	createdAt time.Time
}

type endUserLoginView struct {
	Username    string
	Unavailable bool
	ReturnTo    string
}

type endUserPortalView struct {
	LoginUsername       string
	CSRFToken           string
	IsAdmin             bool
	AdminAccessDisabled bool
	Subscription        *userSubscriptionView
	Plans               []endUserPortalPlanView
	Nodes               []endUserPortalNodeView
	DailyUsage          []dailyUsageDayView
}

type endUserPortalNodeView struct {
	ID                 string
	Name               string
	PlanSubscriptionID string
	PlanName           string
	MultiplierLabel    string
	Initial            string
	Tone            string
	Protocol        string
	EntranceAgent   string
	ListenPort      int
	Addresses       []string
	ServerName      string
	TLSMode         string
	Method          string
	ObfsType        string
	PendingApply    bool
	Active          bool
	UsageLabel      string
	QuotaLabel      string
	ResetLabel      string
	ResetAt         string
	ExpirationLabel string
	ExpirationAt    string
	StatusLabel     string
	StatusClass     string
	URIs            []credentialURIView
}

type portalActor struct {
	userID        string
	loginUsername string
	csrfToken     string
	isAdmin       bool
}

func (h *Handler) issueEndUserInvitation(response http.ResponseWriter, request *http.Request) {
	if h.endUserAccess == nil {
		writeUserError(response, "end-user login is unavailable", http.StatusServiceUnavailable)
		return
	}
	session, form, ok := h.authorizeProxyMutation(response, request, "confirm_reset")
	if !ok {
		return
	}
	userID := request.PathValue("user_id")
	if _, exists := h.proxyNodes.User(userID); !exists {
		http.NotFound(response, request)
		return
	}
	status := h.endUserAccess.Status(userID)
	if (status.Claimed || status.InvitationReady) && form.Get("confirm_reset") != "yes" {
		writeUserError(response, "registration reset was not confirmed", http.StatusBadRequest)
		return
	}
	token, expiresAt, err := h.endUserAccess.IssueInvitation(userID, defaultUserInviteLifetime)
	if err != nil {
		h.logger.Error("issue end-user invitation", "user_id", userID, "error", err)
		writeUserError(response, "invitation could not be created", http.StatusInternalServerError)
		return
	}
	result := endUserInvitationView{
		URL:       endUserInvitationURL(h.publicURL, token),
		ExpiresAt: expiresAt.In(proxynode.BillingLocation()).Format("Jan 2, 2006 15:04") + " (UTC+8)",
		createdAt: h.currentTime(),
	}
	digest := sha256.Sum256([]byte(session.Token))
	h.userInviteMu.Lock()
	for owner, results := range h.userInviteResults {
		for id, stored := range results {
			if h.currentTime().Sub(stored.createdAt) > endUserInvitationResultTTL {
				delete(results, id)
			}
		}
		if len(results) == 0 {
			delete(h.userInviteResults, owner)
		}
	}
	if h.userInviteResults[digest] == nil {
		h.userInviteResults[digest] = make(map[string]endUserInvitationView)
	}
	h.userInviteResults[digest][userID] = result
	h.userInviteMu.Unlock()
	http.Redirect(response, request, "/users/"+url.PathEscape(userID), http.StatusSeeOther)
}

func (h *Handler) endUserInvitationResult(request *http.Request, userID string) *endUserInvitationView {
	token, ok := h.sessionToken(request)
	if !ok {
		return nil
	}
	digest := sha256.Sum256([]byte(token))
	h.userInviteMu.Lock()
	defer h.userInviteMu.Unlock()
	result, exists := h.userInviteResults[digest][userID]
	if !exists || h.currentTime().Sub(result.createdAt) > endUserInvitationResultTTL {
		if h.userInviteResults[digest] != nil {
			delete(h.userInviteResults[digest], userID)
		}
		return nil
	}
	copy := result
	return &copy
}

func (h *Handler) endUserLoginPage(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	if h.endUserAccess.Unified() {
		http.Redirect(response, request, "/login", http.StatusSeeOther)
		return
	}
	if _, ok := h.authenticateEndUser(request); ok {
		http.Redirect(response, request, "/portal", http.StatusSeeOther)
		return
	}
	h.render(response, http.StatusOK, "portal-login.html", pageData{
		Title: "User Sign In", EndUserLogin: &endUserLoginView{ReturnTo: "/portal/login"},
	})
}

func (h *Handler) endUserLogin(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	if h.endUserAccess.Unified() {
		h.login(response, request)
		return
	}
	if h.rejectInvalidMutationOrigin(response, request) {
		return
	}
	form, err := readExactForm(response, request, maxLoginBodyBytes, "username", "password")
	if err != nil {
		writeUserError(response, "invalid request", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(strings.ToLower(form.Get("username")))
	session, err := h.endUserAccess.LoginForClient(loginClientIdentity(request), username, form.Get("password"))
	if err != nil {
		status := http.StatusUnauthorized
		message := "The username or password was not accepted."
		if errors.Is(err, ErrLoginRateLimited) {
			status = http.StatusTooManyRequests
			message = "Too many attempts. Wait one minute and try again."
			response.Header().Set("Retry-After", "60")
		}
		h.render(response, status, "portal-login.html", pageData{
			Title: "User Sign In", Error: message,
			EndUserLogin: &endUserLoginView{Username: username, ReturnTo: "/portal/login"},
		})
		return
	}
	http.SetCookie(response, NewEndUserSessionCookie(session.Token, session.ExpiresAt))
	http.Redirect(response, request, "/portal", http.StatusSeeOther)
}

func (h *Handler) endUserClaimLink(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	// The invitation bearer token exists only on this exchange URL. Prevent it
	// from becoming a referrer, then redirect to the token-free claim form.
	response.Header().Set("Referrer-Policy", "no-referrer")
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	token := request.PathValue("token")
	if !h.endUserAccess.InvitationValid(token) {
		if wantsSPAShell(request) {
			http.SetCookie(response, DeleteEndUserClaimCookie())
			h.serveSPAIndexStatus(response, http.StatusGone)
			return
		}
		h.render(response, http.StatusGone, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "This invitation is invalid or has expired.",
			EndUserLogin: &endUserLoginView{Unavailable: true, ReturnTo: "/claim"},
		})
		return
	}
	http.SetCookie(response, NewEndUserClaimCookie(token, h.currentTime().Add(15*time.Minute)))
	http.Redirect(response, request, "/claim", http.StatusSeeOther)
}

func (h *Handler) endUserClaimPage(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	token, ok := h.endUserClaimToken(request)
	if !ok || !h.endUserAccess.InvitationValid(token) {
		h.render(response, http.StatusGone, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "This invitation is invalid or has expired.",
			EndUserLogin: &endUserLoginView{Unavailable: true, ReturnTo: "/claim"},
		})
		return
	}
	h.render(response, http.StatusOK, "portal-claim.html", pageData{
		Title: "Set Up Account", EndUserLogin: &endUserLoginView{ReturnTo: "/claim"},
	})
}

func (h *Handler) endUserClaim(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	if h.rejectInvalidMutationOrigin(response, request) {
		return
	}
	token, ok := h.endUserClaimToken(request)
	if !ok || !h.endUserAccess.InvitationValid(token) {
		h.render(response, http.StatusGone, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "This invitation is invalid or has expired.",
			EndUserLogin: &endUserLoginView{Unavailable: true, ReturnTo: "/claim"},
		})
		return
	}
	if !h.allowEndUserClaim(request) {
		response.Header().Set("Retry-After", "60")
		h.render(response, http.StatusTooManyRequests, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "Too many account setup attempts. Wait one minute and try again.",
			EndUserLogin: &endUserLoginView{ReturnTo: "/claim"},
		})
		return
	}
	form, err := readExactForm(response, request, maxLoginBodyBytes, "username", "password", "password_confirmation")
	if err != nil {
		writeUserError(response, "invalid request", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(strings.ToLower(form.Get("username")))
	if form.Get("password") != form.Get("password_confirmation") {
		h.render(response, http.StatusBadRequest, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "The passwords do not match.", ErrorField: "password_confirmation",
			EndUserLogin: &endUserLoginView{Username: username, ReturnTo: "/claim"},
		})
		return
	}
	session, err := h.endUserAccess.ClaimInvitation(token, username, form.Get("password"))
	if err != nil {
		status := http.StatusBadRequest
		message := "The account could not be created."
		field := ""
		switch {
		case errors.Is(err, ErrInvitationInvalid):
			status, message, field = http.StatusGone, "This invitation is invalid or has expired.", ""
		case errors.Is(err, ErrUsernameTaken):
			status, message, field = http.StatusConflict, "This login username is already in use.", "username"
		case errors.Is(err, ErrLoginRateLimited):
			status, message, field = http.StatusTooManyRequests, "Account setup is busy. Try again in a moment.", ""
		case isEndUserClaimValidationError(err):
			message, field = err.Error(), "password"
			if strings.HasPrefix(err.Error(), "username ") {
				field = "username"
			}
		default:
			status = http.StatusInternalServerError
			h.logger.Error("claim end-user invitation", "error", err)
		}
		unavailable := errors.Is(err, ErrInvitationInvalid)
		h.render(response, status, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: message, ErrorField: field,
			EndUserLogin: &endUserLoginView{Username: username, Unavailable: unavailable, ReturnTo: "/claim"},
		})
		return
	}
	if _, exists := h.proxyNodes.User(session.UserID); !exists {
		_ = h.endUserAccess.RemoveUser(session.UserID)
		http.SetCookie(response, DeleteEndUserClaimCookie())
		h.render(response, http.StatusGone, "portal-claim.html", pageData{
			Title: "Set Up Account", Error: "This invitation is invalid or has expired.",
			EndUserLogin: &endUserLoginView{Unavailable: true, ReturnTo: "/claim"},
		})
		return
	}
	http.SetCookie(response, DeleteEndUserClaimCookie())
	http.SetCookie(response, NewEndUserSessionCookie(session.Token, session.ExpiresAt))
	http.Redirect(response, request, "/portal", http.StatusSeeOther)
}

func (h *Handler) endUserPortal(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	actor, ok := h.requirePortalAuthentication(response, request)
	if !ok {
		return
	}
	user, exists := h.proxyNodes.User(actor.userID)
	if !exists {
		if actor.isAdmin {
			h.render(response, http.StatusOK, "portal.html", pageData{
				Title: "User Portal",
				EndUserPortal: &endUserPortalView{
					LoginUsername:       actor.loginUsername,
					CSRFToken:           actor.csrfToken,
					IsAdmin:             true,
					AdminAccessDisabled: true,
				},
			})
			return
		}
		if token, hasToken := h.endUserSessionToken(request); hasToken && h.endUserAccess != nil {
			_ = h.endUserAccess.Logout(token)
		}
		http.SetCookie(response, DeleteEndUserSessionCookie())
		http.Redirect(response, request, "/portal/login", http.StatusSeeOther)
		return
	}
	subscriptionView, _, exists := h.subscriptionViewAndProfile(user.ID)
	if !exists {
		http.NotFound(response, request)
		return
	}
	view := &endUserPortalView{
		LoginUsername: actor.loginUsername,
		CSRFToken:     actor.csrfToken,
		IsAdmin:       actor.isAdmin,
		Subscription:  subscriptionView,
	}
	daily, err := h.proxyNodes.UserDailyUsage(user.ID, 30)
	if err != nil {
		h.logger.Error("read portal daily traffic", "user_id", user.ID, "error", err)
		writeUserError(response, "daily traffic could not be loaded", http.StatusInternalServerError)
		return
	}
	view.DailyUsage = dailyUsageViews(daily)
	state := h.proxyNodes.Snapshot()
	planByID := make(map[string]proxynode.Plan, len(state.Plans))
	for _, plan := range state.Plans {
		planByID[plan.ID] = plan
	}
	subByID := make(map[string]proxynode.PlanSubscription, len(state.PlanSubscriptions))
	planViewsBySubID := make(map[string]*endUserPortalPlanView)
	for _, sub := range state.PlanSubscriptions {
		if sub.UserID != user.ID {
			continue
		}
		subByID[sub.ID] = sub
		plan, ok := planByID[sub.PlanID]
		if !ok {
			continue
		}
		sv := planSubscriberViewFor(sub, plan, user, time.Time{}, time.Time{})
		pv := &endUserPortalPlanView{
			SubscriptionID:      sub.ID,
			PlanID:              plan.ID,
			PlanName:            plan.Name,
			Initial:             nodeInitial(plan.Name),
			Tone:                nodeRoleTone(plan.Name),
			SubscriptionEnabled: sub.Subscription.Token != "",
			QuotaBytes:          plan.MonthlyQuotaBytes,
			UsageLabel:          sv.UsageLabel,
			QuotaLabel:          sv.QuotaLabel,
			UsagePercent:        sv.UsagePercent,
			ResetLabel:          sv.ResetLabel,
			ResetAt:             sv.ResetAt,
			ExpirationLabel:     sv.ExpirationLabel,
			ExpirationAt:        sv.ExpirationAt,
			StatusLabel:         sv.StatusLabel,
			StatusClass:         sv.StatusClass,
		}
		if pv.SubscriptionEnabled {
			base := h.publicURL + "/subscriptions/" + url.PathEscape(sub.Subscription.Token) + "/"
			pv.ClashURL, pv.SurgeURL, pv.SingBoxURL = base+"clash", base+"surge", base+"sing-box"
		}
		planViewsBySubID[sub.ID] = pv
	}

	for _, node := range state.ProxyNodes {
		var userMemberships []proxynode.Membership
		for index := range node.Memberships {
			if node.Memberships[index].UserID == user.ID {
				userMemberships = append(userMemberships, node.Memberships[index])
			}
		}
		if len(userMemberships) == 0 {
			continue
		}
		for _, membership := range userMemberships {
			plan := membershipPlanViewFor(membership)
			planName := ""
			multiplierLabel := ""
			if membership.PlanSubscriptionID != "" {
				if sub, ok := subByID[membership.PlanSubscriptionID]; ok {
					if p, hasPlan := planByID[sub.PlanID]; hasPlan {
						planName = p.Name
						for _, pn := range p.Nodes {
							if pn.ProxyNodeID == node.ID {
								multiplierLabel = proxynode.FormatTrafficMultiplier(pn.TrafficMultiplierMilli)
								break
							}
						}
					}
				}
			}
			uriName := node.Name
			nodeView := endUserPortalNodeView{
				ID: node.ID, Name: node.Name,
				PlanSubscriptionID: membership.PlanSubscriptionID, PlanName: planName, MultiplierLabel: multiplierLabel,
				Initial: nodeInitial(node.Name), Tone: nodeRoleTone(node.Name),
				Active:          membership.DisabledReason == proxynode.MembershipEnabled,
				UsageLabel:      plan.UsageLabel, QuotaLabel: plan.QuotaLabel, ResetLabel: plan.ResetLabel,
				ResetAt:         plan.ResetAt, ExpirationLabel: plan.ExpirationLabel, ExpirationAt: plan.ExpirationAt,
				StatusLabel:     plan.StatusLabel, StatusClass: plan.StatusClass,
			}
			if activeNode, applied := h.proxyNodes.AppliedProxyNode(node.ID); applied {
				root, hasRoot := proxyHop(activeNode, activeNode.Entrance.HopID)
				endpoint := activeNode.Entrance.Endpoint
				nodeView.Protocol = protocolLabel(endpoint.Protocol)
				nodeView.EntranceAgent = h.agentDisplayName(root.AgentID)
				nodeView.ListenPort = endpoint.ListenPort
				switch endpoint.Protocol {
				case proxynode.ProtocolShadowsocks:
					nodeView.Method = endpoint.Method
				case proxynode.ProtocolAnyTLS:
					nodeView.ServerName = endpoint.TLS.ServerName
					if endpoint.TLS.Mode == proxynode.TLSModeACME {
						nodeView.TLSMode = "ACME"
					} else {
						nodeView.TLSMode = "Self-signed"
					}
				case proxynode.ProtocolHysteria2:
					nodeView.ServerName = endpoint.TLS.ServerName
					nodeView.ObfsType = endpoint.ObfsType
					if endpoint.TLS.Mode == proxynode.TLSModeACME {
						nodeView.TLSMode = "ACME"
					} else {
						nodeView.TLSMode = "Self-signed"
					}
				}
				if hasRoot && h.controller != nil && h.controller.PoolRegistry() != nil {
					addresses := subscriptionAddresses(h.controller.PoolRegistry(), root.AgentID, node.SubscriptionAddressMode, node.Entrance.Endpoint)
					for _, entry := range addresses {
						nodeView.Addresses = append(nodeView.Addresses, entry.address)
						if membershipVisibleInSubscription(membership.DisabledReason) {
							if uri := membershipURI(activeNode, uriName, membership, entry.address); uri != "" {
								nodeView.URIs = append(nodeView.URIs, credentialURIView{Family: entry.family, URI: uri})
							}
						}
					}
				}
			} else {
				nodeView.PendingApply = true
				nodeView.Active = false
				nodeView.StatusLabel = "Pending Apply"
				nodeView.StatusClass = "pending"
			}
			view.Nodes = append(view.Nodes, nodeView)
			if pv, ok := planViewsBySubID[membership.PlanSubscriptionID]; ok {
				pv.Nodes = append(pv.Nodes, nodeView)
			}
		}
	}
	for _, pv := range planViewsBySubID {
		sort.Slice(pv.Nodes, func(i, j int) bool { return strings.ToLower(pv.Nodes[i].Name) < strings.ToLower(pv.Nodes[j].Name) })
		view.Plans = append(view.Plans, *pv)
	}
	sort.Slice(view.Plans, func(i, j int) bool { return strings.ToLower(view.Plans[i].PlanName) < strings.ToLower(view.Plans[j].PlanName) })
	sort.Slice(view.Nodes, func(i, j int) bool {
		if strings.EqualFold(view.Nodes[i].Name, view.Nodes[j].Name) {
			return strings.ToLower(view.Nodes[i].PlanName) < strings.ToLower(view.Nodes[j].PlanName)
		}
		return strings.ToLower(view.Nodes[i].Name) < strings.ToLower(view.Nodes[j].Name)
	})
	h.render(response, http.StatusOK, "portal.html", pageData{
		Title: "User Portal", EndUserPortal: view,
	})
}

func (h *Handler) endUserLogout(response http.ResponseWriter, request *http.Request) {
	h.noStore(response)
	if h.endUserAccess == nil {
		http.NotFound(response, request)
		return
	}
	if h.rejectInvalidMutationOrigin(response, request) {
		return
	}
	token, ok := h.endUserSessionToken(request)
	if !ok {
		http.Redirect(response, request, "/portal/login", http.StatusSeeOther)
		return
	}
	form, err := readExactForm(response, request, maxLoginBodyBytes, "csrf_token")
	if err != nil || !h.endUserAccess.AuthorizeCSRF(token, form.Get("csrf_token")) {
		writeUserError(response, "request was not authorized", http.StatusForbidden)
		return
	}
	if err := h.endUserAccess.Logout(token); err != nil {
		h.logger.Error("persist end-user logout", "error", err)
		writeUserError(response, "logout could not be completed", http.StatusInternalServerError)
		return
	}
	http.SetCookie(response, DeleteEndUserSessionCookie())
	http.Redirect(response, request, "/portal/login", http.StatusSeeOther)
}

func (h *Handler) authenticateEndUser(request *http.Request) (EndUserSession, bool) {
	if h.endUserAccess == nil {
		return EndUserSession{}, false
	}
	token, ok := h.endUserSessionToken(request)
	if !ok {
		return EndUserSession{}, false
	}
	session, err := h.endUserAccess.Authenticate(token)
	return session, err == nil
}

func (h *Handler) requirePortalAuthentication(response http.ResponseWriter, request *http.Request) (portalActor, bool) {
	if session, ok := h.authenticateEndUser(request); ok {
		http.SetCookie(response, NewEndUserSessionCookie(session.Token, session.ExpiresAt))
		return portalActor{
			userID:        session.UserID,
			loginUsername: session.LoginUsername,
			csrfToken:     session.CSRFToken,
			isAdmin:       false,
		}, true
	}
	if adminSession, ok := h.authenticate(response, request); ok {
		username := ""
		if h.access != nil {
			username = h.access.Username()
		}
		if username == "" {
			username = proxynode.SystemAdministratorUserName
		}
		return portalActor{
			userID:        proxynode.SystemAdministratorUserID,
			loginUsername: username,
			csrfToken:     adminSession.CSRFToken,
			isAdmin:       true,
		}, true
	}
	http.SetCookie(response, DeleteEndUserSessionCookie())
	target := "/portal/login"
	if h.endUserAccess == nil || h.endUserAccess.Unified() {
		target = "/login"
	}
	if wantsJSON(request) {
		writeUnauthorizedJSON(response, target)
		return portalActor{}, false
	}
	http.Redirect(response, request, target, http.StatusSeeOther)
	return portalActor{}, false
}

func (h *Handler) requireEndUserAuthentication(response http.ResponseWriter, request *http.Request) (EndUserSession, bool) {
	session, ok := h.authenticateEndUser(request)
	if !ok {
		http.SetCookie(response, DeleteEndUserSessionCookie())
		target := "/portal/login"
		if h.endUserAccess != nil && h.endUserAccess.Unified() {
			target = "/login"
		}
		if wantsJSON(request) {
			writeUnauthorizedJSON(response, target)
			return EndUserSession{}, false
		}
		http.Redirect(response, request, target, http.StatusSeeOther)
		return EndUserSession{}, false
	}
	http.SetCookie(response, NewEndUserSessionCookie(session.Token, session.ExpiresAt))
	return session, true
}

func (h *Handler) endUserSessionToken(request *http.Request) (string, bool) {
	cookie, err := request.Cookie(EndUserSessionCookieName)
	if err != nil || len(cookie.Value) != encodedCredentialLength {
		return "", false
	}
	return cookie.Value, true
}

func (h *Handler) endUserClaimToken(request *http.Request) (string, bool) {
	cookie, err := request.Cookie(EndUserClaimCookieName)
	if err != nil || len(cookie.Value) != encodedCredentialLength {
		return "", false
	}
	return cookie.Value, true
}

func (h *Handler) noStore(response http.ResponseWriter) {
	response.Header().Set("Cache-Control", "no-store")
	// Keep the handler-wide strict-origin policy on token-free forms. Setting
	// no-referrer here can make WebKit serialize same-origin form POSTs with an
	// opaque Origin, which the mutation guard must reject.
}

func endUserInvitationURL(publicURL, token string) string {
	return fmt.Sprintf("%s/claim/%s", strings.TrimRight(publicURL, "/"), url.PathEscape(token))
}

func (h *Handler) allowEndUserClaim(request *http.Request) bool {
	return h.claimLimiter.allow(loginClientIdentity(request), h.currentTime())
}

func isEndUserClaimValidationError(err error) bool {
	message := err.Error()
	return strings.HasPrefix(message, "username must ") ||
		strings.HasPrefix(message, "password must ") ||
		message == "password is too common or too closely related to the username"
}
