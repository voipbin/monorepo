package servicehandler

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	stderrors "errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	"monorepo/bin-api-manager/pkg/poppysession"
	cerrors "monorepo/bin-common-handler/models/errors"
	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"github.com/sirupsen/logrus"
	"golang.org/x/net/idna"
)

const (
	poppyFlowLifetime = 10 * time.Minute

	// how long one request may hold a flow, and how the others wait for it
	poppySendLease    = 15 * time.Second
	poppyApproveLease = 10 * time.Second
	poppyLeasePoll    = 100 * time.Millisecond

	// the longest time of the work of one submitted form
	poppyStepTimeout = 30 * time.Second

	poppySwapAttempts = 16
	poppyStepAttempts = 4

	poppyAgentNameMax        = 60
	poppyOrganizationNameMax = 80

	poppyFlowStartLimit  = 60
	poppyFlowStartWindow = 10 * time.Minute
)

// reasons of the sign-in storage the pages tell apart
const (
	poppyReasonUserCodeNotFound   = "POPPY_USER_CODE_NOT_FOUND"
	poppyReasonUnauthorizedClient = "POPPY_UNAUTHORIZED_CLIENT"
	poppyReasonSignInDisabled     = "POPPY_SIGN_IN_DISABLED"
	poppyReasonInvalidScope       = "POPPY_INVALID_SCOPE"
	poppyReasonInvalidRequest     = "POPPY_INVALID_REQUEST"
)

// errPoppyFlowLost says that a flow ended or changed so much that a change does not apply anymore.
var errPoppyFlowLost = stderrors.New("the sign-in flow changed")

// poppySignInEnv is the served configuration of one sign-in request.
type poppySignInEnv struct {
	p      *pmpoppy.Poppy
	issuer string
}

// poppySignInFlow is one flow with the configuration and the browser of the request.
type poppySignInFlow struct {
	env    *poppySignInEnv
	caller *poppy.SignInCaller
	id     string
	flow   *poppy.Flow
}

func (h *serviceHandler) poppySignInState(ctx context.Context, poppyID string) (*poppySignInEnv, error) {
	state, err := h.poppyPublicState(ctx, poppyID)
	if err != nil {
		return nil, err
	}

	return &poppySignInEnv{p: state.Poppy, issuer: state.Issuer}, nil
}

func poppyHash(parts ...string) string {
	sum := sha256.New()
	for _, part := range parts {
		// the length keeps two different lists apart
		_, _ = fmt.Fprintf(sum, "%d:%s", len(part), part)
	}

	return hex.EncodeToString(sum.Sum(nil))
}

func poppyRandom() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("could not read random bytes: %w", err)
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// poppyCSRF is the value a form of the browser carries.
func poppyCSRF(browserID string) string {
	mac := hmac.New(sha256.New, []byte(browserID))
	_, _ = mac.Write([]byte("poppy-sign-in-csrf"))

	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// poppyReason returns the reason of a typed error of another service, or "".
func poppyReason(err error) string {
	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		return ve.Reason
	}

	return ""
}

func poppyTruncate(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}

	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

// poppyAgentDisplay returns the name and the domain of an agent as the user reads them.
func poppyAgentDisplay(clientID string, name string) (string, string) {
	domain := ""
	if u, err := url.Parse(clientID); err == nil {
		domain = strings.ToLower(u.Hostname())
		if ascii, errASCII := idna.Lookup.ToASCII(domain); errASCII == nil {
			domain = ascii
		}
	}

	// control and format characters, the bidirectional ones among them
	name = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return -1
		}
		return r
	}, name))
	if name == "" {
		return domain, domain
	}

	return poppyTruncate(name, poppyAgentNameMax), domain
}

// poppyPage is the common part of every page of the configuration.
func poppyPage(env *poppySignInEnv, screen poppy.Screen) *poppy.Page {
	res := &poppy.Page{
		Screen: screen,
		OrganizationName: poppyTruncate(
			pmpoppy.EffectiveOrganizationName(strings.TrimSpace(env.p.OrganizationName), env.p.Name),
			poppyOrganizationNameMax,
		),
	}
	if len(env.p.Domains) > 0 {
		res.OrganizationDomain = env.p.Domains[0]
	}

	return res
}

