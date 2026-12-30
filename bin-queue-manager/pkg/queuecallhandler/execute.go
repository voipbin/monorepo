package queuecallhandler

import (
	"context"
	"strconv"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"

	commonaddress "monorepo/bin-common-handler/models/address"

	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queuecall"
)

// Execute connects the queuecall to the agent following the match() procedure
// (VOIP-1539 §3.3): reserve the agent, dial, then win the entry CAS. Every
// failure path unwinds the reservation (and, once dialed, the agent groupcall)
// so a failed match leaves no dangling reservation or ringing leg.
func (h *queuecallHandler) Execute(ctx context.Context, id uuid.UUID, agentID uuid.UUID) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(
		logrus.Fields{
			"func":         "Execute",
			"queuecall_id": id,
			"agent_id":     agentID,
		},
	)

	// one dial per queuecall at a time.
	if !h.storeSetNX(ctx, keyAssign(id), assignLockDial, assignLockTTL) {
		return nil, errAssignInProgress
	}
	locked := true
	unlock := func() {
		if locked {
			locked = false
			h.storeDelete(ctx, keyAssign(id))
		}
	}
	defer unlock()

	qc, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get queuecall info. err: %v", err)
		return nil, errors.Wrap(err, "Could not get queuecall info.")
	}

	// another dial may have finished between the caller's read and the lock. its attempt record must not be
	// overwritten.
	if qc.Status != queuecall.StatusWaiting {
		return nil, errors.Wrapf(errAssignInProgress, "the queuecall is not waiting. status: %s", qc.Status)
	}

	// create the flow for the agent dial
	f, err := h.generateFlowForAgentCall(ctx, qc.CustomerID, qc.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not create the flow tor agent dialing. err: %v", err)
		return nil, err
	}

	// record the attempt before the entry CAS. it identifies the dial of this assignment by its flow.
	if errSet := h.attemptSet(ctx, qc.ID, &attempt{AgentID: agentID, FlowID: f.ID, StartedAt: time.Now()}); errSet != nil {
		log.Errorf("Could not record the attempt. err: %v", errSet)
		return nil, errors.Wrap(errSet, "Could not record the attempt.")
	}

	// reserve the agent (CAS). The reservation is the double-assignment guard:
	// the agent stays available during the dial, so a losing reserve means
	// another queuecall already claimed the agent.
	ok, err := h.reqHandler.AgentV1AgentReserve(ctx, agentID, "queuecall", qc.ID)
	if err != nil {
		log.Errorf("Could not reserve the agent. err: %v", err)
		return nil, errors.Wrap(err, "Could not reserve the agent.")
	}
	if !ok {
		log.Debugf("The agent is not reservable. agent_id: %s", agentID)
		return nil, errors.Wrapf(errAgentNotReservable, "could not reserve the agent. agent_id: %s", agentID)
	}
	if errSet := h.cache.HashSet(ctx, keyTried(qc.ID), agentID.String(), strconv.FormatInt(time.Now().UnixMilli(), 10), storeTTL); errSet != nil {
		log.Errorf("Could not record the ring. err: %v", errSet)
	}

	destinations := []commonaddress.Address{
		{
			Type:   commonaddress.TypeAgent,
			Target: agentID.String(),
		},
	}

	calls, groupcalls, err := h.reqHandler.CallV1CallsCreate(ctx, qc.CustomerID, f.ID, qc.ReferenceID, &qc.Source, destinations, false, false, string(cmcall.AnonymousOptionNo), nil, nil, 0)
	if err != nil {
		log.Errorf("Could not create a call to the agent. err: %v", err)
		// dial failed: cool the agent down, then release the reservation.
		h.storeSet(ctx, keyCooldown(agentID), "1", agentCooldown)
		h.releaseAgent(ctx, agentID, qc.ID)
		return nil, errors.Wrap(err, "Could not create a call to the agent.")
	}
	if len(groupcalls) == 0 {
		log.Errorf("Could not get the agent groupcall. groupcalls is empty.")
		h.storeSet(ctx, keyCooldown(agentID), "1", agentCooldown)
		h.releaseAgent(ctx, agentID, qc.ID)
		return nil, errors.Errorf("could not get the agent groupcall. groupcalls is empty.")
	}
	log.WithFields(logrus.Fields{
		"calls":      calls,
		"groupcalls": groupcalls,
	}).Debugf("Created call to the agent. agent_id: %s", agentID)

	agentGroupcallID := groupcalls[0].ID

	// entry CAS: move the queuecall waiting->connecting and persist the
	// groupcall id. dial happened before the CAS, so the groupcall id is known.
	res, won, err := h.UpdateStatusConnecting(ctx, qc.ID, agentID, agentGroupcallID)
	if err != nil {
		log.Errorf("Could not update the status to connecting. err: %v", err)
		// the assignment is unknown. do not leave a ringing leg behind.
		h.hangupGroupcall(ctx, agentGroupcallID)
		h.releaseAgent(ctx, agentID, qc.ID)
		return nil, err
	}

	if !won {
		// CAS lost: another writer already moved the queuecall out of waiting.
		// Unwind the agent dial and reservation; return the current queuecall.
		log.Debugf("Lost the entry CAS. Unwinding the agent dial. queuecall_id: %s", qc.ID)
		h.hangupGroupcall(ctx, agentGroupcallID)
		h.releaseAgent(ctx, agentID, qc.ID)
		return res, nil
	}

	// the caller keeps waiting until the agent really answers. see evaluate.
	h.storeSet(ctx, keyGroupcall(agentGroupcallID), qc.ID.String(), storeTTL)

	// the agent may have answered or failed before the queuecall became connecting.
	unlock()
	h.evaluate(ctx, res.ID, false)

	return res, nil
}

// hangupGroupcall hangs up the agent groupcall.
func (h *queuecallHandler) hangupGroupcall(ctx context.Context, groupcallID uuid.UUID) {
	if groupcallID == uuid.Nil {
		return
	}

	if _, err := h.reqHandler.CallV1GroupcallHangup(ctx, groupcallID); err != nil {
		// the groupcall may be gone already.
		logrus.WithField("func", "hangupGroupcall").Errorf("Could not hang up the agent groupcall. groupcall_id: %s, err: %v", groupcallID, err)
	}
}

// generateFlowForAgentCall creates a flow for the agent call action.
func (h *queuecallHandler) generateFlowForAgentCall(ctx context.Context, customerID, confbridgeID uuid.UUID) (*fmflow.Flow, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "generateFlowForAgentCall",
		"customer_id":   customerID,
		"confbridge_id": confbridgeID,
	})

	// create actions
	actions := []fmaction.Action{
		{
			Type: fmaction.TypeConfbridgeJoin,
			Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{
				ConfbridgeID: confbridgeID,
			}),
		},
	}

	// create a flow for agent dial.
	res, err := h.reqHandler.FlowV1FlowCreate(ctx, customerID, fmflow.TypeFlow, "automatically generated for the agent call by the queue-manager", "", actions, uuid.Nil, false)
	if err != nil {
		log.Errorf("Could not create the flow. err: %v", err)
		return nil, err
	}

	return res, nil
}

// matchWaitingQueuecall tries one assignment for the waiting queuecall
// (VOIP-1539 §3.5, event entry point A).
func (h *queuecallHandler) matchWaitingQueuecall(ctx context.Context, qc *queuecall.Queuecall) {
	h.assign(ctx, qc.ID)
}
