package groupcallhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// maxMasterDepth bounds the walk over the master groupcalls of a chained groupcall.
const maxMasterDepth = 10

// HangupOthers handles the master's request to hang up everything which did not answer the groupcall.
// A groupcall without an answer is hung up as a whole, so that it does not dial anything more.
func (h *groupcallHandler) HangupOthers(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "HangupOthers",
		"groupcall_id": id,
	})

	gc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the groupcall. err: %v", err)
		return nil, errors.Wrap(err, "could not get the groupcall")
	}

	if gc.Status == groupcall.StatusHangup {
		return gc, nil
	}

	if !isAnswered(gc) {
		return h.Hangingup(ctx, id)
	}

	if errHangup := h.HangingupOthers(ctx, gc); errHangup != nil {
		log.Errorf("Could not hang up the other calls. err: %v", errHangup)
		return nil, errors.Wrap(errHangup, "could not hang up the other calls")
	}

	return gc, nil
}

// isAnswered returns true if the groupcall was answered by a call or by a chained groupcall.
func isAnswered(gc *groupcall.Groupcall) bool {
	return gc.AnswerCallID != uuid.Nil || gc.AnswerGroupcallID != uuid.Nil
}

// HangingupOthers hangs up the call except answered call.
func (h *groupcallHandler) HangingupOthers(ctx context.Context, gc *groupcall.Groupcall) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "HangingupOthers",
		"groupcall": gc,
	})

	// check the chained groupcalls. only the one which answered keeps its answered call. every other one is
	// hung up as a whole, so a late chained groupcall cannot keep a call it thinks has won.
	for _, groupcallID := range gc.GroupcallIDs {
		go func(id uuid.UUID) {
			if id == gc.AnswerGroupcallID {
				log.Debugf("Sending groupcall hangup others. groupcall_id: %s", id)
				if errHangup := h.reqHandler.CallV1GroupcallHangupOthers(ctx, id); errHangup != nil {
					log.Errorf("Could not send the groupcall hangup others. groupcall_id: %s, err: %v", id, errHangup)
				}
				return
			}

			log.Debugf("Hanging up the unanswered groupcall. groupcall_id: %s", id)
			if _, errHangup := h.reqHandler.CallV1GroupcallHangup(ctx, id); errHangup != nil {
				log.Errorf("Could not hang up the groupcall. groupcall_id: %s, err: %v", id, errHangup)
			}
		}(groupcallID)
	}

	// check the chained calls
	for _, callID := range gc.CallIDs {
		if callID == gc.AnswerCallID {
			continue
		}

		log.Debugf("Hanging up the groupcall calls. call_id: %s", callID)
		go func(id uuid.UUID) {
			_, _ = h.reqHandler.CallV1CallHangup(ctx, id)
		}(callID)
	}

	return nil
}

// Hangingup hangs up the groupcalls.
func (h *groupcallHandler) Hangingup(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "Hangingup",
		"groupcall_id": id,
	})

	res, err := h.UpdateStatus(ctx, id, groupcall.StatusHangingup)
	if errors.Is(err, dbhandler.ErrGroupcallNotUpdated) {
		// hung up already. keep the status, and still hang up whatever is left.
		res, err = h.Get(ctx, id)
	}
	if err != nil {
		log.Errorf("Could not update the groupcall status to hangingup. err: %v", err)
		return nil, errors.Wrap(err, "could not update the groupcall status to hangingup.")
	}

	// a ring which only pushed has no leg whose hangup would end the groupcall.
	if h.ringEnd(ctx, id) && res.CallCount <= 0 && res.GroupcallCount <= 0 && res.Status != groupcall.StatusHangup {
		return h.Hangup(ctx, id)
	}

	// hanging up the groupcalls
	for _, groupcallID := range res.GroupcallIDs {
		log.Debugf("Hanging up the groupcalls. groupcall_id: %s", groupcallID)
		go func(id uuid.UUID) {
			_, _ = h.reqHandler.CallV1GroupcallHangup(ctx, id)
		}(groupcallID)
	}

	// hanging up the calls
	for _, callID := range res.CallIDs {
		log.Debugf("Hanging up the groupcall calls. call_id: %s", callID)
		go func(id uuid.UUID) {
			_, _ = h.reqHandler.CallV1CallHangup(ctx, id)
		}(callID)
	}

	return res, nil
}