// page is a page of the flow.
func (f *poppySignInFlow) page(screen poppy.Screen) *poppy.Page {
	res := poppyPage(f.env, screen)
	res.Device = f.flow.Device
	res.FlowID = f.id
	res.CSRF = poppyCSRF(f.caller.BrowserID)
	res.AgentName, res.AgentDomain = poppyAgentDisplay(f.flow.ClientID, f.flow.ClientName)
	res.Phone = f.flow.Phone
	res.Email = f.flow.Email
	res.Method = string(pmpoppy.SignInMethodPhone)
	if poppyEmailFlow(f.flow) {
		res.Method = string(pmpoppy.SignInMethodEmail)
	}
	res.Switch = f.env.p.PhoneSignIn() && f.env.p.EmailSignIn()
	// the request a Device flow shows before sign-in names the accounts that may be shared
	if f.flow.Step == poppy.FlowStepReview && f.env.p.EmailSignIn() {
		res.Method = string(pmpoppy.SignInMethodEmail)
		if res.Switch {
			res.Method = poppy.PageMethodEither
		}
	}
	res.UserCode = f.flow.UserCode
	res.Unanswered = f.flow.ApproveUnanswered
	res.Scopes = poppyPageScopes(f.env.p, f.flow.Scopes)

	return res
}

func poppyPageScopes(p *pmpoppy.Poppy, names []string) []poppy.PageScope {
	res := []poppy.PageScope{}
	for _, s := range p.OfferedScopes() {
		if !slices.Contains(names, s.Name) {
			continue
		}
		res = append(res, poppy.PageScope{
			Description:  s.Description,
			Irreversible: s.ScopeHints.Changes == pmpoppy.ScopeChangesIrreversible,
			Changes:      s.ScopeHints.Changes == pmpoppy.ScopeChangesReversible,
			PersonalData: s.ScopeHints.PersonalData != nil && *s.ScopeHints.PersonalData,
		})
	}

	return res
}

// poppyReturnURL adds the answer to the redirect URI. The query of the URI stays as it is.
func poppyReturnURL(redirectURI string, state string, issuer string, name string, value string) string {
	u, err := url.Parse(redirectURI)
	if err != nil {
		return ""
	}

	v := url.Values{}
	v.Set(name, value)
	if state != "" {
		v.Set("state", state)
	}
	v.Set("iss", issuer)
	if u.RawQuery == "" {
		u.RawQuery = v.Encode()
	} else {
		u.RawQuery += "&" + v.Encode()
	}

	return u.String()
}

// poppyScreenError is the OAuth error the "return to the agent" button of a screen carries.
func poppyScreenError(screen poppy.Screen) string {
	switch screen {
	case poppy.ScreenSignInOff, poppy.ScreenAgentBlocked:
		return poppy.OAuthUnauthorizedClient
	case poppy.ScreenCantSend, poppy.ScreenDailyLimit:
		return poppy.OAuthTemporarilyUnavailable
	case poppy.ScreenRequestChanged:
		return poppy.OAuthInvalidScope
	default:
		return poppy.OAuthAccessDenied
	}
}

// withReturn gives the page of a Direct flow the button back to the agent.
func (f *poppySignInFlow) withReturn(res *poppy.Page) *poppy.Page {
	if !f.flow.Device && f.flow.RedirectURI != "" {
		res.ReturnURL = poppyReturnURL(f.flow.RedirectURI, f.flow.State, f.env.issuer, "error", poppyScreenError(res.Screen))
	}

	return res
}

// poppyLoopback tells whether the URI is a loopback redirect URI of an app (RFC 8252 7.3).
func poppyLoopback(u *url.URL) bool {
	return u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
}

// poppyRedirectAllowed tells whether the agent may be sent back to the URI.
func poppyRedirectAllowed(clientID string, redirectURI string, registered []string) bool {
	u, err := url.Parse(redirectURI)
	if err != nil || u.User != nil || u.Fragment != "" || strings.Contains(redirectURI, "#") || u.Host == "" {
		return false
	}
	client, err := url.Parse(clientID)
	if err != nil {
		return false
	}

	for _, item := range registered {
		if poppyLoopback(u) {
			r, errParse := url.Parse(item)
			if errParse != nil || !poppyLoopback(r) || r.User != nil || r.Fragment != "" {
				continue
			}
			// only the port may differ
			a, b := *u, *r
			a.Host, b.Host = a.Hostname(), b.Hostname()
			if a.String() == b.String() {
				return true
			}
			continue
		}
		if item == redirectURI && u.Scheme == "https" && strings.EqualFold(u.Hostname(), client.Hostname()) {
			return true
		}
	}

	return false
}

func isPoppyPrintable(v string, limit int) bool {
	if v == "" || len(v) > limit {
		return false
	}

	return strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r > 0x7e }) < 0
}

// poppyChallengeValid tells whether the value is an S256 code challenge.
func poppyChallengeValid(v string) bool {
	b, err := base64.RawURLEncoding.DecodeString(v)

	return len(v) == 43 && err == nil && len(b) == sha256.Size
}

