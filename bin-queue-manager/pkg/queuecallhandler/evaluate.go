package queuecallhandler

import (
	"context"
	stderrors "errors"
	"strconv"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"

	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queuecall"
)

const (
	// connectGiveUp bounds how long the caller may take to join after the agent did. It is shorter than the
	// time call-manager keeps the agent in the confbridge alone.
	connectGiveUp = 20 * time.Second

	// masterGroupcallDepth bounds the walk along the master groupcalls of a call.
	masterGroupcallDepth = 10
)

// evaluate reads the real state of a connecting queuecall and moves it on. The events only trigger it, so a
// lost or an early event does no harm.
//
// It returns false if the queuecall has no assignment this method can judge (not connecting, or assigned
// before the attempt records existed), so the caller applies the event rules.
func (h *queuecallHandler) evaluate(ctx context.Context, id uuid.UUID, callerEntered bool) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "evaluate",
		"queuecall_id": id,
	})

	qc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the queuecall. err: %v", err)
		return false
	}
	if qc.Status != queuecall.StatusConnecting {
		return false
	}

	at := h.attemptGet(ctx, qc.ID)
	if at == nil {
		return false
	}

	// remember that the caller was seen in the confbridge, even if the rest fails.
	if callerEntered {
		h.storeSet(ctx, keyEntered(qc.ID), "1", storeTTL)
	}

	gc, err := h.reqHandler.CallV1GroupcallGet(ctx, qc.GroupcallID)
	if err != nil && !isNotFound(err) {
		log.Errorf("Could not get the agent groupcall. err: %v", err)
		return true
	}
	if err != nil {
		gc = nil
	} else if gc.FlowID != at.FlowID {
		// the record belongs to another dial.
		return false
	}
	gcEnded := gc == nil || gc.Status == cmgroupcall.StatusHangup

	cb, err := h.reqHandler.CallV1ConfbridgeGet(ctx, qc.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not get the confbridge. err: %v", err)
		return true
	}

	agentIn, callerIn := h.presence(ctx, qc, at, cb)
	if callerIn {
		h.storeSet(ctx, keyEntered(qc.ID), "1", storeTTL)
	}
	entered := callerIn || h.storeGet(ctx, keyEntered(qc.ID)) != ""
	forwardedAt := h.storeGet(ctx, keyForwarded(qc.ID, qc.GroupcallID))

	switch {
	case cb.Status != cmconfbridge.StatusProgressing || cb.TMDelete != nil:
		// the confbridge ends only when one of two participants leaves: if the caller was in it, they talked.
		if entered {
			h.serviceAndDone(ctx, qc)
			return true
		}
		h.endLogged(ctx, qc, "the confbridge ended before the caller joined")

	case callerIn && agentIn:
		if _, errService := h.UpdateStatusService(ctx, qc); errService != nil {
			log.Errorf("Could not update the queuecall status to service. err: %v", errService)
		}

	case callerIn && gcEnded:
		h.endLogged(ctx, qc, "the agent left")

	case agentIn && !callerIn:
		h.moveCaller(ctx, qc, forwardedAt)

	case gcEnded && forwardedAt != "":
		h.endLogged(ctx, qc, "the agent left after the caller was asked to move")

	case gcEnded:
		// no answer, rejected, unreachable, or the agent left before the caller was asked to move.
		if _, errRollback := h.rollback(ctx, qc, gc == nil || gc.AnswerCallID == uuid.Nil, false); errRollback != nil {
			log.Errorf("Could not roll back the queuecall. err: %v", errRollback)
		}
	}

	return true
}

// presence returns whether the assigned agent and the caller are in the confbridge. Any other call which
// joined the confbridge is hung up.
func (h *queuecallHandler) presence(ctx context.Context, qc *queuecall.Queuecall, at *attempt, cb *cmconfbridge.Confbridge) (bool, bool) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "presence",
		"queuecall_id": qc.ID,
	})

	agentIn := false
	callerIn := false
	for _, callID := range cb.ChannelCallIDs {
		if callID == qc.ReferenceID {
			callerIn = true
			continue
		}

		c, err := h.reqHandler.CallV1CallGet(ctx, callID)
		if err != nil {
			log.Errorf("Could not get the call. call_id: %s, err: %v", callID, err)
			continue
		}

		isAgent, err := h.isAssignedAgentCall(ctx, qc, at, c)
		if err != nil {
			log.Errorf("Could not check the call. call_id: %s, err: %v", callID, err)
			continue
		}
		if isAgent {
			agentIn = true
			continue
		}

		log.Infof("Hanging up a call which is not the assigned agent. call_id: %s", callID)
		if _, errHangup := h.reqHandler.CallV1CallHangup(ctx, callID); errHangup != nil {
			log.Errorf("Could not hang up the call. call_id: %s, err: %v", callID, errHangup)
		}
	}

	return agentIn, callerIn
}

