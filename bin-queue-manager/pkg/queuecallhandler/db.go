package queuecallhandler

import (
	"context"
	stderrors "errors"
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-queue-manager/models/queue"
	"monorepo/bin-queue-manager/models/queuecall"
	"monorepo/bin-queue-manager/pkg/dbhandler"
)

// List returns queuecalls of the given customer_id
func (h *queuecallHandler) List(ctx context.Context, size uint64, token string, filters map[queuecall.Field]any) ([]*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "List",
		"filters": filters,
	})

	res, err := h.db.QueuecallList(ctx, size, token, filters)
	if err != nil {
		log.Errorf("Could not get queuecalls info. err: %v", err)
		return nil, err
	}

	return res, nil
}

// Get returns queuecall info.
func (h *queuecallHandler) Get(ctx context.Context, id uuid.UUID) (*queuecall.Queuecall, error) {
	res, err := h.db.QueuecallGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameQueueManager,
				"QUEUECALL_NOT_FOUND",
				"The queuecall was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrap(err, "Could not get queuecall info.")
	}

	return res, nil
}

// GetByReferenceID returns queuecall info of the given referenceID.
func (h *queuecallHandler) GetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*queuecall.Queuecall, error) {
	res, err := h.db.QueuecallGetByReferenceID(ctx, referenceID)
	if err != nil {
		return nil, errors.Wrap(err, "Could not get queuecall info of the given reference id")
	}

	return res, nil
}

// QueueCreate creates a new queue.
func (h *queuecallHandler) Create(
	ctx context.Context,
	q *queue.Queue,
	id uuid.UUID,
	referenceType queuecall.ReferenceType,
	referenceID uuid.UUID,
	referenceActiveflowID uuid.UUID,
	forwardActionID uuid.UUID,
	conferenceID uuid.UUID,
	source commonaddress.Address,
) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":                    "Create",
		"queue_id":                q.ID,
		"reference_type":          referenceType,
		"reference_id":            referenceID,
		"reference_activeflow_id": referenceActiveflowID,
	})
	log.Debug("Creating a new queuecall.")

	// generate queue id
	if id == uuid.Nil {
		id = h.utilHandler.UUIDCreate()
	}
	log = log.WithField("id", id)

	qc := &queuecall.Queuecall{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: q.CustomerID,
		},
		QueueID: q.ID,

		ReferenceType:         referenceType,
		ReferenceID:           referenceID,
		ReferenceActiveflowID: referenceActiveflowID,

		ForwardActionID: forwardActionID,
		ConfbridgeID:    conferenceID,

		Source:        source,
		RoutingMethod: q.RoutingMethod,
		TagIDs:        q.TagIDs,

		Status:         queuecall.StatusInitiating,
		ServiceAgentID: uuid.Nil,

		TimeoutWait:    q.WaitTimeout,
		TimeoutService: q.ServiceTimeout,

		DurationWaiting: 0,
		DurationService: 0,
	}

	// create
	if err := h.db.QueuecallCreate(ctx, qc); err != nil {
		log.Errorf("Could not create a new queuecall. err: %v", err)
		return nil, err
	}

	// get created queuecall and notify
	res, err := h.db.QueuecallGet(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get created queuecall. err: %v", err)
		return nil, err
	}
	promQueuecallCreateTotal.Inc()
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallCreated, res)

	if errSet := h.setVariables(ctx, q, res); errSet != nil {
		log.Errorf("Could not set variables. err: %v", errSet)
	}

	// send the queuecall timeout-wait
	if res.TimeoutWait > 0 {
		if errTiemout := h.reqHandler.QueueV1QueuecallTimeoutWait(ctx, res.ID, res.TimeoutWait); errTiemout != nil {
			log.Errorf("Could not send the timeout-wait request. err: %v", errTiemout)
		}
	}

	// start health check
	if errHealth := h.reqHandler.QueueV1QueuecallHealthCheck(ctx, res.ID, defaultHealthCheckDelay, 0); errHealth != nil {
		// could not start the health check, but just write the error message only.
		log.Errorf("Could not start health check. err: %v", errHealth)
	}

	return res, nil
}