// poppyScopesOf returns the asked scopes without repeats. It is false when there is none or one of
// them is not configured.
func poppyScopesOf(p *pmpoppy.Poppy, scope string) ([]string, bool) {
	configured := p.ScopeNames()
	res := []string{}
	for _, s := range strings.Split(scope, " ") {
		if s == "" || slices.Contains(res, s) {
			continue
		}
		if !slices.Contains(configured, s) {
			return nil, false
		}
		res = append(res, s)
	}

	return res, len(res) > 0
}

func poppyResourcesValid(p *pmpoppy.Poppy, resources []string) bool {
	for _, resource := range resources {
		if !slices.ContainsFunc(p.Domains, func(d string) bool { return "https://"+d == resource }) {
			return false
		}
	}

	return true
}

// poppyReserve counts one operation. It returns the position of the used up limit, or -1.
func (h *serviceHandler) poppyReserve(ctx context.Context, limits ...poppy.Limit) (int, time.Duration, error) {
	i, wait, err := h.cacheHandler.PoppyLimitReserve(ctx, limits)
	if err != nil {
		logrus.WithField("func", "poppyReserve").Errorf("Could not count the request. err: %v", err)
	}

	return i, wait, err
}

// poppyCreateFlow stores a new flow of the browser.
func (h *serviceHandler) poppyCreateFlow(ctx context.Context, env *poppySignInEnv, caller *poppy.SignInCaller, flow *poppy.Flow, ttl time.Duration) (*poppySignInFlow, error) {
	id, err := poppyRandom()
	if err != nil {
		return nil, err
	}
	flow.PoppyID = env.p.ID
	flow.BrowserHash = poppyHash(caller.BrowserID)
	if err := h.cacheHandler.PoppyFlowCreate(ctx, poppyHash(id), flow, ttl); err != nil {
		return nil, err
	}
	poppymetrics.SignInFlow(flow.Device)
	logrus.WithFields(logrus.Fields{"func": "poppyCreateFlow", "poppy_id": env.p.ID, "client_id": flow.ClientID, "device": flow.Device}).Infof("Started a sign-in flow.")

	return &poppySignInFlow{env: env, caller: caller, id: id, flow: flow}, nil
}

// update applies the change to the newest flow. apply returns false when the change does not apply to
// the flow anymore; update then returns errPoppyFlowLost and the flow as it is.
func (h *serviceHandler) poppyUpdate(ctx context.Context, f *poppySignInFlow, apply func(*poppy.Flow) bool) error {
	key := poppyHash(f.id)
	for range poppySwapAttempts {
		next := *f.flow
		if !apply(&next) {
			return errPoppyFlowLost
		}
		ok, err := h.cacheHandler.PoppyFlowSwap(ctx, key, &next)
		if err != nil {
			return err
		}
		if ok {
			f.flow = &next
			return nil
		}

		current, err := h.cacheHandler.PoppyFlowGet(ctx, key)
		if err != nil {
			return err
		}
		if current == nil {
			return errPoppyFlowLost
		}
		f.flow = current
	}

	return fmt.Errorf("could not store the sign-in flow")
}

// poppyChangedScreen is the screen of a request whose permissions changed, with the same care.
func poppyChangedScreen(flow *poppy.Flow) poppy.Screen {
	if flow.ApproveUnanswered {
		return poppy.ScreenTryAgain
	}

	return poppy.ScreenRequestChanged
}

// poppyGoneScreen is the screen of a request that can not go on. After an approval that did not
// answer, the pages do not claim that nothing was approved.
func poppyGoneScreen(flow *poppy.Flow) poppy.Screen {
	if flow.ApproveUnanswered {
		return poppy.ScreenTryAgain
	}

	return poppy.ScreenRequestExpired
}

// poppyEnd ends a flow that can not continue and returns its screen.
func (h *serviceHandler) poppyEnd(ctx context.Context, f *poppySignInFlow, screen poppy.Screen) *poppy.Page {
	err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step == poppy.FlowStepDone || flow.Step == poppy.FlowStepDeclined {
			return false
		}
		flow.Step = poppy.FlowStepEnded
		flow.Ended = screen
		return true
	})
	if err != nil && !stderrors.Is(err, errPoppyFlowLost) {
		logrus.WithField("func", "poppyEnd").Errorf("Could not end the flow. err: %v", err)
	}

	return f.withReturn(f.page(screen))
}

