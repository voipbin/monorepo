package activeflowhandler

import (
	"context"
	stderrors "errors"
	"slices"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/stack"
	"monorepo/bin-flow-manager/pkg/dbhandler"
)

// ServiceExit moves the activeflow to the action following the service's stack, wherever in that stack
// (or its sub stacks) the current position is, and forces the call to take the move at once.
// It returns true when the activeflow has left the service and no move is pending. The caller repeats the
// request until then. The service's stacks stay in the stack map so that stale requests are recognized.
func (h *activeflowHandler) ServiceExit(ctx context.Context, id uuid.UUID, serviceID uuid.UUID) (bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "ServiceExit",
		"activeflow_id": id,
		"service_id":    serviceID,
	})

	af, err := h.GetWithLock(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return true, nil
		}
		return false, errors.Wrapf(err, "could not get activeflow info. activeflow_id: %s", id)
	}
	defer func() {
		_ = h.ReleaseLock(ctx, id)
	}()

	if af.Status == activeflow.StatusEnded {
		return true, nil
	}

	inService := slices.Contains(stackChain(af.StackMap, af.CurrentStackID), serviceID) ||
		slices.Contains(stackChain(af.StackMap, af.ForwardStackID), serviceID)
	if !inService {
		if af.ForwardActionID == action.IDEmpty || af.ReferenceType != activeflow.ReferenceTypeCall {
			return true, nil
		}

		// the move is not taken yet.
		h.forceActionNext(ctx, af.ReferenceID, af.ForwardActionID)
		return false, nil
	}

	s := af.StackMap[serviceID]
	forwardStackID, forwardAction := h.stackmapHandler.GetNextAction(af.StackMap, s.ReturnStackID, s.ReturnActionID, false)
	if forwardStackID == stack.IDEmpty {
		forwardStackID = stack.IDMain
	}

	af.ForwardStackID = forwardStackID
	af.ForwardActionID = forwardAction.ID
	if errUpdate := h.updateStackProgress(ctx, af); errUpdate != nil {
		return false, errors.Wrapf(errUpdate, "could not update the activeflow. activeflow_id: %s", id)
	}
	log.Debugf("Forwarded out of the service. forward_stack_id: %s, forward_action_id: %s", forwardStackID, forwardAction.ID)

	if af.ReferenceType == activeflow.ReferenceTypeCall {
		h.forceActionNext(ctx, af.ReferenceID, forwardAction.ID)
	}

	return false, nil
}

// forceActionNext makes the call take the pending forward unless it already executes the target action.
func (h *activeflowHandler) forceActionNext(ctx context.Context, callID uuid.UUID, targetActionID uuid.UUID) {
	if err := h.reqHandler.CallV1CallActionNextIfNotAt(ctx, callID, targetActionID); err != nil {
		logrus.WithField("func", "forceActionNext").Errorf("Could not send action next request. call_id: %s, err: %v", callID, err)
	}
}
