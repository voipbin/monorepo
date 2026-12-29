package callhandler

import (
	"context"
	"errors"
	"strconv"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commonidentity "monorepo/bin-common-handler/models/identity"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	rmroute "monorepo/bin-route-manager/models/route"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// startIncomingGroupRing handles the call of the app which accepts the push of a groupcall ring. The call becomes a
// call of the groupcall like a dialed SIP leg: the same direction, addresses, owner and flow, chained to the master
// call. It wins the groupcall before its channel is answered, and the answer of the channel then runs the flow.
//
// Every failure closes the claim of the ring, so the groupcall is evaluated again by the hangup of the leg or by the
// removal of the leg from its count.
func (h *callHandler) startIncomingGroupRing(ctx context.Context, cn *channel.Channel, claim *pushring.TicketClaim) error {
	r := claim.Group
	id := claim.CallID
	log := logrus.WithFields(logrus.Fields{
		"func":         "startIncomingGroupRing",
		"channel_id":   cn.ID,
		"ring_id":      r.ID,
		"groupcall_id": r.GroupcallID,
		"call_id":      id,
	})

	reject := func(cause ari.ChannelCause) error {
		_, _ = h.channelHandler.HangingUp(ctx, cn.ID, cause)
		return nil
	}

	// the checks a dialed leg passes.
	cu, err := h.reqHandler.CustomerV1CustomerGet(ctx, r.CustomerID)
	if err == nil {
		err = h.validateOutgoingCallPermission(ctx, cu, r.Destination)
	}
	if err == nil {
		var valid bool
		valid, err = h.checkCustomerBalance(ctx, id, r.CustomerID, call.DirectionOutgoing, r.Source, r.Destination)
		if err == nil && !valid {
			err = errInsufficientBalance()
		}
	}
	if err != nil {
		log.Infof("The customer may not take the call. err: %v", err)
		h.groupRingAbort(ctx, r)
		h.pushRingGroupEnded(ctx, r)
		return reject(ari.ChannelCauseCallRejected)
	}

	gc, err := h.groupcallHandler.PushRingAddCall(ctx, r.GroupcallID, id)
	if err != nil {
		log.Infof("The groupcall does not take the call. err: %v", err)
		h.groupRingAbort(ctx, r)
		h.pushRingGroupEnded(ctx, r)
		return reject(ari.ChannelCauseNoRouteDestination)
	}

	// until the call exists a failure removes the leg from the count here. Only the request which closes the ring does,
	// so it is removed once.
	removeLeg := func() {
		if !h.pushRingHandler.GroupFinish(ctx, r, false) {
			return
		}
		if _, errHangup := h.groupcallHandler.HangupCall(ctx, r.GroupcallID); errHangup != nil {
			log.Errorf("Could not remove the leg from the groupcall. err: %v", errHangup)
		}
	}

	callBridgeID, err := h.addCallBridge(ctx, cn, id, h.utilHandler.UUIDCreate().String())
	if err != nil {
		log.Errorf("Could not add the channel to the join bridge. err: %v", err)
		removeLeg()
		return reject(ari.ChannelCauseNetworkOutOfOrder)
	}

	af, err := h.reqHandler.FlowV1ActiveflowCreate(ctx, uuid.Nil, r.CustomerID, gc.FlowID, fmactiveflow.ReferenceTypeCall, id, uuid.Nil, r.Variables, "", fmactiveflow.WebhookMethodNone)
	if err != nil {
		log.Errorf("Could not create an activeflow. err: %v", err)
		_ = h.bridgeHandler.Destroy(ctx, callBridgeID)
		removeLeg()
		return reject(ari.ChannelCauseNetworkOutOfOrder)
	}

	metadata := map[string]any{
		call.MetadataKeyPushRingSessionID: r.ID.String(),
	}
	if cu.Metadata.RTPDebug {
		metadata[call.MetadataKeyRTPDebug] = true
	}
	data := map[call.DataType]string{
		call.DataTypeEarlyExecution:            strconv.FormatBool(false),
		call.DataTypeExecuteNextMasterOnHangup: strconv.FormatBool(false),
		call.DataTypeAnonymous:                 strconv.FormatBool(r.Anonymous == string(call.AnonymousOptionYes)),
	}

	source := r.Source
	destination := r.Destination
	c, err := h.Create(
		ctx,

		id,
		r.CustomerID,
		commonidentity.OwnerTypeAgent,
		r.AgentID,

		cn.ID,
		callBridgeID,

		gc.FlowID,
		af.ID,
		uuid.Nil,
		call.TypeFlow,
		gc.ID,

		&source,
		&destination,
		call.StatusRinging,
		data,

		af.CurrentAction,
		call.DirectionOutgoing,

		uuid.Nil,
		[]rmroute.Route{},

		metadata,
	)
	if err != nil {
		log.Errorf("Could not create the call. err: %v", err)
		_ = h.bridgeHandler.Destroy(ctx, callBridgeID)
		// the row may exist although the creation failed. Then the destroy of the channel removes the leg, and removing
		// it here as well would count it twice.
		if _, errGet := h.db.CallGet(ctx, id); errors.Is(errGet, dbhandler.ErrNotFound) {
			removeLeg()
		} else {
			h.groupRingAbort(ctx, r)
		}
		return reject(ari.ChannelCauseNetworkOutOfOrder)
	}

	// from here the call exists: hanging it up removes it from the groupcall.
	abort := func(reason call.HangupReason) error {
		h.groupRingAbort(ctx, r)
		if _, errHangup := h.HangingUp(ctx, c.ID, reason); errHangup != nil {
			log.Errorf("Could not hang up the call. err: %v", errHangup)
		}
		return nil
	}

	if errVariables := h.setVariablesCall(ctx, c); errVariables != nil {
		log.Errorf("Could not set variables. err: %v", errVariables)
		return abort(call.HangupReasonNormal)
	}

	if gc.MasterCallID != uuid.Nil {
		if _, errChained := h.ChainedCallIDAdd(ctx, gc.MasterCallID, c.ID); errChained != nil {
			log.Errorf("Could not add the chained call id. err: %v", errChained)
		}
		master, errMaster := h.Get(ctx, gc.MasterCallID)
		if errMaster == nil && (master.Status == call.StatusHangup || master.Status == call.StatusCanceling || master.Status == call.StatusTerminating) {
			log.Infof("The master call is ending.")
			return abort(call.HangupReasonNormal)
		}
	}

	// a stop of the groupcall which came before the call existed has not reached it.
	cur, err := h.groupcallHandler.Get(ctx, gc.ID)
	if err != nil || cur.Status != groupcall.StatusProgressing {
		log.Infof("The groupcall is ending. err: %v", err)
		return abort(call.HangupReasonNormal)
	}

	// an app which went away must not win the groupcall. Its channel may even have ended before the call existed, in
	// which case nothing else would end the call: hanging up a call of an ended channel ends it here.
	if tmp, errChannel := h.channelHandler.Get(ctx, cn.ID); errChannel == nil && tmp.TMEnd != nil {
		log.Infof("The channel of the app has ended.")
		return abort(call.HangupReasonNormal)
	}

	// the winner is decided before the channel is answered. The result of the request is not the decision.
	if errAnswer := h.groupcallHandler.AnswerCall(ctx, gc.ID, c.ID); errAnswer != nil {
		log.Debugf("The groupcall answer returned an error. err: %v", errAnswer)
	}
	cur, err = h.groupcallHandler.Get(ctx, gc.ID)
	if err != nil || cur.AnswerCallID != c.ID {
		log.Infof("Another answer won the groupcall. err: %v", err)
		return abort(call.HangupReasonNormal)
	}

	h.pushRingHandler.GroupFinish(ctx, r, true)

	if errAnswer := h.channelHandler.Answer(ctx, cn.ID); errAnswer != nil {
		log.Errorf("Could not answer the channel. err: %v", errAnswer)
		return abort(call.HangupReasonNormal)
	}

	return nil
}

// groupRingAbort closes the claim of an accept which did not make it.
func (h *callHandler) groupRingAbort(ctx context.Context, r *pushring.GroupRing) {
	h.pushRingHandler.GroupFinish(ctx, r, false)
}

// pushRingGroupEnded evaluates the groupcall of a ring which was closed before the app became a leg of it.
func (h *callHandler) pushRingGroupEnded(ctx context.Context, r *pushring.GroupRing) {
	h.groupcallHandler.PushRingEnded(ctx, r, false)
}