// PoppyAuthorizeStart answers the authorization request of Direct Sign-In.
func (h *serviceHandler) PoppyAuthorizeStart(ctx context.Context, poppyID string, caller *poppy.SignInCaller, req *poppy.AuthorizeRequest) (*poppy.Page, error) {
	env, err := h.poppySignInState(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	log := logrus.WithFields(logrus.Fields{"func": "PoppyAuthorizeStart", "poppy_id": env.p.ID})

	// counted before anything is fetched from the agent
	i, wait, err := h.poppyReserve(ctx, poppy.Limit{
		Key:    "flow_start." + poppyHash(caller.Address),
		Max:    poppyFlowStartLimit,
		Window: poppyFlowStartWindow,
	})
	if err != nil {
		return poppyPage(env, poppy.ScreenTryAgain), nil //nolint:nilerr // the failure is logged and shown as a page
	}
	if i >= 0 {
		res := poppyPage(env, poppy.ScreenWait)
		res.Wait = wait
		return res, nil
	}

	if req.Repeated ||
		!isPoppyPrintable(req.ClientID, poppy.SignInClientIDMaxLength) ||
		!isPoppyPrintable(req.RedirectURI, poppy.SignInRedirectURIMaxLength) {
		return poppyPage(env, poppy.ScreenBadLink), nil
	}
	doc, err := h.poppySession.ClientDocument(ctx, req.ClientID)
	if err != nil {
		if stderrors.Is(err, poppysession.ErrClientDocument) {
			return poppyPage(env, poppy.ScreenBadLink), nil
		}
		log.Infof("Could not look up the agent now. err: %v", err)
		return poppyPage(env, poppy.ScreenTryAgain), nil
	}
	if !poppyRedirectAllowed(req.ClientID, req.RedirectURI, doc.RedirectURIs) {
		return poppyPage(env, poppy.ScreenBadLink), nil
	}

	// from here on the redirect URI is the agent's own, so the pages can offer the way back
	state := req.State
	if len(state) > poppy.SignInStateMaxLength {
		state = ""
	}
	refuse := func(screen poppy.Screen, code string) *poppy.Page {
		res := poppyPage(env, screen)
		res.AgentName, res.AgentDomain = poppyAgentDisplay(req.ClientID, doc.Name)
		res.ReturnURL = poppyReturnURL(req.RedirectURI, state, env.issuer, "error", code)
		return res
	}

	scopes, scopesOK := poppyScopesOf(env.p, req.Scope)
	switch {
	case slices.Contains(env.p.BlockedClientIDs, req.ClientID):
		return refuse(poppy.ScreenAgentBlocked, poppy.OAuthUnauthorizedClient), nil
	case !env.p.OffersSignIn():
		return refuse(poppy.ScreenSignInOff, poppy.OAuthUnauthorizedClient), nil
	case len(req.State) > poppy.SignInStateMaxLength:
		return refuse(poppy.ScreenInvalidRequest, poppy.OAuthInvalidRequest), nil
	case req.ResponseType != "code":
		return refuse(poppy.ScreenInvalidRequest, "unsupported_response_type"), nil
	case req.CodeChallengeMethod != "S256" || !poppyChallengeValid(req.CodeChallenge):
		return refuse(poppy.ScreenInvalidRequest, poppy.OAuthInvalidRequest), nil
	case !scopesOK:
		return refuse(poppy.ScreenInvalidRequest, poppy.OAuthInvalidScope), nil
	case !poppyResourcesValid(env.p, req.Resources):
		return refuse(poppy.ScreenInvalidRequest, poppy.OAuthInvalidTarget), nil
	}

	f, err := h.poppyCreateFlow(ctx, env, caller, &poppy.Flow{
		Step:          poppyStartStep(env.p),
		ClientID:      req.ClientID,
		ClientName:    doc.Name,
		Scopes:        scopes,
		RedirectURI:   req.RedirectURI,
		State:         state,
		CodeChallenge: req.CodeChallenge,
	}, poppyFlowLifetime)
	if err != nil {
		log.Errorf("Could not create the flow. err: %v", err)
		return poppyPage(env, poppy.ScreenTryAgain), nil
	}

	return h.poppyCurrent(f), nil
}

// poppyValidCSRF tells whether the form was sent from a page of this browser.
func poppyValidCSRF(caller *poppy.SignInCaller, csrf string) bool {
	return caller.BrowserID != "" && hmac.Equal([]byte(csrf), []byte(poppyCSRF(caller.BrowserID)))
}

// poppyExpired is the page of a form whose flow is gone or not of this browser.
func poppyExpired(env *poppySignInEnv, device bool) *poppy.Page {
	res := poppyPage(env, poppy.ScreenRequestExpired)
	res.Device = device

	return res
}

// poppyLoadFlow returns the flow of a submitted form, or nil when it is not a flow of this browser.
func (h *serviceHandler) poppyLoadFlow(ctx context.Context, env *poppySignInEnv, caller *poppy.SignInCaller, device bool, flowID string) (*poppySignInFlow, error) {
	if flowID == "" {
		return nil, nil
	}
	flow, err := h.cacheHandler.PoppyFlowGet(ctx, poppyHash(flowID))
	if err != nil {
		return nil, err
	}
	if flow == nil || flow.Device != device || flow.PoppyID != env.p.ID ||
		!hmac.Equal([]byte(flow.BrowserHash), []byte(poppyHash(caller.BrowserID))) {
		return nil, nil
	}

	return &poppySignInFlow{env: env, caller: caller, id: flowID, flow: flow}, nil
}

// poppySettle waits while another request works on the flow, and tells whether it waited for a
// send. An approval whose request never answered goes back to the step it came from.
func (h *serviceHandler) poppySettle(ctx context.Context, f *poppySignInFlow) (bool, error) {
	waited := false
	for {
		now := *h.utilHandler.TimeNow()
		switch {
		case now.Before(f.flow.SendingUntil):
			waited = true
		case f.flow.Step == poppy.FlowStepApproving && now.Before(f.flow.ApprovingUntil):
		case f.flow.Step == poppy.FlowStepApproving:
			err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
				if flow.Step != poppy.FlowStepApproving {
					return false
				}
				poppyUnanswered(flow)
				return true
			})
			if stderrors.Is(err, errPoppyFlowLost) {
				return waited, nil
			}
			return waited, err
		default:
			return waited, nil
		}

		select {
		case <-ctx.Done():
			return waited, ctx.Err()
		case <-time.After(poppyLeasePoll):
		}

		current, err := h.cacheHandler.PoppyFlowGet(ctx, poppyHash(f.id))
		if err != nil {
			return waited, err
		}
		if current == nil {
			return waited, errPoppyFlowLost
		}
		f.flow = current
	}
}

