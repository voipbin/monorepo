package servicehandler

import (
	"context"
	"slices"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// interpretStatusWritable is the call status in which an interpretation may be started or stopped.
func interpretStatusWritable(s cmcall.Status) bool {
	return s == cmcall.StatusProgressing
}

// interpretStatusReadable is the set of call statuses in which the interpretations of an own leg may be read. The
// ownership rules do not depend on the status, and the interpretations are kept after the call ends. An empty or unknown
// status is not readable (fail closed).
func interpretStatusReadable(s cmcall.Status) bool {
	switch s {
	case cmcall.StatusDialing, cmcall.StatusRinging, cmcall.StatusProgressing,
		cmcall.StatusTerminating, cmcall.StatusCanceling, cmcall.StatusHangup:
		return true
	default:
		return false
	}
}

// serviceAgentInterpretLegOwned returns the call when it is the own leg of the agent and the call is progressing. It is
// the check of the writes (start and stop). serviceerrors.ErrPermissionDenied is returned in every other case.
func (h *serviceHandler) serviceAgentInterpretLegOwned(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID) (*cmcall.Call, error) {
	return h.serviceAgentInterpretLeg(ctx, a, callID, interpretStatusWritable)
}

// serviceAgentInterpretLegReadable returns the call when it is the own leg of the agent in any known call status,
// including the statuses after the call ends. It is the check of the reads (list, get and utterances).
func (h *serviceHandler) serviceAgentInterpretLegReadable(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID) (*cmcall.Call, error) {
	return h.serviceAgentInterpretLeg(ctx, a, callID, interpretStatusReadable)
}

// serviceAgentInterpretLeg returns the call when it is the own leg of the agent and statusOK accepts its status, and
// serviceerrors.ErrPermissionDenied in every other case. The cases are not distinguished (a missing or
// deleted call, a read error, a leg of another agent or a customer leg, a call whose status is not accepted), so that
// the answer is no oracle of the existence or the state of a call.
//
// The owner of a call is trusted only when it comes from the platform path that connected the call to the agent:
//   - incoming: the source is an extension or an agent (a tel or sip source carries a caller id that the caller controls).
//   - outgoing: the call belongs to a groupcall that is owned by the agent, that is not deleted and that dials only agents
//     or extensions, or to the linear child of the groupcall of that agent. The owner of a call that was dialed to a tel or
//     sip destination otherwise is not trusted, because an agent can register any tel or sip address on its own profile.
//
// It is a separate function from serviceAgentCallOwned on purpose: the behavior for recordings does not change.
func (h *serviceHandler) serviceAgentInterpretLeg(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID, statusOK func(cmcall.Status) bool) (*cmcall.Call, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "serviceAgentInterpretLeg",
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

	if !statusOK(c.Status) {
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
// customer and to the agent, is not deleted and dials only agent or extension destinations. A groupcall which dials the
// addresses of the agent in order (a linear agent) also dials tel or sip addresses: it is accepted through its master
// groupcall, which dials the agent itself.
func (h *serviceHandler) serviceAgentInterpretGroupcallOwned(ctx context.Context, a *auth.AuthIdentity, c *cmcall.Call) bool {
	if c.GroupcallID == uuid.Nil {
		return false
	}

	gc := h.serviceAgentInterpretGroupcall(ctx, a, c.GroupcallID)
	if gc == nil || len(gc.Destinations) == 0 {
		return false
	}

	for _, d := range gc.Destinations {
		if d.Type != commonaddress.TypeAgent && d.Type != commonaddress.TypeExtension {
			return h.serviceAgentInterpretLinearChild(ctx, a, gc)
		}
	}

	return true
}

// serviceAgentInterpretGroupcall returns the groupcall when it belongs to the customer and to the agent and is not
// deleted, else nil. A deleted groupcall no longer proves the owner of its calls.
func (h *serviceHandler) serviceAgentInterpretGroupcall(ctx context.Context, a *auth.AuthIdentity, id uuid.UUID) *cmgroupcall.Groupcall {
	gc, err := h.reqHandler.CallV1GroupcallGet(ctx, id)
	if err != nil || gc == nil {
		return nil
	}

	if gc.TMDelete != nil || gc.CustomerID != a.CustomerID {
		return nil
	}

	if gc.OwnerType != commonidentity.OwnerTypeAgent || gc.OwnerID != a.AgentID() {
		return nil
	}

	return gc
}

// serviceAgentInterpretLinearChild returns true when the linear groupcall is a child of the groupcall which dials only
// this agent. Only the platform creates chained groupcalls, so its tel and sip addresses were dialed for the agent.
func (h *serviceHandler) serviceAgentInterpretLinearChild(ctx context.Context, a *auth.AuthIdentity, gc *cmgroupcall.Groupcall) bool {
	if gc.RingMethod != cmgroupcall.RingMethodLinear || gc.MasterGroupcallID == uuid.Nil {
		return false
	}

	master := h.serviceAgentInterpretGroupcall(ctx, a, gc.MasterGroupcallID)
	if master == nil || len(master.Destinations) != 1 {
		return false
	}

	d := master.Destinations[0]
	if d.Type != commonaddress.TypeAgent || d.Target != a.AgentID().String() {
		return false
	}

	return slices.Contains(master.GroupcallIDs, gc.ID)
}

// serviceAgentInterpretByID returns the interpretation when it belongs to the own leg of the agent, where legFn is the
// check of the leg (writable or readable). A missing, deleted or unreadable row, a row without a call, a row of another
// customer and a row of a call that is not an accepted own leg all return serviceerrors.ErrPermissionDenied.
func (h *serviceHandler) serviceAgentInterpretByID(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID, legFn func(context.Context, *auth.AuthIdentity, uuid.UUID) (*cmcall.Call, error)) (*interpret.Interpret, error) {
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

	if _, err := legFn(ctx, a, tmp.CallID); err != nil {
		return nil, err
	}

	return tmp, nil
}

// serviceAgentInterpretOwned returns the interpretation of a progressing own leg. It is the check of the stop.
func (h *serviceHandler) serviceAgentInterpretOwned(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.Interpret, error) {
	return h.serviceAgentInterpretByID(ctx, a, interpretID, h.serviceAgentInterpretLegOwned)
}

// serviceAgentInterpretReadable returns the interpretation of an own leg in any known call status, including the
// statuses after the call ends. It is the check of the get and the utterance list.
func (h *serviceHandler) serviceAgentInterpretReadable(ctx context.Context, a *auth.AuthIdentity, interpretID uuid.UUID) (*interpret.Interpret, error) {
	return h.serviceAgentInterpretByID(ctx, a, interpretID, h.serviceAgentInterpretLegReadable)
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
	tmp, err := h.serviceAgentInterpretReadable(ctx, a, interpretID)
	if err != nil {
		return nil, err
	}

	return tmp.ConvertWebhookMessage(), nil
}

// ServiceAgentInterpretList returns the interpretations of the own leg of the agent. The call id is required.
func (h *serviceHandler) ServiceAgentInterpretList(ctx context.Context, a *auth.AuthIdentity, callID uuid.UUID, size uint64, token string) ([]*interpret.WebhookMessage, error) {
	c, err := h.serviceAgentInterpretLegReadable(ctx, a, callID)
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
	if _, err := h.serviceAgentInterpretReadable(ctx, a, interpretID); err != nil {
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
