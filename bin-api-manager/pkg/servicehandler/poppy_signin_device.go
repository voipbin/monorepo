package servicehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/poppymetrics"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	pmsignin "monorepo/bin-poppy-manager/models/signin"

	"github.com/sirupsen/logrus"
)

const (
	poppyUserCodeTypedMax = 12

	poppyUserCodeAddressLimit = 30
	poppyUserCodeConfigLimit  = 300
	poppyUserCodeWindow       = 10 * time.Minute

	poppyDeviceAgentLimit  = 600
	poppyDeviceConfigLimit = 3000
	poppyDeviceWindow      = 10 * time.Minute
)

// PoppyDeviceAuthorization starts a Device Sign-In of an agent (RFC 8628 3.1).
func (h *serviceHandler) PoppyDeviceAuthorization(ctx context.Context, poppyID string, req *poppy.DeviceAuthorizationRequest) (*poppy.DeviceAuthorizationResponse, error) {
	env, err := h.poppySignInState(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if !env.p.OffersSignIn() {
		return nil, poppy.NewOAuthError(poppy.OAuthUnauthorizedClient)
	}
	log := logrus.WithFields(logrus.Fields{"func": "PoppyDeviceAuthorization", "poppy_id": env.p.ID})

	clientID, err := h.poppyClient(ctx, &poppy.SignIn{PoppyID: env.p.ID, Issuer: env.issuer},
		req.ClientAssertionType, req.ClientAssertion, req.ClientID, env.p.BlockedClientIDs)
	if err != nil {
		return nil, err
	}
	if len(clientID) > poppy.SignInClientIDMaxLength {
		return nil, poppy.NewOAuthError(poppy.OAuthInvalidClient)
	}

	scopes, ok := poppyScopesOf(env.p, req.Scope)
	if !ok {
		return nil, poppy.NewOAuthError(poppy.OAuthInvalidScope)
	}
	if !poppyResourcesValid(env.p, req.Resources) {
		return nil, poppy.NewOAuthError(poppy.OAuthInvalidTarget)
	}

	// counted after the assertion, so that nobody can use up the count of an agent
	id := env.p.ID.String()
	i, wait, err := h.poppyReserve(ctx,
		poppy.Limit{Key: "device_agent." + poppyHash(id, clientID), Max: poppyDeviceAgentLimit, Window: poppyDeviceWindow},
		poppy.Limit{Key: "device_config." + poppyHash(id), Max: poppyDeviceConfigLimit, Window: poppyDeviceWindow},
	)
	if err != nil {
		return nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}
	if i >= 0 {
		return nil, poppy.NewOAuthRateLimited(wait)
	}

	res, err := h.reqHandler.PoppyV1PoppyDeviceCodeCreate(ctx, env.p.ID, clientID, scopes)
	if err != nil {
		switch poppyReason(err) {
		case poppyReasonNotFound:
			return nil, serviceerrors.ErrNotFound
		case poppyReasonInvalidScope:
			return nil, poppy.NewOAuthError(poppy.OAuthInvalidScope)
		case poppyReasonUnauthorizedClient:
			return nil, poppy.NewOAuthError(poppy.OAuthInvalidClient)
		case poppyReasonSignInDisabled:
			return nil, poppy.NewOAuthError(poppy.OAuthUnauthorizedClient)
		case poppyReasonInvalidRequest:
			return nil, poppy.NewOAuthError(poppy.OAuthInvalidRequest)
		}
		log.Errorf("Could not create the device code. err: %v", err)
		return nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}
	if res == nil || res.DeviceCode == "" || res.UserCode == "" {
		log.Errorf("The answer of the sign-in storage is incomplete.")
		return nil, poppy.NewOAuthError(poppy.OAuthTemporarilyUnavailable)
	}

	verification := env.issuer + poppy.VerificationURISuffix

	return &poppy.DeviceAuthorizationResponse{
		DeviceCode:              res.DeviceCode,
		UserCode:                res.UserCode,
		VerificationURI:         verification,
		VerificationURIComplete: verification + "?user_code=" + url.QueryEscape(res.UserCode),
		ExpiresIn:               res.ExpiresIn,
		Interval:                res.Interval,
	}, nil
}

// poppyUserCodePage is the page where the user types the code of the agent.
func poppyUserCodePage(env *poppySignInEnv, caller *poppy.SignInCaller, userCode string) *poppy.Page {
	res := poppyPage(env, poppy.ScreenUserCode)
	res.Device = true
	res.CSRF = poppyCSRF(caller.BrowserID)
	res.UserCode = poppyTruncate(strings.TrimSpace(userCode), poppyUserCodeTypedMax)

	return res
}

// poppyDevicePage is a page of the Device pages that belongs to no flow.
func poppyDevicePage(env *poppySignInEnv, screen poppy.Screen) *poppy.Page {
	res := poppyPage(env, screen)
	res.Device = true

	return res
}

// PoppyDeviceStart shows the verification page. Opening it approves nothing.
func (h *serviceHandler) PoppyDeviceStart(ctx context.Context, poppyID string, caller *poppy.SignInCaller, userCode string) (*poppy.Page, error) {
	env, err := h.poppySignInState(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if !env.p.OffersSignIn() {
		return poppyDevicePage(env, poppy.ScreenSignInOff), nil
	}

	return poppyUserCodePage(env, caller, userCode), nil
}

// PoppyDeviceStep answers a submitted form of Device Sign-In.
func (h *serviceHandler) PoppyDeviceStep(ctx context.Context, poppyID string, caller *poppy.SignInCaller, in *poppy.PageInput) (*poppy.Page, error) {
	env, err := h.poppySignInState(ctx, poppyID)
	if err != nil {
		return nil, err
	}
	if !poppyValidCSRF(caller, in.CSRF) {
		return poppyExpired(env, true), nil
	}
	if in.Action == poppy.ActionLookup {
		return h.poppyLookup(ctx, env, caller, in.UserCode), nil
	}

	return h.poppyStep(ctx, env, caller, true, in), nil
}

// poppyLookup starts the flow of a typed user code.
func (h *serviceHandler) poppyLookup(ctx context.Context, env *poppySignInEnv, caller *poppy.SignInCaller, userCode string) *poppy.Page {
	log := logrus.WithFields(logrus.Fields{"func": "poppyLookup", "poppy_id": env.p.ID})

	if !env.p.OffersSignIn() {
		return poppyDevicePage(env, poppy.ScreenSignInOff)
	}

	i, wait, err := h.poppyReserve(ctx,
		poppy.Limit{Key: "user_code_address." + poppyHash(caller.Address), Max: poppyUserCodeAddressLimit, Window: poppyUserCodeWindow},
		poppy.Limit{Key: "user_code_config." + poppyHash(env.p.ID.String()), Max: poppyUserCodeConfigLimit, Window: poppyUserCodeWindow},
	)
	if err != nil {
		return poppyDevicePage(env, poppy.ScreenTryAgain)
	}
	if i >= 0 {
		res := poppyUserCodePage(env, caller, userCode)
		res.Error = poppy.PageErrorTooManyRequests
		res.Wait = wait
		return res
	}

	unknown := poppyUserCodePage(env, caller, userCode)
	unknown.Error = poppy.PageErrorUnknownUserCode
	userCode = strings.TrimSpace(userCode)
	if userCode == "" || len(userCode) > poppyUserCodeTypedMax {
		return unknown
	}

	request, err := h.reqHandler.PoppyV1PoppyDeviceCodeLookup(ctx, env.p.ID, userCode)
	if err != nil {
		switch poppyReason(err) {
		case poppyReasonUserCodeNotFound:
			return unknown
		case poppyReasonUnauthorizedClient:
			return poppyDevicePage(env, poppy.ScreenAgentBlocked)
		case poppyReasonSignInDisabled:
			return poppyDevicePage(env, poppy.ScreenSignInOff)
		}
		log.Errorf("Could not look up the user code. err: %v", err)
		return poppyDevicePage(env, poppy.ScreenTryAgain)
	}
	if request == nil {
		return poppyDevicePage(env, poppy.ScreenTryAgain)
	}
	if request.Status != pmsignin.DeviceCodeStatusPending {
		return poppyDevicePage(env, poppy.ScreenAlreadyUsed)
	}

	scopes := []string{}
	for _, s := range env.p.ScopeNames() {
		if slices.Contains(request.Scopes, s) {
			scopes = append(scopes, s)
		}
	}
	if len(scopes) == 0 {
		return poppyDevicePage(env, poppy.ScreenRequestChanged)
	}

	ttl := poppyFlowLifetime
	if request.TMExpire != nil {
		ttl = min(ttl, request.TMExpire.Sub(*h.utilHandler.TimeNow()))
	}
	if ttl <= 0 {
		return unknown
	}

	// the name is for the user only: without it the domain is shown
	name := ""
	if doc, errDoc := h.poppySession.ClientDocument(ctx, request.ClientID); errDoc == nil {
		name = doc.Name
	}

	f, err := h.poppyCreateFlow(ctx, env, caller, &poppy.Flow{
		Device:     true,
		Step:       poppy.FlowStepReview,
		ClientID:   request.ClientID,
		ClientName: name,
		Scopes:     scopes,
		UserCode:   poppyShowUserCode(userCode),
	}, ttl)
	if err != nil {
		log.Errorf("Could not create the flow. err: %v", err)
		return poppyDevicePage(env, poppy.ScreenTryAgain)
	}

	return f.page(poppy.ScreenReview)
}

// poppyShowUserCode writes a typed user code the way agents show it.
func poppyShowUserCode(v string) string {
	v = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(v))
	if len(v) != 8 {
		return v
	}

	return v[:4] + "-" + v[4:]
}

// poppyDeviceUsed looks up a user code that the storage no longer accepts after an approval of
// this flow that did not answer.
func (h *serviceHandler) poppyDeviceUsed(ctx context.Context, f *poppySignInFlow) (*poppy.Page, error) {
	request, err := h.reqHandler.PoppyV1PoppyDeviceCodeLookup(ctx, f.env.p.ID, f.flow.UserCode)
	switch {
	case poppyReason(err) == poppyReasonUserCodeNotFound:
		return h.poppyEnd(ctx, f, poppyGoneScreen(f.flow)), nil
	case poppyReason(err) == poppyReasonSignInDisabled:
		return h.poppyEnd(ctx, f, poppy.ScreenSignInOff), nil
	case poppyReason(err) == poppyReasonUnauthorizedClient:
		return h.poppyEnd(ctx, f, poppy.ScreenAgentBlocked), nil
	case err != nil:
		poppymetrics.SignIn(true, poppymetrics.SignInFailed)
		return nil, fmt.Errorf("could not look up the user code: %w", err)
	case request != nil && (request.Status == pmsignin.DeviceCodeStatusApproved || request.Status == pmsignin.DeviceCodeStatusConsumed):
		return h.poppyDone(ctx, f, "")
	default:
		return h.poppyEnd(ctx, f, poppy.ScreenAlreadyUsed), nil
	}
}

// poppyApproveDevice approves the request of the user code.
func (h *serviceHandler) poppyApproveDevice(ctx context.Context, f *poppySignInFlow) (*poppy.Page, error) {
	res, err := h.reqHandler.PoppyV1PoppyDeviceCodeApprove(ctx, f.env.p.ID, f.flow.UserCode, f.flow.Phone, f.flow.Email, f.flow.Scopes)
	if err != nil {
		switch poppyReason(err) {
		case poppyReasonUserCodeNotFound:
			if !f.flow.ApproveUnanswered {
				return h.poppyEnd(ctx, f, poppy.ScreenRequestExpired), nil
			}
			page, errUsed := h.poppyDeviceUsed(ctx, f)
			if errUsed != nil {
				return h.poppyApprovalFailed(ctx, f, errUsed)
			}
			return page, nil
		case poppyReasonUnauthorizedClient:
			return h.poppyEnd(ctx, f, poppy.ScreenAgentBlocked), nil
		case poppyReasonSignInDisabled:
			return h.poppyEnd(ctx, f, poppy.ScreenSignInOff), nil
		case poppyReasonInvalidScope:
			return h.poppyEnd(ctx, f, poppy.ScreenRequestChanged), nil
		}
	}
	if err != nil || res == nil {
		poppymetrics.SignIn(true, poppymetrics.SignInFailed)
		return h.poppyApprovalFailed(ctx, f, err)
	}

	return h.poppyDone(ctx, f, "")
}

// poppyDeclineDevice denies the device code. It is recorded only when the storage accepted it.
func (h *serviceHandler) poppyDeclineDevice(ctx context.Context, f *poppySignInFlow) (*poppy.Page, error) {
	_, err := h.reqHandler.PoppyV1PoppyDeviceCodeDeny(ctx, f.env.p.ID, f.flow.UserCode)
	switch {
	case err == nil:
		poppymetrics.SignIn(true, poppymetrics.SignInDeclined)
	case poppyReason(err) == poppyReasonUserCodeNotFound && f.flow.ApproveUnanswered:
		return h.poppyDeviceUsed(ctx, f)
	case poppyReason(err) == poppyReasonUserCodeNotFound:
		return h.poppyEnd(ctx, f, poppy.ScreenAlreadyUsed), nil
	default:
		poppymetrics.SignIn(true, poppymetrics.SignInFailed)
		logrus.WithFields(logrus.Fields{"func": "poppyDeclineDevice", "poppy_id": f.env.p.ID}).Errorf("Could not deny the request. err: %v", err)
		res := h.poppyCurrent(f)
		res.Note = poppy.PageNoteTryAgain
		return res, nil
	}

	if errUpdate := h.poppyUpdate(ctx, f, func(flow *poppy.Flow) bool {
		if flow.Step == poppy.FlowStepDone || flow.Step == poppy.FlowStepDeclined {
			return false
		}
		flow.Step = poppy.FlowStepDeclined
		flow.SendingUntil = time.Time{}
		return true
	}); errUpdate != nil && !stderrors.Is(errUpdate, errPoppyFlowLost) {
		return nil, errUpdate
	}

	return h.poppyCurrent(f), nil
}