// poppyUnanswered returns a flow to the step before its approval.
func poppyUnanswered(flow *poppy.Flow) {
	switch {
	case flow.Device && flow.Email != "":
		flow.Step = poppy.FlowStepEmailCode
	case flow.Device:
		flow.Step = poppy.FlowStepCode
	case flow.Email != "":
		flow.Step = poppy.FlowStepEmailVerified
	default:
		flow.Step = poppy.FlowStepVerified
	}
	flow.ApprovingUntil = time.Time{}
	flow.ApproveUnanswered = true
}

// poppyStartStep is the first sign-in step of the offered methods.
func poppyStartStep(p *pmpoppy.Poppy) poppy.FlowStep {
	switch {
	case p.PhoneSignIn() && p.EmailSignIn():
		return poppy.FlowStepChoose
	case p.EmailSignIn():
		return poppy.FlowStepEmail
	default:
		return poppy.FlowStepPhone
	}
}

// poppyEmailFlow tells whether the flow is at an email sign-in.
func poppyEmailFlow(flow *poppy.Flow) bool {
	switch flow.Step {
	case poppy.FlowStepEmail, poppy.FlowStepEmailCode, poppy.FlowStepEmailVerified:
		return true
	default:
		return flow.Email != ""
	}
}

// poppyStepOffered tells whether the method of the step is still offered.
func poppyStepOffered(p *pmpoppy.Poppy, step poppy.FlowStep) bool {
	switch step {
	case poppy.FlowStepChoose:
		return p.PhoneSignIn() && p.EmailSignIn()
	case poppy.FlowStepPhone, poppy.FlowStepCode, poppy.FlowStepVerified:
		return p.PhoneSignIn()
	case poppy.FlowStepEmail, poppy.FlowStepEmailCode, poppy.FlowStepEmailVerified:
		return p.EmailSignIn()
	default:
		return true
	}
}

// poppyAccountLost tells whether a step that needs a proven account does not hold exactly the value of
// its method. A version that does not know email sign-in writes a flow back without the address.
func poppyAccountLost(flow *poppy.Flow) bool {
	switch flow.Step {
	case poppy.FlowStepCode, poppy.FlowStepVerified:
		return flow.Phone == "" || flow.Email != ""
	case poppy.FlowStepEmailCode, poppy.FlowStepEmailVerified:
		return flow.Email == "" || flow.Phone != ""
	case poppy.FlowStepApproving:
		return (flow.Phone == "") == (flow.Email == "")
	default:
		return false
	}
}

