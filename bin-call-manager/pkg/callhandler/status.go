package callhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
)

// updateStatusRinging updates the call's status to ringing
func (h *callHandler) updateStatusRinging(ctx context.Context, cn *channel.Channel, c *call.Call) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "updateStatusRinging",
		"call_id":    c.ID,
		"old_status": c.Status,
		"new_status": call.StatusRinging,
	})

	// check status is updatable.
	// a late or repeated ringing is not an error: the call has moved on already.
	if !call.IsUpdatableStatus(c.Status, call.StatusRinging) {
		log.Infof("The status is not updatable.")
		return nil
	}

	// the status can have changed since it was read. the write is conditional.
	updated, err := h.db.CallSetStatusRingingIfDialing(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not update the call status. err: %v", err)
		return err
	}
	if !updated {
		log.Infof("The call has left the dialing status. Nothing to do.")
		return nil
	}

	cc, err := h.db.CallGetFromDB(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not get the updated call. err: %v", err)
		return err
	}
	// the event is the transition made here, even if an answer has followed it already.
	h.notifyHandler.PublishWebhookEvent(ctx, cc.CustomerID, call.EventTypeCallRinging, cc)

	if cc.Data[call.DataTypeEarlyExecution] == "true" {
		log.Debugf("The call has early execution. Executing the flow. early_execution: %s", cc.Data[call.DataTypeEarlyExecution])
		// the flow start writes the call and refreshes the cache, which can overlap the answer.
		defer h.db.CallSettleCache(ctx, cc.ID)
		return h.ActionNext(ctx, cc)
	}

	return nil
}

// updateStatusProgressing updates the call's status to progressing and does required actions.
func (h *callHandler) updateStatusProgressing(ctx context.Context, cn *channel.Channel, c *call.Call) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "updateStatusProgressing",
		"call_id":    c.ID,
		"old_status": c.Status,
		"new_status": call.StatusProgressing,
	})

	// check status is updatable
	if !call.IsUpdatableStatus(c.Status, call.StatusProgressing) {
		log.Infof("The status is not updatable.")
		return fmt.Errorf("status change is not possible. call: %s, old_status: %s, new_status: %s", c.ID, c.Status, call.StatusProgressing)
	}

	// the status can have changed since it was read. the write is conditional, so of several deliveries of one answer
	// only one does the actions below.
	updated, err := h.db.CallSetStatusProgressingIfUnanswered(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not update the call status. err: %v", err)
		return err
	}
	if !updated {
		log.Infof("The status is not updatable.")
		return fmt.Errorf("status change is not possible. call: %s, old_status: %s, new_status: %s", c.ID, c.Status, call.StatusProgressing)
	}

	res, err := h.db.CallGetFromDB(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not get the updated call. err: %v", err)
		return err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, call.EventTypeCallProgressing, res)

	if res.Direction == call.DirectionIncoming {
		// nothing to do with incoming call at here.
		return nil
	}

	// rtp_debug is set in call metadata at creation time (outgoing_call.go or providercallhandler).
	// No customer fetch needed — read directly from call metadata.
	if rtpDebug, _ := res.Metadata[call.MetadataKeyRTPDebug].(bool); rtpDebug {
		log.Debugf("RTP debug enabled from call metadata. call_id: %s", res.ID)
		h.rtpDebugStartRecording(ctx, res, cn)
	}

	// check the groupcall info and answer the groupcall
	if res.GroupcallID != uuid.Nil {
		log.Debugf("The call has groupcall id. Answering the groupcall. groupcall_id: %s", res.GroupcallID)
		if errAnswer := h.groupcallHandler.AnswerCall(ctx, res.GroupcallID, res.ID); errAnswer != nil {
			log.Errorf("Could not update the group dial answer call id. err: %v", errAnswer)
		}
	}

	// check the confbridge info and answer the confbridge
	if res.ConfbridgeID != uuid.Nil {
		log.Debugf("The call has confbridge id. Answering the confbridge. groupcall_id: %s", res.GroupcallID)
		if errAnswer := h.confbridgeHandler.Answer(ctx, res.ConfbridgeID); errAnswer != nil {
			log.Errorf("Could not answer the confbridge. err: %v", errAnswer)
		}
	}

	// a ringing transition cannot follow the progressing one, so tm_ringing tells whether the ringing processing has
	// started the flow of an early execution call. Without it (the answer came first, or without ringing) start it here.
	if c.Data[call.DataTypeEarlyExecution] == "true" && res.TMRinging != nil {
		log.Debugf("The call has early execution. Consider the flow execution is already on going. early_execution: %s", c.Data[call.DataTypeEarlyExecution])
		return nil
	}

	return h.ActionNext(ctx, res)
}