// Delete deletes queuecall.
func (h *queuecallHandler) Delete(ctx context.Context, id uuid.UUID) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "Delete",
		"queuecall_id": id,
	})

	if errDelete := h.db.QueuecallDelete(ctx, id); errDelete != nil {
		log.Errorf("Could not delete the queuecall. err: %v", errDelete)
		return nil, errors.Wrap(errDelete, "Could not get queuecall info.")
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted queuecall. err: %v", err)
		return nil, errors.Wrap(err, "Could not get deleted queuecall.")
	}
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallDeleted, res)

	return res, nil
}

// UpdateStatusConnecting updates the queuecall's status to the connecting.
//
// The status transition is gated by a compare-and-swap (VOIP-1539 §5.0 #3): the
// underlying setter only wins when the queuecall is still in the waiting status.
// When the CAS loses (won == false) the method is a side-effect-free no-op and
// returns the current queuecall; the winner's side effects run only when the CAS
// wins. The bool return reports whether this call won the CAS so the caller
// (match()) can decide whether to keep or unwind the agent dial.
func (h *queuecallHandler) UpdateStatusConnecting(ctx context.Context, id uuid.UUID, agentID uuid.UUID, groupcallID uuid.UUID) (*queuecall.Queuecall, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "UpdateStatusConnecting",
		"queuecall_id": id,
		"agent_id":     agentID,
		"groupcall_id": groupcallID,
	})
	log.Debug("Creating a new queuecall.")

	affected, err := h.db.QueuecallSetStatusConnecting(ctx, id, agentID, groupcallID)
	if err != nil {
		log.Errorf("Could not update the status to connecting. agent id. err: %v", err)
		return nil, false, err
	}

	if affected == 0 {
		// CAS lost: another writer already moved the queuecall out of waiting.
		// Return the current queuecall with no side effects (idempotent no-op).
		promQueuecallConnectingCASTotal.WithLabelValues("lost").Inc()
		res, errGet := h.db.QueuecallGet(ctx, id)
		if errGet != nil {
			log.Errorf("Could not get updated queuecall. err: %v", errGet)
			return nil, false, errGet
		}
		return res, false, nil
	}
	promQueuecallConnectingCASTotal.WithLabelValues("won").Inc()

	res, err := h.db.QueuecallGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, false, err
	}
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallConnecting, res)

	return res, true, nil
}

// UpdateStatusService updates the queuecall's status to the service.
//
// The status transition is gated by a compare-and-swap (VOIP-1539 §5.0 #4): the
// underlying setter only wins when the queuecall is still in the connecting
// status. When the CAS loses (affected == 0) the method is a side-effect-free
// no-op and returns the current queuecall; the winner's side effects run only
// when affected > 0.
func (h *queuecallHandler) UpdateStatusService(ctx context.Context, qc *queuecall.Queuecall) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "UpdateStatusService",
		"queuecall_id": qc.ID,
	})
	log.Debug("Updating queuecall status to service.")

	curTime := h.utilHandler.TimeNow()
	duration := getDuration(ctx, qc.TMCreate, curTime)

	affected, errService := h.db.QueuecallSetStatusService(ctx, qc.ID, int(duration.Milliseconds()), curTime)
	if errService != nil {
		log.Errorf("Could not update queuecall's status to service. err: %v", errService)
		return nil, errors.Wrap(errService, "Could not update queuecall's status to service.")
	}

	if affected == 0 {
		// CAS lost: another writer already moved the queuecall out of connecting.
		// Return the current queuecall with no side effects (idempotent no-op).
		res, err := h.Get(ctx, qc.ID)
		if err != nil {
			log.Errorf("Could not get updated queuecall. err: %v", err)
			return nil, err
		}
		return res, nil
	}

	res, err := h.Get(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, err
	}
	promQueuecallWaitingDurationSeconds.Observe(duration.Seconds())
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallServiced, res)

	_, err = h.queueHandler.AddServiceQueuecallID(ctx, res.QueueID, res.ID)
	if err != nil {
		log.Errorf("Could not add the service queuecall. queuecall_id: %s", res.ID)
	}

	// release the agent reservation now that the service is confirmed (winner only).
	h.releaseAgent(ctx, res.ServiceAgentID, res.ID)
	h.storeDelete(ctx, keyAttempt(res.ID), keyEntered(res.ID))

	// send the queuecall timeout-service if it exists
	if qc.TimeoutService > 0 {
		if errTimeout := h.reqHandler.QueueV1QueuecallTimeoutService(ctx, res.ID, res.TimeoutService); errTimeout != nil {
			log.Errorf("Could not send the timeout-service request. err: %v", errTimeout)
		}
	}

	return res, nil
}