// poppyClearAccount drops the account and the code of a flow.
func poppyClearAccount(flow *poppy.Flow) {
	flow.Phone = ""
	flow.Email = ""
	flow.CodeHash = ""
}

// poppyMoveStep takes the flow from one step to another and drops its account and code.
func (h *serviceHandler) poppyMoveStep(ctx context.Context, f *poppySignInFlow, to poppy.FlowStep) (*poppy.Page, error) {
	from := f.flow.Step
	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step != from || h.utilHandler.TimeNow().Before(flow.SendingUntil) {
			return false
		}
		flow.Step = to
		poppyClearAccount(flow)
		return true
	}); err != nil {
		return nil, err
	}

	return h.poppyCurrent(f), nil
}

// poppyCurrent is the screen of the step the flow is at.
func (h *serviceHandler) poppyCurrent(f *poppySignInFlow) *poppy.Page {
	flow := f.flow
	if flow.Step != poppy.FlowStepApproving && poppyAccountLost(flow) {
		return f.withReturn(f.page(poppyGoneScreen(flow)))
	}

	switch flow.Step {
	case poppy.FlowStepReview:
		return f.page(poppy.ScreenReview)
	case poppy.FlowStepChoose:
		return f.page(poppy.ScreenChoose)
	case poppy.FlowStepPhone:
		return f.page(poppy.ScreenPhone)
	case poppy.FlowStepEmail:
		return f.page(poppy.ScreenEmail)
	case poppy.FlowStepCode, poppy.FlowStepEmailCode:
		usable := h.utilHandler.TimeNow().Before(flow.CodeExpire)
		switch {
		case usable && flow.Tries > 0:
			return f.page(poppy.ScreenCode)
		case flow.CodesSent >= poppyCodesPerFlow:
			return f.withReturn(f.page(poppyGoneScreen(f.flow)))
		case usable:
			return f.page(poppy.ScreenTooManyTries)
		default:
			return f.page(poppy.ScreenCodeExpired)
		}
	case poppy.FlowStepVerified, poppy.FlowStepEmailVerified:
		return f.page(poppy.ScreenApprove)
	case poppy.FlowStepDone:
		res := f.page(poppy.ScreenDone)
		res.ReturnURL = flow.ResultURL
		res.AutoReturn = flow.ResultURL != ""
		return res
	case poppy.FlowStepDeclined:
		res := f.page(poppy.ScreenDeclined)
		res.ReturnURL = flow.ResultURL
		res.AutoReturn = flow.ResultURL != ""
		return res
	case poppy.FlowStepEnded:
		return f.withReturn(f.page(flow.Ended))
	default:
		return f.page(poppy.ScreenTryAgain)
	}
}

