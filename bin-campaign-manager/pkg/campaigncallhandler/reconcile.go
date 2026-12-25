package campaigncallhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"

	"monorepo/bin-campaign-manager/models/campaigncall"
)

// ListOpen returns the dialing and progressing campaigncalls created before createdBefore, oldest first,
// after the (afterCreate, afterID) cursor.
func (h *campaigncallHandler) ListOpen(ctx context.Context, afterCreate *time.Time, afterID uuid.UUID, createdBefore time.Time, limit uint64) ([]*campaigncall.Campaigncall, error) {
	res, err := h.db.CampaigncallListOpen(ctx, afterCreate, afterID, createdBefore, limit)
	if err != nil {
		return nil, fmt.Errorf("could not list open campaigncalls. err: %w", err)
	}

	return res, nil
}

// Reconcile finishes an open campaigncall whose end was not handled, using the state of its call or
// activeflow. It returns true when it finished the campaigncall, and false without an error when there is
// nothing to do yet. An error means the state is unknown; it is tried again by a later pass.
//
// staleBefore protects a campaigncall that somebody claimed recently and is still finishing.
func (h *campaigncallHandler) Reconcile(ctx context.Context, cc *campaigncall.Campaigncall, staleBefore time.Time) (bool, error) {
	// the writes are not cut off by the time budget of the caller's pass
	writeCtx := context.WithoutCancel(ctx)

	if cc.Result != campaigncall.ResultNone {
		// claimed, but never marked done
		reclaimed, err := h.db.CampaigncallReclaim(writeCtx, cc.ID, staleBefore)
		if err != nil {
			return false, fmt.Errorf("could not reclaim the campaigncall. campaigncall_id: %s, err: %w", cc.ID, err)
		}
		if !reclaimed {
			return false, nil
		}

		return true, h.finish(writeCtx, cc, cc.Result, true)
	}

	result, err := h.referenceResult(ctx, cc)
	if err != nil {
		return false, err
	}
	if result == campaigncall.ResultNone {
		return false, nil
	}

	claimed, err := h.db.CampaigncallClaimResult(writeCtx, cc.ID, result)
	if err != nil {
		return false, fmt.Errorf("could not claim the campaigncall. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if !claimed {
		return false, nil
	}

	return true, h.finish(writeCtx, cc, result, true)
}

// referenceResult returns the result of the campaigncall's call or activeflow, or ResultNone while it has
// not ended. Only the typed not found of the owning service means that it does not exist.
func (h *campaigncallHandler) referenceResult(ctx context.Context, cc *campaigncall.Campaigncall) (campaigncall.Result, error) {
	switch cc.ReferenceType {
	case campaigncall.ReferenceTypeCall:
		c, err := h.reqHandler.CallV1CallGet(ctx, cc.ReferenceID)
		switch {
		case isNotFound(err, commonoutline.ServiceNameCallManager):
			return campaigncall.ResultFail, nil

		case err != nil:
			return campaigncall.ResultNone, fmt.Errorf("could not get the call. campaigncall_id: %s, call_id: %s, err: %w", cc.ID, cc.ReferenceID, err)

		case c.Status != cmcall.StatusHangup:
			return campaigncall.ResultNone, nil
		}
		return calcCampaigncallResultByCallHangupReason(c.HangupReason), nil

	case campaigncall.ReferenceTypeFlow:
		af, err := h.reqHandler.FlowV1ActiveflowGet(ctx, cc.ActiveflowID)
		switch {
		case isNotFound(err, commonoutline.ServiceNameFlowManager):
			return campaigncall.ResultFail, nil

		case err != nil:
			return campaigncall.ResultNone, fmt.Errorf("could not get the activeflow. campaigncall_id: %s, activeflow_id: %s, err: %w", cc.ID, cc.ActiveflowID, err)

		case af.Status != fmactiveflow.StatusEnded && af.TMDelete == nil:
			return campaigncall.ResultNone, nil
		}
		return campaigncall.ResultSuccess, nil

	default:
		return campaigncall.ResultNone, nil
	}
}

// isNotFound reports whether err is the typed not found error of the given service.
func isNotFound(err error, service commonoutline.ServiceName) bool {
	var ve *cerrors.VoipbinError

	return stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound && ve.Domain == string(service)
}
