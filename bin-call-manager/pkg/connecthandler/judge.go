package connecthandler

import (
	"context"
	"slices"

	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/connectwait"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// listSize limits the legs of one flow which are read for a judgement.
const listSize = 100

func (h *connectHandler) Judge(ctx context.Context, flowID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "Judge",
		"flow_id": flowID,
	})

	w, err := h.cache.ConnectWaitGet(ctx, flowID)
	if err != nil {
		return errors.Wrap(err, "could not get the record of the connect")
	}
	if w == nil {
		return nil
	}

	legs, ended, err := h.getLegs(ctx, w)
	if err != nil || !ended {
		return err
	}

	// the push session is read after the legs: its winner and its end are written before its legs are hung up.
	sessionID, open, err := h.checkPushRing(ctx, w)
	if err != nil || open {
		return err
	}

	master, err := h.db.CallGetFromDB(ctx, w.MasterCallID)
	if err != nil {
		return errors.Wrap(err, "could not get the master call")
	}
	if !isWaiting(master, w) {
		return nil
	}

	ok, err := h.isConfbridgeAlone(ctx, w, legs)
	if err != nil || !ok {
		return err
	}

	pending, err := h.isTransferPending(ctx, w, master)
	if err != nil || pending {
		return err
	}

	log.Infof("Nothing can answer the caller anymore. Releasing it. master_call_id: %s, confbridge_id: %s", w.MasterCallID, w.ConfbridgeID)

	// the caller of a direct call is ended first: once the confbridge is terminated, the caller moves to the end of its
	// flow and ends with a normal clearing.
	if master.Data[call.DataTypeConnectFailureResponse] == "true" {
		cause, errCause := h.getResponseCause(ctx, legs)
		if errCause != nil {
			return errCause
		}
		if h.hangup == nil {
			return errors.New("the hangup function is not set")
		}
		if errHangup := h.hangup(ctx, master.ID, cause); errHangup != nil {
			return errors.Wrap(errHangup, "could not hang up the caller")
		}
	}

	if _, errTerm := h.confbridgeHandler.Terminating(ctx, w.ConfbridgeID); errTerm != nil {
		return errors.Wrap(errTerm, "could not terminate the confbridge")
	}

	// closing the session terminates the confbridge, so it comes last.
	if sessionID != uuid.Nil {
		if errClose := h.pushRingHandler.Close(ctx, sessionID); errClose != nil {
			return errors.Wrap(errClose, "could not close the push ring session")
		}
	}

	return nil
}

func (h *connectHandler) Answered(ctx context.Context, flowID uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":    "Answered",
		"flow_id": flowID,
	})

	w, err := h.cache.ConnectWaitGet(ctx, flowID)
	if err != nil {
		log.Errorf("Could not get the record of the connect. err: %v", err)
		return false
	}
	if w == nil {
		return false
	}

	calls, groupcalls, err := h.listLegs(ctx, w)
	if err != nil {
		log.Errorf("Could not get the legs of the connect. err: %v", err)
		return false
	}

	for _, c := range calls {
		if c.TMProgressing != nil {
			return true
		}
	}
	for _, gc := range groupcalls {
		if gc.AnswerCallID != uuid.Nil || gc.AnswerGroupcallID != uuid.Nil {
			return true
		}
	}

	return false
}

// listLegs returns the calls and groupcalls of the flow of the connect.
func (h *connectHandler) listLegs(ctx context.Context, w *connectwait.Wait) ([]*call.Call, []*groupcall.Groupcall, error) {
	// the customer narrows both lists to an index: the groupcall table has none for the flow.
	calls, err := h.db.CallList(ctx, listSize, "", map[call.Field]any{
		call.FieldCustomerID: w.CustomerID,
		call.FieldFlowID:     w.FlowID,
		call.FieldDeleted:    false,
	})
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not get the calls of the flow")
	}

	groupcalls, err := h.db.GroupcallList(ctx, listSize, "", map[groupcall.Field]any{
		groupcall.FieldCustomerID: w.CustomerID,
		groupcall.FieldFlowID:     w.FlowID,
		groupcall.FieldDeleted:    false,
	})
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not get the groupcalls of the flow")
	}

	return calls, groupcalls, nil
}

// getLegs returns the calls of the flow. ended is true when every recorded leg has ended and nothing answered.
func (h *connectHandler) getLegs(ctx context.Context, w *connectwait.Wait) ([]*call.Call, bool, error) {
	calls, groupcalls, err := h.listLegs(ctx, w)
	if err != nil {
		return nil, false, err
	}

	endedCalls := map[uuid.UUID]bool{}
	for _, c := range calls {
		// a leg which rings keeps the caller even when its groupcall does not count it anymore.
		if c.TMProgressing != nil || c.Status == call.StatusRinging {
			return nil, false, nil
		}
		endedCalls[c.ID] = c.Status == call.StatusHangup
	}

	endedGroupcalls := map[uuid.UUID]bool{}
	for _, gc := range groupcalls {
		if gc.AnswerCallID != uuid.Nil || gc.AnswerGroupcallID != uuid.Nil {
			return nil, false, nil
		}
		endedGroupcalls[gc.ID] = gc.Status == groupcall.StatusHangup
	}

	for _, id := range w.CallIDs {
		if !endedCalls[id] {
			return nil, false, nil
		}
	}
	for _, id := range w.GroupcallIDs {
		if !endedGroupcalls[id] {
			return nil, false, nil
		}
	}

	return calls, true, nil
}