// UpdateStatusAbandoned updates the queuecall's status to the abandoned.
//
// The status transition is gated by a compare-and-swap (VOIP-1539 §5.0 #6): the
// underlying setter only wins when the queuecall is not yet ended and not in the
// service status. When the CAS loses (affected == 0) the method is a
// side-effect-free no-op and returns the current queuecall; the winner's side
// effects (including the confbridge delete) run only when affected > 0, so a
// losing abandon never tears down a live serviced call.
func (h *queuecallHandler) UpdateStatusAbandoned(ctx context.Context, qc *queuecall.Queuecall) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "UpdateStatusAbandoned",
		"queuecall_id": qc.ID,
	})
	log.Debug("Updating queuecall status to waiting.")

	curTime := h.utilHandler.TimeNow()
	duration := getDuration(ctx, qc.TMCreate, curTime)

	affected, errService := h.db.QueuecallSetStatusAbandoned(ctx, qc.ID, int(duration.Milliseconds()), curTime)
	if errService != nil {
		log.Errorf("Could not update queuecall's status to service. err: %v", errService)
		return nil, errors.Wrap(errService, "Could not update queuecall's status to service.")
	}

	if affected == 0 {
		// CAS lost: another writer already ended or serviced the queuecall.
		// Return the current queuecall with no side effects (idempotent no-op).
		res, err := h.Get(ctx, qc.ID)
		if err != nil {
			log.Errorf("Could not get updated queuecall. err: %v", err)
			return nil, err
		}
		return res, nil
	}

	res, err := h.Get(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, err
	}
	promQueuecallAbandonedTotal.Inc()
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallAbandoned, res)

	// hang up the outstanding agent dial leg and release the reservation first (winner only), so that a later
	// failure does not leave the agent ringing or reserved.
	h.hangupGroupcall(ctx, res.GroupcallID)
	h.releaseAgent(ctx, res.ServiceAgentID, res.ID)
	h.storeDelete(ctx, keyAttempt(res.ID), keyEntered(res.ID))

	// remove the queuecall from the queue.
	q, err := h.queueHandler.RemoveQueuecallID(ctx, qc.QueueID, qc.ID)
	if err != nil {
		log.Errorf("Could not remove the queuecall from the queue. err: %v", err)
	} else {
		log.WithField("queue", q).Debugf("Removed queuecall from the queue. queue_id: %s, queuecall_id: %s", q.ID, qc.ID)
	}

	// delete confbridge
	log.Debugf("Deleting confbridge. confbridge_id: %s", res.ConfbridgeID)
	cb, errDelete := h.reqHandler.CallV1ConfbridgeDelete(ctx, res.ConfbridgeID)
	if errDelete != nil {
		log.Errorf("Could not delete the confbridge. err: %v", errDelete)
	}
	log.WithField("confbridge", cb).Debugf("Deleted confbridge.")

	// delete variables
	if errVariables := h.deleteVariables(ctx, res); errVariables != nil {
		log.Errorf("Could not delete variables. err: %v", errVariables)
	}

	return res, nil
}