// Hangup hangs up the groupcalls.
func (h *groupcallHandler) Hangup(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "Hangup",
		"groupcall_id": id,
	})

	res, err := h.UpdateStatus(ctx, id, groupcall.StatusHangup)
	if errors.Is(err, dbhandler.ErrGroupcallNotUpdated) {
		// somebody else hung it up, and published the event and told the master.
		return h.Get(ctx, id)
	}
	if err != nil {
		log.Errorf("Could not update the groupcall status. err: %v", err)
		return nil, errors.Wrap(err, "could not hangup the groupcall")
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, groupcall.EventTypeGroupcallHangup, res)
	h.ringEnd(ctx, res.ID)

	if h.connectHandler != nil && res.MasterCallID != uuid.Nil {
		h.connectHandler.LegEnded(ctx, res.FlowID)
	}

	if res.MasterGroupcallID != uuid.Nil {
		log.Debugf("Groupcall has master groupcall id. master_groupcall_id: %s", res.MasterGroupcallID)
		go func(id uuid.UUID) {
			if errGroupcall := h.reqHandler.CallV1GroupcallHangupGroupcall(ctx, id); errGroupcall != nil {
				log.Errorf("Could not hangup the related groupcall id from the master_groupcall_id. master_groupcall_id: %s, err: %v", id, errGroupcall)
			}
		}(res.MasterGroupcallID)
	}

	return res, nil
}

// HangupGroupcall handles groupcall's hangup.
func (h *groupcallHandler) HangupGroupcall(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "HangupGroupcall",
		"groupcall_id": id,
	})

	// decrease the groupcall count
	gc, err := h.DecreaseGroupcallCount(ctx, id)
	if err != nil {
		log.Errorf("Could not decrease the groupcall count. err: %v", err)
		return nil, errors.Wrap(err, "could not decrease the call count")
	}

	return h.hangupCommon(ctx, gc)
}

// HangupCall handles call's hangup.
func (h *groupcallHandler) HangupCall(ctx context.Context, id uuid.UUID) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "HangupCall",
		"groupcall_id": id,
	})

	// decrease the call count
	gc, err := h.DecreaseCallCount(ctx, id)
	if err != nil {
		log.Errorf("Could not decrease the call count. err: %v", err)
		return nil, errors.Wrap(err, "could not decrease the call count")
	}

	return h.hangupCommon(ctx, gc)
}

// hangupCommon handles common hangup process
func (h *groupcallHandler) hangupCommon(ctx context.Context, gc *groupcall.Groupcall) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "hangupCommon",
		"groupcall": gc,
	})

	if gc.GroupcallCount > 0 || gc.CallCount > 0 {
		// groupcall still have ongoing outgoing call. nothing to do here
		return gc, nil
	}

	if isAnswered(gc) {
		// already answered call. nothing to do here
		return h.Hangup(ctx, gc.ID)
	}

	if gc.Status == groupcall.StatusHangingup {
		log.Debugf("The groupcall status is hanging up and all of the outgoing call has hungup. Hangup the groupcall. groupcall_id: %s", gc.ID)
		return h.Hangup(ctx, gc.ID)
	}

	if h.ringHolds(ctx, gc) {
		// the devices of the agent are ringing by push.
		return gc, nil
	}

	var res *groupcall.Groupcall
	var err error
	switch gc.RingMethod {
	case groupcall.RingMethodRingAll:
		log.Debugf("Groupcall ring method is ring all. And every calls were hungup already. groupcall_id: %s", gc.ID)
		res, err = h.Hangup(ctx, gc.ID)

	case groupcall.RingMethodLinear:
		log.Debugf("Groupcall ring method is linear. groupcall_id: %s", gc.ID)
		res, err = h.hangupRingMethodLinear(ctx, gc)

	default:
		log.Errorf("Unsupported ring method. ring_method: %s", gc.RingMethod)
		res = nil
		err = fmt.Errorf("unsupported ring method")
	}

	if err != nil {
		log.Errorf("Could not handle the call hangup event. err: %v", err)
		return nil, errors.Wrap(err, "could not handle the call hangup event")
	}

	return res, nil
}