// PoppyAuthorizeStep answers a submitted form of Direct Sign-In.
func (h *serviceHandler) PoppyAuthorizeStep(ctx context.Context, poppyID string, caller *poppy.SignInCaller, in *poppy.PageInput) (*poppy.Page, error) {
	env, err := h.poppySignInState(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if !poppyValidCSRF(caller, in.CSRF) {
		return poppyExpired(env, false), nil
	}

	return h.poppyStep(ctx, env, caller, false, in), nil
}

// poppyStep answers a submitted form of an existing flow.
func (h *serviceHandler) poppyStep(ctx context.Context, env *poppySignInEnv, caller *poppy.SignInCaller, device bool, in *poppy.PageInput) *poppy.Page {
	// A second click makes the browser drop the first request. The work goes on, so that the second
	// request finds its result.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), poppyStepTimeout)
	defer cancel()
	log := logrus.WithFields(logrus.Fields{"func": "poppyStep", "poppy_id": env.p.ID, "action": in.Action})

	tryAgain := poppyPage(env, poppy.ScreenTryAgain)
	tryAgain.Device = device

	f, err := h.poppyLoadFlow(ctx, env, caller, device, in.FlowID)
	if err != nil {
		log.Errorf("Could not read the flow. err: %v", err)
		return tryAgain
	}
	if f == nil {
		return poppyExpired(env, device)
	}
	// what the flow was when the form arrived, to see the work of another request
	seq, codeHash := f.flow.SendSeq, f.flow.CodeHash

	for range poppyStepAttempts {
		waited, err := h.poppySettle(ctx, f)
		if err != nil {
			if stderrors.Is(err, errPoppyFlowLost) {
				return poppyExpired(env, device)
			}
			log.Errorf("Could not wait for the flow. err: %v", err)
			return tryAgain
		}

		// a second click on a send button shows the result of the first
		if (in.Action == poppy.ActionSend || in.Action == poppy.ActionResend) && (waited || f.flow.SendSeq != seq) {
			res := h.poppyCurrent(f)
			if in.Action == poppy.ActionResend && res.Screen == poppy.ScreenCode && f.flow.CodeHash != codeHash {
				res.Note = poppy.PageNoteResent
			}
			return res
		}

		version := f.flow.Version
		res, err := h.poppyHandle(ctx, f, in)
		switch {
		case err == nil:
			return res
		case !stderrors.Is(err, errPoppyFlowLost):
			log.Errorf("Could not handle the form. err: %v", err)
			return tryAgain
		}

		// another request moved the flow on: look at where it is now
		current, err := h.cacheHandler.PoppyFlowGet(ctx, poppyHash(f.id))
		if err != nil {
			log.Errorf("Could not read the flow. err: %v", err)
			return tryAgain
		}
		if current == nil {
			return poppyExpired(env, device)
		}
		f.flow = current
		if current.Version == version {
			// nothing moved: the flow does not accept the form
			return h.poppyCurrent(f)
		}
	}

	return tryAgain
}

// poppyHandle answers the form for the flow as it is.
func (h *serviceHandler) poppyHandle(ctx context.Context, f *poppySignInFlow, in *poppy.PageInput) (*poppy.Page, error) {
	env := f.env
	switch f.flow.Step {
	case poppy.FlowStepDone, poppy.FlowStepDeclined, poppy.FlowStepEnded:
		return h.poppyCurrent(f), nil
	}

	// a user can always decline, also after the settings changed
	if in.Action == poppy.ActionDecline {
		return h.poppyDecline(ctx, f)
	}

	// the settings may have changed since the flow started
	switch {
	case slices.Contains(env.p.BlockedClientIDs, f.flow.ClientID):
		return h.poppyEnd(ctx, f, poppy.ScreenAgentBlocked), nil
	case !env.p.OffersSignIn():
		return h.poppyEnd(ctx, f, poppy.ScreenSignInOff), nil
	case len(poppyPageScopes(env.p, f.flow.Scopes)) != len(f.flow.Scopes):
		return h.poppyEnd(ctx, f, poppyChangedScreen(f.flow)), nil
	case poppyAccountLost(f.flow):
		return h.poppyEnd(ctx, f, poppyGoneScreen(f.flow)), nil
	case !poppyStepOffered(env.p, f.flow.Step):
		// the method of the step was turned off: the form is not acted on and the flow goes on with
		// the method that is left
		return h.poppyMoveStep(ctx, f, poppyStartStep(env.p))
	}

	return h.poppyAction(ctx, f, in)
}

// poppyAction runs the action when the step accepts it, and shows the current step otherwise.
func (h *serviceHandler) poppyAction(ctx context.Context, f *poppySignInFlow, in *poppy.PageInput) (*poppy.Page, error) {
	step := f.flow.Step
	switch {
	case in.Action == poppy.ActionContinue && step == poppy.FlowStepReview:
		return h.poppyMoveStep(ctx, f, poppyStartStep(f.env.p))

	case in.Action == poppy.ActionUsePhone && (step == poppy.FlowStepChoose || step == poppy.FlowStepEmail) && f.env.p.PhoneSignIn():
		return h.poppyMoveStep(ctx, f, poppy.FlowStepPhone)

	case in.Action == poppy.ActionUseEmail && (step == poppy.FlowStepChoose || step == poppy.FlowStepPhone) && f.env.p.EmailSignIn():
		return h.poppyMoveStep(ctx, f, poppy.FlowStepEmail)

	case in.Action == poppy.ActionSend && step == poppy.FlowStepPhone:
		return h.poppySend(ctx, f, in.Phone, false)

	case in.Action == poppy.ActionSend && step == poppy.FlowStepEmail:
		return h.poppySendEmail(ctx, f, in.Email, false)

	case in.Action == poppy.ActionResend && step == poppy.FlowStepCode:
		return h.poppySend(ctx, f, f.flow.Phone, true)

	case in.Action == poppy.ActionResend && step == poppy.FlowStepEmailCode:
		return h.poppySendEmail(ctx, f, f.flow.Email, true)

	case in.Action == poppy.ActionChange && step == poppy.FlowStepCode:
		return h.poppyMoveStep(ctx, f, poppy.FlowStepPhone)

	case in.Action == poppy.ActionChange && step == poppy.FlowStepEmailCode:
		return h.poppyMoveStep(ctx, f, poppy.FlowStepEmail)

	case in.Action == poppy.ActionVerify && (step == poppy.FlowStepCode || step == poppy.FlowStepEmailCode):
		return h.poppyVerify(ctx, f, in.Code)

	case in.Action == poppy.ActionApprove && (step == poppy.FlowStepVerified || step == poppy.FlowStepEmailVerified):
		return h.poppyApproveDirect(ctx, f)
	}

	return h.poppyCurrent(f), nil
}

// poppyDecline records that the user declines.
func (h *serviceHandler) poppyDecline(ctx context.Context, f *poppySignInFlow) (*poppy.Page, error) {
	if f.flow.Device {
		return h.poppyDeclineDevice(ctx, f)
	}

	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		switch flow.Step {
		case poppy.FlowStepChoose, poppy.FlowStepPhone, poppy.FlowStepCode, poppy.FlowStepVerified,
			poppy.FlowStepEmail, poppy.FlowStepEmailCode, poppy.FlowStepEmailVerified:
		default:
			return false
		}
		flow.Step = poppy.FlowStepDeclined
		flow.SendingUntil = time.Time{}
		flow.ResultURL = poppyReturnURL(flow.RedirectURI, flow.State, f.env.issuer, "error", poppy.OAuthAccessDenied)
		return true
	}); err != nil {
		return nil, err
	}
	poppymetrics.SignIn(false, poppymetrics.SignInDeclined)

	return h.poppyCurrent(f), nil
}

