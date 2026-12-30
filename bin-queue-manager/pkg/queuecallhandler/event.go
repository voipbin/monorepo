package queuecallhandler

import (
	"context"
	stderrors "errors"

	amagent "monorepo/bin-agent-manager/models/agent"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queuecall"
)

// EventCallCallHangup handles call-manager call_hungup
func (h *queuecallHandler) EventCallCallHangup(ctx context.Context, referenceID uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "EventCallCallHangup",
		"reference_id": referenceID,
	})

	qc, err := h.GetByReferenceID(ctx, referenceID)
	if err != nil {
		// no queuecall exist. nothing to do
		return
	}

	if qc.TMEnd != nil || qc.Status == queuecall.StatusService {
		// already done or other handler will deal with it.
		// nothing to do.
		return
	}

	_, err = h.UpdateStatusAbandoned(ctx, qc)
	if err != nil {
		log.Errorf("Could not update the queuecall status abandoned.")
	}
}

// EventCallConfbridgeJoined handles call-manager confbridge_join
func (h *queuecallHandler) EventCallConfbridgeJoined(ctx context.Context, callID uuid.UUID, cb *cmconfbridge.Confbridge) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "EventCallConfbridgeJoined",
		"call_id":       callID,
		"confbridge_id": cb.ID,
	})

	qc := h.getByQueueConfbridge(ctx, cb)
	if qc == nil {
		return
	}

	if callID != qc.ReferenceID {
		switch qc.Status {
		case queuecall.StatusWaiting:
			// an agent of an earlier ring answered late. a dial in progress is judged after its entry CAS.
			// the lock is read first, then the queuecall again: an assignment may have just finished.
			if h.storeGet(ctx, keyAssign(qc.ID)) != assignLockDial && h.isStillWaiting(ctx, qc.ID) {
				log.Infof("Hanging up a call which is not the assigned agent. queuecall_id: %s", qc.ID)
				if _, err := h.reqHandler.CallV1CallHangup(ctx, callID); err != nil {
					log.Errorf("Could not hang up the call. err: %v", err)
				}
			}
		case queuecall.StatusConnecting:
			h.evaluate(ctx, qc.ID, false)
		}
		return
	}

	if h.evaluate(ctx, qc.ID, true) {
		return
	}

	// update queuecall info
	res, err := h.UpdateStatusService(ctx, qc)
	if err != nil {
		log.Errorf("Could not update the queuecall status to service. err: %v", err)
		return
	}
	log.WithField("queuecall", res).Debugf("Updated queuecall status service. queuecall_id: %s", res.ID)
}

// EventCallConfbridgeLeaved handles call-manager confbridge_leaved
func (h *queuecallHandler) EventCallConfbridgeLeaved(ctx context.Context, callID uuid.UUID, cb *cmconfbridge.Confbridge) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "EventCallConfbridgeLeaved",
		"call_id":       callID,
		"confbridge_id": cb.ID,
	})

	qc := h.getByQueueConfbridge(ctx, cb)
	if qc == nil {
		return
	}

	if callID != qc.ReferenceID {
		if qc.Status == queuecall.StatusConnecting {
			h.evaluate(ctx, qc.ID, false)
		}
		return
	}

	if qc.Status == queuecall.StatusConnecting && h.evaluate(ctx, qc.ID, true) {
		return
	}

	// update queuecall status to done
	res, err := h.UpdateStatusDone(ctx, qc)
	if err != nil {
		log.Errorf("Could not update the queuecall status to done. err: %v", err)
		return
	}
	log.WithField("queuecall", res).Debugf("Updated queuecall status done. queuecall_id: %s", res.ID)
}

func (h *queuecallHandler) isStillWaiting(ctx context.Context, id uuid.UUID) bool {
	qc, err := h.Get(ctx, id)

	return err == nil && qc.Status == queuecall.StatusWaiting
}

// getByQueueConfbridge returns the ongoing queuecall of the queue confbridge, or nil.
func (h *queuecallHandler) getByQueueConfbridge(ctx context.Context, cb *cmconfbridge.Confbridge) *queuecall.Queuecall {
	if cb.ReferenceType != cmconfbridge.ReferenceTypeQueue {
		return nil
	}

	qc, err := h.Get(ctx, cb.ReferenceID)
	if err != nil {
		// no queuecall exist. nothing to do
		return nil
	}

	if qc.TMEnd != nil || qc.ConfbridgeID != cb.ID {
		return nil
	}

	return qc
}