// isAssignedAgentCall returns true if the call is a leg of the assigned agent's dial. A push answered leg
// runs its own flow, so its groupcall and the master groupcalls are checked as well.
func (h *queuecallHandler) isAssignedAgentCall(ctx context.Context, qc *queuecall.Queuecall, at *attempt, c *cmcall.Call) (bool, error) {
	if c.FlowID == at.FlowID {
		return true, nil
	}

	groupcallID := c.GroupcallID
	for i := 0; i < masterGroupcallDepth && groupcallID != uuid.Nil; i++ {
		if groupcallID == qc.GroupcallID {
			return true, nil
		}

		gc, err := h.reqHandler.CallV1GroupcallGet(ctx, groupcallID)
		if err != nil {
			return false, err
		}
		groupcallID = gc.MasterGroupcallID
	}

	return false, nil
}

// moveCaller asks the flow to move the waiting caller into the confbridge the agent is in.
func (h *queuecallHandler) moveCaller(ctx context.Context, qc *queuecall.Queuecall, forwardedAt string) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "moveCaller",
		"queuecall_id": qc.ID,
	})

	if forwardedAt != "" {
		ms, _ := strconv.ParseInt(forwardedAt, 10, 64)
		if time.Since(time.UnixMilli(ms)) >= connectGiveUp {
			h.endLogged(ctx, qc, "the caller could not join")
			return
		}
	}

	c, err := h.reqHandler.CallV1CallGet(ctx, qc.ReferenceID)
	if err != nil {
		log.Errorf("Could not get the caller's call. err: %v", err)
		return
	}
	if c.Status == cmcall.StatusHangup || c.Status == cmcall.StatusTerminating || c.Status == cmcall.StatusCanceling {
		h.endLogged(ctx, qc, "the caller's call ended")
		return
	}
	if c.Action.Type == fmaction.TypeConfbridgeJoin && c.Action.ID == qc.ForwardActionID {
		// the caller is joining.
		return
	}

	af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, qc.ReferenceActiveflowID)
	if err != nil {
		log.Errorf("Could not get the caller's activeflow. err: %v", err)
		return
	}
	if !inQueueStack(af, qc.ID) {
		h.endLogged(ctx, qc, "the caller is not in the queue anymore")
		return
	}

	// a slow judgement must not move the caller for a dial which was rolled back meanwhile.
	cur, err := h.Get(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get the queuecall. err: %v", err)
		return
	}
	if cur.Status != queuecall.StatusConnecting || cur.GroupcallID != qc.GroupcallID {
		return
	}

	if !h.storeSetNX(ctx, keyForward(qc.ID), "1", forwardThrottle) {
		return
	}
	h.storeSetNX(ctx, keyForwarded(qc.ID, qc.GroupcallID), strconv.FormatInt(time.Now().UnixMilli(), 10), storeTTL)

	if errForward := h.reqHandler.FlowV1ActiveflowUpdateForwardActionID(ctx, qc.ReferenceActiveflowID, qc.ForwardActionID, true); errForward != nil {
		log.Errorf("Could not forward the activeflow. err: %v", errForward)
	}
}

// inQueueStack returns true if the activeflow is, or is about to be, in the queuecall's stack.
func inQueueStack(af *fmactiveflow.Activeflow, queuecallID uuid.UUID) bool {
	for _, stackID := range []uuid.UUID{af.CurrentStackID, af.ForwardStackID} {
		for i := 0; i <= len(af.StackMap); i++ {
			if stackID == queuecallID {
				return true
			}
			s, ok := af.StackMap[stackID]
			if !ok || s == nil {
				break
			}
			stackID = s.ReturnStackID
		}
	}

	return false
}

// serviceAndDone closes a queuecall whose conversation already ended.
func (h *queuecallHandler) serviceAndDone(ctx context.Context, qc *queuecall.Queuecall) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "serviceAndDone",
		"queuecall_id": qc.ID,
	})

	res, err := h.UpdateStatusService(ctx, qc)
	if err != nil {
		log.Errorf("Could not update the queuecall status to service. err: %v", err)
		return
	}

	if _, errDone := h.UpdateStatusDone(ctx, res); errDone != nil {
		log.Errorf("Could not update the queuecall status to done. err: %v", errDone)
	}
}

func (h *queuecallHandler) endLogged(ctx context.Context, qc *queuecall.Queuecall, reason string) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "endLogged",
		"queuecall_id": qc.ID,
		"reason":       reason,
	})
	log.Infof("Ending the queuecall.")

	if _, err := h.end(ctx, qc); err != nil {
		log.Errorf("Could not end the queuecall. err: %v", err)
	}
}

// isNotFound returns true if the request failed because the resource does not exist.
func isNotFound(err error) bool {
	if stderrors.Is(err, requesthandler.ErrNotFound) {
		return true
	}

	var ve *cerrors.VoipbinError
	return stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound
}
