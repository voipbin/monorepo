package servicehandler

import (
	"context"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// serviceAgentInterpretLegOwned returns the call when it is the own leg of the agent, and
// serviceerrors.ErrPermissionDenied in every other case. The cases are not distinguished (a missing or
// deleted call, a read error, a leg of another agent or a customer leg, a call that is not progressing),
// so that the answer is no oracle of the existence or the state of a call.
//
// The owner of a call is trusted only when it comes from the platform path that connected the call to the agent:
//   - incoming: the source is an extension or an agent (a tel or sip source carries a caller id that the caller controls).
//   - outgoing: the call belongs to a groupcall that is owned by the agent and that dials only agents or
//     extensions. The owner of a call that was dialed to a tel or sip destination is not trusted, because an agent can
//     register any tel or sip address on its own profile.
//
// It is a separate function from serviceAgentCallOwned on purpose: the behavior for recordings does not change.
func (h *serviceHandler) serviceAgentInterpretLegOwned(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID) (*cmcall.Call, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "serviceAgentInterpretLegOwned",
		"call_id": callID,
	})

	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	agentID := a.AgentID()
	if agentID == uuid.Nil || callID == uuid.Nil {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if !h.hasPermission(ctx, a, a.CustomerID, amagent.PermissionAll) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	c, err := h.callGet(ctx, callID)
	if err != nil {
		log.Debugf("Could not get the call. err: %v", err)
		return nil, serviceerrors.ErrPermissionDenied
	}

	// explicit comparison: hasPermission skips the customer check for the project super admin.
	if c.CustomerID != a.CustomerID {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if c.OwnerType != commonidentity.OwnerTypeAgent || c.OwnerID != agentID {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if c.Status != cmcall.StatusProgressing {
		return nil, serviceerrors.ErrPermissionDenied
	}

	switch c.Direction {
	case cmcall.DirectionIncoming:
		if c.Source.Type != commonaddress.TypeExtension && c.Source.Type != commonaddress.TypeAgent {
			return nil, serviceerrors.ErrPermissionDenied
		}

	case cmcall.DirectionOutgoing:
		if !h.serviceAgentInterpretGroupcallOwned(ctx, a, c) {
			return nil, serviceerrors.ErrPermissionDenied
		}

	default:
		return nil, serviceerrors.ErrPermissionDenied
	}

	return c, nil
}

// serviceAgentInterpretGroupcallOwned returns true when the groupcall of the outgoing call belongs to the
// customer and to the agent and dials only agent or extension destinations.
func (h *serviceHandler) serviceAgentInterpretGroupcallOwned(ctx context.Context, a *auth.AuthIdentity, c *cmcall.Call) bool {
	if c.GroupcallID == uuid.Nil {
		return false
	}

	gc, err := h.reqHandler.CallV1GroupcallGet(ctx, c.GroupcallID)
	if err != nil || gc == nil {
		return false
	}

	if gc.CustomerID != a.CustomerID {
		return false
	}

	if gc.OwnerType != commonidentity.OwnerTypeAgent || gc.OwnerID != a.AgentID() {
		return false
	}

	if len(gc.Destinations) == 0 {
		return false
	}

	for _, d := range gc.Destinations {
		if d.Type != commonaddress.TypeAgent && d.Type != commonaddress.TypeExtension {
			return false
		}
	}

	return true
}

// serviceAgentInterpretOwned returns the interpretation when it belongs to the own leg of the agent.
// A missing, deleted or unreadable row, a row without a call, a row of another customer and a row of a call that
// is not an own leg all return serviceerrors.ErrPermissionDenied.
func (h *serviceHandler) serviceAgentInterpretOwned(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.Interpret, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	tmp, err := h.interpretGet(ctx, interpretID)
	if err != nil {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if tmp.CustomerID != a.CustomerID || tmp.CallID == uuid.Nil {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if _, err := h.serviceAgentInterpretLegOwned(ctx, a, tmp.CallID); err != nil {
		return nil, err
	}

	return tmp, nil
}

// ServiceAgentInterpretCreate starts the interpretation of the own leg of the agent.
func (h *serviceHandler) ServiceAgentInterpretCreate(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID, opts interpret.Options) (*interpret.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "ServiceAgentInterpretCreate",
		"call_id": callID,
	})

	c, err := h.serviceAgentInterpretLegOwned(ctx, a, callID)
	if err != nil {
		log.Infof("The interpretation start is refused. err: %v", err)
		return nil, err
	}

	tmp, err := h.reqHandler.InterpretV1InterpretCreate(ctx, c.CustomerID, uuid.Nil, c.ID, opts)
	if err != nil {
		log.Errorf("Could not start the interpretation. err: %v", err)
		return nil, err
	}

	if errDirection := h.interpretVerifyDirection(ctx, opts.Direction, tmp); errDirection != nil {
		return nil, errDirection
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ServiceAgentInterpretGet returns the interpretation of the own leg of the agent.
func (h *serviceHandler) ServiceAgentInterpretGet(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.WebhookMessage, error) {
	tmp, err := h.serviceAgentInterpretOwned(ctx, a, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ServiceAgentInterpretList returns the interpretations of the own leg of the agent. The call id is required.
func (h *serviceHandler) ServiceAgentInterpretList(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID, size uint64, token string) ([]*interpret.WebhookMessage, error) {
	c, err := h.serviceAgentInterpretLegOwned(ctx, a, callID)
	if err != nil {
		return nil, err
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	filters := map[interpret.Field]any{
		interpret.FieldCustomerID: a.CustomerID,
		interpret.FieldCallID:     c.ID,
		interpret.FieldDeleted:    false,
	}

	tmps, err := h.reqHandler.InterpretV1InterpretList(ctx, token, size, filters)
	if err != nil {
		return nil, err
	}

	res := []*interpret.WebhookMessage{}
	for i := range tmps {
		res = append(res, tmps[i].ConvertWebhookMessage())
	}

	return res, nil
}

// ServiceAgentInterpretStop stops the interpretation of the own leg of the agent.
func (h *serviceHandler) ServiceAgentInterpretStop(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.WebhookMessage, error) {
	if _, err := h.serviceAgentInterpretOwned(ctx, a, interpretID); err != nil {
		return nil, err
	}

	tmp, err := h.reqHandler.InterpretV1InterpretStop(ctx, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ServiceAgentInterpretUtteranceList returns the utterances of an interpretation of the own leg of the agent.
func (h *serviceHandler) ServiceAgentInterpretUtteranceList(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID, size uint64, token string) ([]*utterance.WebhookMessage, error) {
	if _, err := h.serviceAgentInterpretOwned(ctx, a, interpretID); err != nil {
		return nil, err
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	tmps, err := h.reqHandler.InterpretV1UtteranceList(ctx, interpretID, token, size)
	if err != nil {
		return nil, err
	}

	res := []*utterance.WebhookMessage{}
	for i := range tmps {
		res = append(res, tmps[i].ConvertWebhookMessage())
	}

	return res, nil
}