// EventCallGroupcallHangup handles call-manager groupcall_hangup
func (h *queuecallHandler) EventCallGroupcallHangup(ctx context.Context, groupcallID uuid.UUID) {
	id := uuid.FromStringOrNil(h.storeGet(ctx, keyGroupcall(groupcallID)))
	if id == uuid.Nil {
		// not an agent dial of a queue.
		return
	}

	h.evaluate(ctx, id, false)
}

// agentAvailableScanLimit is how many of the oldest waiting queuecalls of a queue are offered to an agent.
const agentAvailableScanLimit = 10

// EventAMAgentAvailable handles the agent-manager's agent_status_updated
// event, filtered to status==available by the caller (VOIP-1539 §3.5, event
// entry point B). It offers the agent to the oldest waiting queuecall which is
// not being assigned, in each queue the agent is eligible for. The agent
// reservation inside Execute enforces one dial per agent.
func (h *queuecallHandler) EventAMAgentAvailable(ctx context.Context, agent amagent.Agent) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "EventAMAgentAvailable",
		"agent_id": agent.ID,
	})

	if h.storeGet(ctx, keyCooldown(agent.ID)) != "" {
		return
	}

	qs, err := h.queueHandler.GetQueuesByAgent(ctx, agent)
	if err != nil {
		log.Errorf("Could not get queues for the agent. err: %v", err)
		return
	}

	for _, q := range qs {
		qcs, err := h.db.QueuecallListOldestWaiting(ctx, q.ID, agentAvailableScanLimit)
		if err != nil {
			log.Errorf("Could not get the oldest waiting queuecall. queue_id: %s, err: %v", q.ID, err)
			continue
		}

		for _, qc := range qcs {
			if h.storeGet(ctx, keyAssign(qc.ID)) != "" || !h.assignable(ctx, qc) {
				continue
			}

			_, errExec := h.Execute(ctx, qc.ID, agent.ID)
			if stderrors.Is(errExec, errAssignInProgress) {
				continue
			}
			if errExec != nil {
				log.Debugf("Could not execute the match. queue_id: %s, queuecall_id: %s, err: %v", q.ID, qc.ID, errExec)
			}
			break
		}
	}
}

// EventCUCustomerDeleted handles the customer-manager's customer_deleted event
func (h *queuecallHandler) EventCUCustomerDeleted(ctx context.Context, cu *cucustomer.Customer) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "EventCUCustomerDeleted",
		"customer_id": cu.ID,
	})
	log.Debugf("Deleting all queues in customer. customer_id: %s", cu.ID)

	// get all queuecalls in customer
	filters := map[queuecall.Field]any{
		queuecall.FieldCustomerID: cu.ID,
		queuecall.FieldDeleted:    false,
	}
	qs, err := h.List(ctx, 1000, "", filters)
	if err != nil {
		log.Errorf("Could not gets queuecalls list. err: %v", err)
		return errors.Wrap(err, "could not get queuecalls list")
	}

	// kick all queuecalls
	for _, q := range qs {
		log.Debugf("Kicking out the queuecalls from the queue. queuecall_id: %s", q.ID)
		qc, err := h.kickForce(ctx, q.ID)
		if err != nil {
			log.Errorf("Could not kick out the queuecall from the queue. err: %v", err)
			continue
		}
		log.WithField("queuecall", qc).Debugf("Kicked out the queuecall. queuecall_id: %s", qc.ID)
	}

	// delete all queuecalls
	for _, q := range qs {
		log.Debugf("Deleting queuecall info. queuecall_id: %s", q.ID)
		tmp, err := h.Delete(ctx, q.ID)
		if err != nil {
			log.Errorf("Could not delete queuecall info. err: %v", err)
			continue
		}
		log.WithField("queuecall", tmp).Debugf("Deleted queuecall info. queuecall_id: %s", tmp.ID)
	}

	return nil
}