// checkPushRing reports whether the push ring session of the connect can still answer. It returns the id of the session
// which has to be closed with the connect.
func (h *connectHandler) checkPushRing(ctx context.Context, w *connectwait.Wait) (uuid.UUID, bool, error) {
	if h.pushRingHandler == nil {
		return uuid.Nil, false, nil
	}

	_, sessionID, err := h.cache.PushRingSessionIDsGet(ctx, w.MasterCallID, w.FlowID)
	if err != nil {
		return uuid.Nil, false, errors.Wrap(err, "could not look up the push ring session")
	}
	if sessionID == uuid.Nil {
		return uuid.Nil, false, nil
	}

	s, err := h.cache.PushRingSessionGet(ctx, sessionID)
	if errors.Is(err, pushring.ErrSessionNotFound) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, errors.Wrap(err, "could not get the push ring session")
	}

	if s.State != pushring.StatePushFailed || s.Winner != "" {
		return uuid.Nil, true, nil
	}

	return s.ID, false, nil
}

// isWaiting reports whether the caller is still waiting for this connect.
func isWaiting(master *call.Call, w *connectwait.Wait) bool {
	switch master.Status {
	case call.StatusDialing, call.StatusRinging, call.StatusProgressing:
	default:
		return false
	}

	// before the join action is reached, the caller is still at the action it had when the legs were created.
	return master.Action.ID == w.MasterActionID || joinedConfbridgeID(master.Action) == w.ConfbridgeID
}

// isConfbridgeAlone reports whether the confbridge holds nobody else than the caller and the legs of the connect.
func (h *connectHandler) isConfbridgeAlone(ctx context.Context, w *connectwait.Wait, legs []*call.Call) (bool, error) {
	cb, err := h.db.ConfbridgeGetFromDB(ctx, w.ConfbridgeID)
	if err != nil {
		return false, errors.Wrap(err, "could not get the confbridge")
	}

	switch {
	case cb.ReferenceType != confbridge.ReferenceTypeCall:
		return false, nil
	case cb.Status == confbridge.StatusTerminating || cb.Status == confbridge.StatusTerminated || cb.TMDelete != nil:
		return false, nil
	case slices.Contains(cb.Flags, confbridge.FlagNoAutoLeave): // blind transfer
		return false, nil
	}

	for _, callID := range cb.ChannelCallIDs {
		if callID == w.MasterCallID {
			continue
		}
		if !slices.ContainsFunc(legs, func(c *call.Call) bool { return c.ID == callID }) {
			return false, nil
		}
	}

	return true, nil
}

// isTransferPending reports whether an attended transfer is still ringing someone into the confbridge of the connect.
func (h *connectHandler) isTransferPending(ctx context.Context, w *connectwait.Wait, master *call.Call) (bool, error) {
	// the transfer creates its groupcall with the source and the master call id of the transferer.
	groupcalls, err := h.db.GroupcallList(ctx, listSize, "", map[groupcall.Field]any{
		groupcall.FieldCustomerID:   master.CustomerID,
		groupcall.FieldMasterCallID: master.MasterCallID,
		groupcall.FieldStatus:       groupcall.StatusProgressing,
		groupcall.FieldDeleted:      false,
	})
	if err != nil {
		return false, errors.Wrap(err, "could not get the groupcalls of the caller")
	}

	for _, gc := range groupcalls {
		if gc.FlowID == w.FlowID || gc.Source == nil || gc.Source.Target != master.Source.Target {
			continue
		}

		f, errFlow := h.reqHandler.FlowV1FlowGet(ctx, gc.FlowID)
		if errFlow != nil {
			return false, errors.Wrap(errFlow, "could not get the flow of a groupcall")
		}
		if f.Type != fmflow.TypeTransfer {
			continue
		}

		for _, a := range f.Actions {
			if joinedConfbridgeID(a) == w.ConfbridgeID {
				return true, nil
			}
		}
	}

	return false, nil
}

// getResponseCause returns the channel cause which ends the caller of a direct call. A busy leg gives 486, else a
// declined leg gives 603, else 480.
func (h *connectHandler) getResponseCause(ctx context.Context, legs []*call.Call) (ari.ChannelCause, error) {
	declined := false
	for _, c := range legs {
		cn, err := h.channelHandler.Get(ctx, c.ChannelID)
		if errors.Is(err, dbhandler.ErrNotFound) {
			continue
		}
		if err != nil {
			return ari.ChannelCauseUnknown, errors.Wrap(err, "could not get the channel of a leg")
		}

		switch cn.HangupCause {
		case ari.ChannelCauseUserBusy:
			return ari.ChannelCauseUserBusy, nil
		case ari.ChannelCauseCallRejected:
			declined = true
		}
	}

	if declined {
		// asterisk has no response of its own for this cause and answers 603.
		return ari.ChannelCauseNormalClearing, nil
	}

	return ari.ChannelCauseNoAnswer, nil
}
