package queuecallhandler

import (
	"context"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queuecall"
)

const (
	// exitSettle keeps watching an exited caller for a while: a late stack write of the wait flow can bring
	// the queue stack back.
	exitSettle = 10 * time.Second

	// exitGiveUp stops retrying the exit.
	exitGiveUp = 10 * time.Minute

	// sleepStuck is how long a caller may show the queue's 1 second sleep before it is considered behind.
	sleepStuck = 5 * time.Second
)

// end ends a waiting or connecting queuecall and moves the caller out of the queue.
func (h *queuecallHandler) end(ctx context.Context, qc *queuecall.Queuecall) (*queuecall.Queuecall, error) {
	// recorded first: a dying instance still leaves the exit to be retried.
	h.storeSetAdd(ctx, keyExitSet, qc.ID.String())

	res, err := h.UpdateStatusAbandoned(ctx, qc)
	if err != nil {
		return nil, err
	}
	if res.Status != queuecall.StatusAbandoned {
		// lost the CAS. the caller must not be moved.
		h.storeSetRemove(ctx, keyExitSet, qc.ID.String())
		return res, nil
	}

	h.tryExit(ctx, res)

	return res, nil
}

// tryExit asks flow-manager to move the ended queuecall's caller out of the queue stack. It is repeated until
// the caller has left.
func (h *queuecallHandler) tryExit(ctx context.Context, qc *queuecall.Queuecall) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "tryExit",
		"queuecall_id": qc.ID,
	})

	switch qc.Status {
	case queuecall.StatusAbandoned:
	case queuecall.StatusService, queuecall.StatusDone:
		h.storeSetRemove(ctx, keyExitSet, qc.ID.String())
		return
	default:
		// an end is in progress.
		return
	}

	age := time.Duration(0)
	if qc.TMEnd != nil {
		age = time.Since(*qc.TMEnd)
	}
	if age > exitGiveUp {
		log.Errorf("Giving up the queue exit of the caller.")
		h.storeSetRemove(ctx, keyExitSet, qc.ID.String())
		return
	}

	exited, err := h.reqHandler.FlowV1ActiveflowServiceExit(ctx, qc.ReferenceActiveflowID, qc.ID)
	if err != nil {
		log.Errorf("Could not exit the queue. err: %v", err)
		return
	}
	if !exited {
		return
	}

	if !h.followsFlow(ctx, qc) {
		return
	}

	if age >= exitSettle {
		h.storeSetRemove(ctx, keyExitSet, qc.ID.String())
	}
}

// followsFlow returns true if the exited caller's call is over or executes the activeflow's current action.
// The caller may have lost the response of the move: a call which stays behind is moved again.
func (h *queuecallHandler) followsFlow(ctx context.Context, qc *queuecall.Queuecall) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":         "followsFlow",
		"queuecall_id": qc.ID,
	})

	c, err := h.reqHandler.CallV1CallGet(ctx, qc.ReferenceID)
	if err != nil {
		log.Errorf("Could not get the caller's call. err: %v", err)
		return false
	}
	if c.Status == cmcall.StatusHangup {
		return true
	}

	af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, qc.ReferenceActiveflowID)
	if err != nil {
		log.Errorf("Could not get the caller's activeflow. err: %v", err)
		return false
	}
	if c.Action.ID == af.CurrentAction.ID {
		return true
	}

	if h.isDesynced(ctx, qc, c.Action.ID.String()+":"+af.CurrentAction.ID.String()) {
		if errForward := h.reqHandler.FlowV1ActiveflowUpdateForwardActionID(ctx, qc.ReferenceActiveflowID, af.CurrentAction.ID, true); errForward != nil {
			log.Errorf("Could not forward the activeflow. err: %v", errForward)
		}
	}

	return false
}

// isDesynced returns true if the same difference between the call and the flow was seen by the previous check.
func (h *queuecallHandler) isDesynced(ctx context.Context, qc *queuecall.Queuecall, pair string) bool {
	if h.storeGet(ctx, keyDesync(qc.ID)) == pair {
		return true
	}
	h.storeSet(ctx, keyDesync(qc.ID), pair, desyncTTL)

	return false
}

// resyncWaiting brings a waiting caller which lost a next action response back to the wait flow.
func (h *queuecallHandler) resyncWaiting(ctx context.Context, qc *queuecall.Queuecall, c *cmcall.Call) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "resyncWaiting",
		"queuecall_id": qc.ID,
	})

	af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, qc.ReferenceActiveflowID)
	if err != nil {
		log.Errorf("Could not get the caller's activeflow. err: %v", err)
		return
	}
	if !inQueueStack(af, qc.ID) {
		return
	}

	// a waiting caller must not be joining the queue's confbridge: a move of a rolled back assignment.
	// the queue's sleep has the queuecall's id and lasts 1 second.
	behind := c.Action.ID == qc.ID && c.Action.TMExecute != nil && time.Since(*c.Action.TMExecute) > sleepStuck
	if c.Action.Type == fmaction.TypeConfbridgeJoin && c.Action.ID == qc.ForwardActionID {
		behind = true
	}
	if !behind && c.Action.ID != af.CurrentAction.ID {
		behind = h.isDesynced(ctx, qc, c.Action.ID.String()+":"+af.CurrentAction.ID.String())
	}
	if !behind {
		return
	}

	log.Infof("The caller is behind the activeflow. Moving it to the queue's sleep.")
	if errForward := h.reqHandler.FlowV1ActiveflowUpdateForwardActionID(ctx, qc.ReferenceActiveflowID, qc.ID, true); errForward != nil {
		log.Errorf("Could not forward the activeflow. err: %v", errForward)
	}
}

// releaseDeadAttempt releases the reservation of an assignment which died before the entry CAS.
func (h *queuecallHandler) releaseDeadAttempt(ctx context.Context, qc *queuecall.Queuecall) {
	at := h.attemptGet(ctx, qc.ID)
	if at == nil || time.Since(at.StartedAt) < deadAttemptAfter {
		return
	}

	// no dial can start while the dead one is cleaned up. it could reserve the same agent again.
	if !h.storeSetNX(ctx, keyAssign(qc.ID), assignLockRelease, assignLockTTL) {
		return
	}
	defer h.storeDelete(ctx, keyAssign(qc.ID))

	// another dial may have finished before the lock. its record and reservation must stay.
	at = h.attemptGet(ctx, qc.ID)
	if at == nil || time.Since(at.StartedAt) < deadAttemptAfter {
		return
	}

	h.releaseAgent(ctx, at.AgentID, qc.ID)
	h.storeDelete(ctx, keyAttempt(qc.ID))
}

// deadAttemptAfter is how old the attempt of a waiting queuecall is before its reservation is released.
const deadAttemptAfter = 30 * time.Second