// poppyApproveDirect creates the authorization code of an approved Direct flow.
func (h *serviceHandler) poppyApproveDirect(ctx context.Context, f *poppySignInFlow) (*poppy.Page, error) {
	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step != poppy.FlowStepVerified && flow.Step != poppy.FlowStepEmailVerified {
			return false
		}
		flow.Step = poppy.FlowStepApproving
		flow.ApprovingUntil = h.utilHandler.TimeNow().Add(poppyApproveLease)
		return true
	}); err != nil {
		return nil, err
	}

	code, err := h.reqHandler.PoppyV1PoppyAuthorizationCodeCreate(ctx, f.env.p.ID, f.flow.ClientID, f.flow.Phone, f.flow.Email, f.flow.Scopes, f.flow.RedirectURI, f.flow.CodeChallenge)
	if err != nil {
		switch poppyReason(err) {
		case poppyReasonUnauthorizedClient:
			return h.poppyEnd(ctx, f, poppy.ScreenAgentBlocked), nil
		case poppyReasonSignInDisabled:
			return h.poppyEnd(ctx, f, poppy.ScreenSignInOff), nil
		case poppyReasonInvalidScope:
			return h.poppyEnd(ctx, f, poppy.ScreenRequestChanged), nil
		case poppyReasonInvalidRequest:
			return h.poppyEnd(ctx, f, poppy.ScreenRequestExpired), nil
		}
	}
	if err != nil || code == nil || code.Code == "" {
		poppymetrics.SignIn(false, poppymetrics.SignInFailed)
		return h.poppyApprovalFailed(ctx, f, err)
	}

	return h.poppyDone(ctx, f, poppyReturnURL(f.flow.RedirectURI, f.flow.State, f.env.issuer, "code", code.Code))
}

// poppyDone records an approval.
func (h *serviceHandler) poppyDone(ctx context.Context, f *poppySignInFlow, resultURL string) (*poppy.Page, error) {
	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step == poppy.FlowStepDone || flow.Step == poppy.FlowStepDeclined {
			return false
		}
		flow.Step = poppy.FlowStepDone
		flow.ApprovingUntil = time.Time{}
		flow.ResultURL = resultURL
		return true
	}); err != nil {
		return nil, err
	}
	poppymetrics.SignIn(f.flow.Device, poppymetrics.SignInApproved)
	logrus.WithFields(logrus.Fields{"func": "poppyDone", "poppy_id": f.env.p.ID, "client_id": f.flow.ClientID, "device": f.flow.Device}).Infof("The sign-in was approved.")

	return h.poppyCurrent(f), nil
}

// poppyApprovalFailed returns the flow to the step before the approval, which can be submitted again.
func (h *serviceHandler) poppyApprovalFailed(ctx context.Context, f *poppySignInFlow, cause error) (*poppy.Page, error) {
	logrus.WithFields(logrus.Fields{"func": "poppyApprovalFailed", "poppy_id": f.env.p.ID}).Errorf("Could not approve the sign-in. err: %v", cause)

	if err := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step != poppy.FlowStepApproving {
			return false
		}
		poppyUnanswered(flow)
		return true
	}); err != nil {
		return nil, err
	}
	res := h.poppyCurrent(f)
	res.Note = poppy.PageNoteTryAgain

	return res, nil
}