// UpdateStatusDone updates the queuecall's status to the done.
//
// The status transition is gated by a compare-and-swap (VOIP-1539 §5.0 #5): the
// underlying setter only wins when the queuecall is still in the service status.
// When the CAS loses (affected == 0) the method is a side-effect-free no-op and
// returns the current queuecall; the winner's side effects (including the
// confbridge delete) run only when affected > 0, so concurrent done writers do
// not delete the confbridge twice.
func (h *queuecallHandler) UpdateStatusDone(ctx context.Context, qc *queuecall.Queuecall) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "UpdateStatusDone",
		"queuecall_id": qc.ID,
	})
	log.Debug("Updating queuecall status to waiting.")

	curTime := h.utilHandler.TimeNow()
	duration := time.Duration(0)
	if qc.TMService != nil {
		duration = getDuration(ctx, qc.TMService, curTime)
	}

	affected, errService := h.db.QueuecallSetStatusDone(ctx, qc.ID, int(duration.Milliseconds()), curTime)
	if errService != nil {
		log.Errorf("Could not update queuecall's status to service. err: %v", errService)
		return nil, errors.Wrap(errService, "Could not update queuecall's status to service.")
	}

	if affected == 0 {
		// CAS lost: another writer already moved the queuecall out of service.
		// Return the current queuecall with no side effects (idempotent no-op).
		res, err := h.Get(ctx, qc.ID)
		if err != nil {
			log.Errorf("Could not get updated queuecall. err: %v", err)
			return nil, err
		}
		return res, nil
	}

	res, err := h.Get(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, err
	}
	promQueuecallDoneTotal.Inc()
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallDone, res)

	// the caller has left: stop the agent's phones which did not answer (winner only), before anything which returns
	// early. A groupcall without an answer ends as a whole, so it dials no further address. An answered call is kept.
	if res.GroupcallID != uuid.Nil {
		if errHangup := h.reqHandler.CallV1GroupcallHangupOthers(ctx, res.GroupcallID); errHangup != nil {
			log.Errorf("Could not hang up the unanswered agent calls. groupcall_id: %s, err: %v", res.GroupcallID, errHangup)
		}
	}

	// remove the queuecall from the queue.
	q, err := h.queueHandler.RemoveQueuecallID(ctx, qc.QueueID, qc.ID)
	if err != nil {
		log.Errorf("Could not remove the queuecall from the queue. err: %v", err)
		return nil, err
	}
	log.WithField("queue", q).Debugf("Removed queuecall from the queue. queue_id: %s, queuecall_id: %s", q.ID, qc.ID)

	// delete confbridge
	log.Debugf("Deleting confbridge. confbridge_id: %s", res.ConfbridgeID)
	cb, err := h.reqHandler.CallV1ConfbridgeDelete(ctx, res.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not delete the confbridge. err: %v", err)
	}
	log.WithField("confbridge", cb).Debugf("Deleted confbridge.")

	// delete variables
	if errVariables := h.deleteVariables(ctx, res); errVariables != nil {
		log.Errorf("Could not delete variables. err: %v", errVariables)
	}

	return res, nil
}