// hangupRingMethodLinear handels call hangup for groupcall ring method linear.
// the linear ring method type groupcall needs to make a next call if the groupcall dialing is over.
// this func checks the groupcall's condition and makes a next dialing if it has dialable destination.
func (h *groupcallHandler) hangupRingMethodLinear(ctx context.Context, gc *groupcall.Groupcall) (*groupcall.Groupcall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "hangupRingMethodLinear",
		"groupcall": gc,
	})

	// get master call info and check the status
	if gc.MasterCallID != uuid.Nil {
		c, err := h.reqHandler.CallV1CallGet(ctx, gc.MasterCallID)
		if err != nil {
			log.Errorf("Could not get master call info. Hangup the groupcall. err: %v", err)
			return h.Hangup(ctx, gc.ID)
		}
		log = log.WithField("master_call", c)
		log.Debugf("Found master call info. master_call_id: %s", c.ID)

		if c.Status == call.StatusHangup || c.Status == call.StatusCanceling || c.Status == call.StatusTerminating {
			log.Infof("The master call status is hangup or being hangingup. No need to make a next dialing. Hangup the groupcall. master_call_id: %s, master_call_status: %s", c.ID, c.Status)
			return h.Hangup(ctx, gc.ID)
		}
	}

	if h.isMasterGroupcallDone(ctx, gc) {
		return h.Hangup(ctx, gc.ID)
	}

	// dial the next destination. a destination which can not be resolved is skipped.
	cur := *gc
	for {
		if cur.DialIndex >= len(cur.Destinations)-1 {
			log.Infof("Already dialed to the all of destinations. No more dialable destination left. dial_index: %d", cur.DialIndex)
			return h.Hangup(ctx, cur.ID)
		}

		// another destination of the same connect may have answered: its caller is taken, so nothing else has to ring.
		if cur.MasterCallID != uuid.Nil && h.connectHandler != nil && h.connectHandler.Answered(ctx, cur.FlowID) {
			log.Infof("The connect is answered already. No need to make a next dialing. Hangup the groupcall.")
			return h.Hangup(ctx, cur.ID)
		}

		res, err := h.dialNextDestination(ctx, &cur)
		switch {
		case err == nil:
			return res, nil

		case errors.Is(err, errDestinationUnresolved):
			log.Infof("Could not resolve the next destination. Skipping. dial_index: %d, err: %v", cur.DialIndex+1, err)
			cur.DialIndex++

		default:
			// the dialing was refused because the groupcall is answered or ending, or it could not be recorded.
			// nothing will drive the groupcall anymore.
			log.Errorf("Could not dial to the next destination. Hangup the groupcall. err: %v", err)
			return h.Hangup(ctx, cur.ID)
		}
	}
}

// isMasterGroupcallDone returns true if any master of the groupcall is answered or ending, or can not be read.
func (h *groupcallHandler) isMasterGroupcallDone(ctx context.Context, gc *groupcall.Groupcall) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "isMasterGroupcallDone",
		"groupcall_id": gc.ID,
	})

	masterID := gc.MasterGroupcallID
	for depth := 0; depth < maxMasterDepth && masterID != uuid.Nil; depth++ {
		tmp, err := h.Get(ctx, masterID)
		if err != nil {
			log.Errorf("Could not get master groupcall info. master_groupcall_id: %s, err: %v", masterID, err)
			return true
		}

		if tmp.Status == groupcall.StatusHangingup || tmp.Status == groupcall.StatusHangup || isAnswered(tmp) {
			log.Infof("The master groupcall is answered or ending. No need to make a next dialing. master_groupcall_id: %s, master_groupcall_status: %s", tmp.ID, tmp.Status)
			return true
		}
		masterID = tmp.MasterGroupcallID
	}

	return false
}
