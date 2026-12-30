package queuecallhandler

import (
	"context"
	"strconv"

	"monorepo/bin-queue-manager/models/queue"
	"monorepo/bin-queue-manager/models/queuecall"
)

// setVariables sets the queue's variables
func (h *queuecallHandler) setVariables(ctx context.Context, q *queue.Queue, qc *queuecall.Queuecall) error {

	variables := map[string]string{
		"voipbin.queue.id":     q.ID.String(),
		"voipbin.queue.name":   q.Name,
		"voipbin.queue.detail": q.Detail,

		"voipbin.queuecall.id":              qc.ID.String(),
		"voipbin.queuecall.timeout_wait":    strconv.Itoa(qc.TimeoutWait),
		"voipbin.queuecall.timeout_service": strconv.Itoa(qc.TimeoutService),
	}

	if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, qc.ReferenceActiveflowID, variables); errSet != nil {
		return errSet
	}

	return nil
}

// deleteVariables deletes queue's variables
func (h *queuecallHandler) deleteVariables(ctx context.Context, qc *queuecall.Queuecall) error {

	// the activeflow may run another queuecall already. keep its variables.
	if v, errGet := h.reqHandler.FlowV1VariableGet(ctx, qc.ReferenceActiveflowID); errGet == nil && v != nil {
		if tmp, ok := v.Variables["voipbin.queuecall.id"]; ok && tmp != qc.ID.String() {
			return nil
		}
	}

	keys := []string{
		"voipbin.queue.id",
		"voipbin.queue.name",
		"voipbin.queue.detail",

		"voipbin.queuecall.id",
		"voipbin.queuecall.timeout_wait",
		"voipbin.queuecall.timeout_service",
	}

	for _, key := range keys {
		if err := h.reqHandler.FlowV1VariableDeleteVariable(ctx, qc.ReferenceActiveflowID, key); err != nil {
			return err
		}
	}

	return nil
}