// UpdateStatusWaiting updates the queuecall's status to the waiting.
//
// This is the initiating->waiting enqueue transition (VOIP-1539 §5.0 #1). The
// status transition is gated by a compare-and-swap: the underlying setter only
// wins when the queuecall is still in the initiating status. When the CAS loses
// (affected == 0) the method is a side-effect-free no-op and returns the current
// queuecall; the winner's side effects run only when affected > 0, so a blind
// waiting-write never resurrects a queuecall that a racing customer hangup
// already abandoned.
func (h *queuecallHandler) UpdateStatusWaiting(ctx context.Context, id uuid.UUID) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "UpdateStatusWaiting",
		"queuecall_id": id,
	})
	log.Debug("Updating queuecall status to waiting.")

	affected, err := h.db.QueuecallSetStatusWaitingIfInitiating(ctx, id)
	if err != nil {
		log.Errorf("Could not update the status to waiting. err: %v", err)
		return nil, err
	}

	if affected == 0 {
		// CAS lost: the queuecall is no longer initiating (e.g. already abandoned).
		// Return the current queuecall with no side effects (idempotent no-op).
		res, errGet := h.db.QueuecallGet(ctx, id)
		if errGet != nil {
			log.Errorf("Could not get updated queuecall. err: %v", errGet)
			return nil, errGet
		}
		return res, nil
	}

	res, err := h.db.QueuecallGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, err
	}
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallWaiting, res)

	// send queue execute update request
	go func() {
		// add the queuecall to the queue.
		_, err = h.queueHandler.AddWaitQueueCallID(ctx, res.QueueID, res.ID)
		if err != nil {
			log.Errorf("Could not add the queuecall to the queue. err: %v", err)
			return
		}

		// VOIP-1539 §3.5, event entry point A: try match() once right after
		// the queuecall is registered as waiting. One-shot -- a failed match
		// here (no available agent, or a losing reservation/entry CAS) is
		// left for entry point B or the matching backstop (§5.2), not
		// retried inline.
		h.matchWaitingQueuecall(ctx, res)
	}()

	return res, nil
}

// UpdateStatusWaitingRollback rolls a connecting queuecall back to waiting
// (VOIP-1539 §5.0 #2, connecting-stale backstop rollback path).
func (h *queuecallHandler) UpdateStatusWaitingRollback(ctx context.Context, qc *queuecall.Queuecall) (*queuecall.Queuecall, error) {
	return h.rollback(ctx, qc, false, true)
}

// rollback moves a connecting queuecall back to waiting and looks for the next agent at once.
//
// The status transition is gated by a compare-and-swap: the underlying setter only wins when the queuecall
// is still in the connecting status, and it clears service_agent_id and groupcall_id in the same update. The
// groupcall is hung up only after the win: the CAS proves the queuecall was not serviced meanwhile, and a
// hangup can not be undone. missed puts the agent in cooldown, backstop counts the rollback metric.
//
// The queue's waiting list is not touched: the queuecall stays in it until it ends.
func (h *queuecallHandler) rollback(ctx context.Context, qc *queuecall.Queuecall, missed bool, backstop bool) (*queuecall.Queuecall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "rollback",
		"queuecall_id": qc.ID,
	})
	log.Debug("Rolling back queuecall status to waiting.")

	affected, err := h.db.QueuecallSetStatusWaitingIfConnecting(ctx, qc.ID, qc.GroupcallID)
	if err != nil {
		log.Errorf("Could not roll back the status to waiting. err: %v", err)
		return nil, err
	}

	if affected == 0 {
		// CAS lost: the queuecall is no longer connecting (e.g. already serviced).
		// Return the current queuecall with no side effects (idempotent no-op).
		if backstop {
			promQueuecallReconcileRollbackCASTotal.WithLabelValues("lost").Inc()
		}
		res, errGet := h.Get(ctx, qc.ID)
		if errGet != nil {
			log.Errorf("Could not get updated queuecall. err: %v", errGet)
			return nil, errGet
		}
		return res, nil
	}
	// a missed ring is the normal reassignment. only the backstop is counted: it means lost events.
	if backstop {
		promQueuecallReconcileRollbackCASTotal.WithLabelValues("won").Inc()
	}

	// the cooldown is set before the release, so that no one rings the agent in between.
	if missed && qc.ServiceAgentID != uuid.Nil {
		h.storeSet(ctx, keyCooldown(qc.ServiceAgentID), "1", agentCooldown)
	}
	h.releaseAgent(ctx, qc.ServiceAgentID, qc.ID)
	h.hangupGroupcall(ctx, qc.GroupcallID)

	res, err := h.Get(ctx, qc.ID)
	if err != nil {
		log.Errorf("Could not get updated queuecall. err: %v", err)
		return nil, err
	}
	h.notifyhandler.PublishWebhookEvent(ctx, res.CustomerID, queuecall.EventTypeQueuecallWaiting, res)

	h.assign(ctx, res.ID)

	return res, nil
}
