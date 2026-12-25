package campaigncallhandler

import (
	"context"
	"errors"
	"fmt"

	cmcall "monorepo/bin-call-manager/models/call"

	"monorepo/bin-campaign-manager/models/campaigncall"

	"github.com/sirupsen/logrus"
)

// EventHandleActiveflowDeleted handles activeflow's deleted event.
func (h *campaigncallHandler) EventHandleActiveflowDeleted(ctx context.Context, cc *campaigncall.Campaigncall) error {
	_, err := h.DoneIfOpen(ctx, cc, campaigncall.ResultSuccess)
	return err
}

// EventHandleActiveflowEnded handles the end of the campaigncall's activeflow.
// success means that the flow ended. A finished and a failed flow can not be told apart.
// executed tells whether the flow ran at least one action.
func (h *campaigncallHandler) EventHandleActiveflowEnded(ctx context.Context, cc *campaigncall.Campaigncall, executed bool) error {
	changed, err := h.DoneIfOpen(ctx, cc, campaigncall.ResultSuccess)
	if err != nil || changed || !executed {
		return err
	}

	// somebody else finished or is finishing it. a failure can have been recorded although the flow ran: the
	// execute request errored, but flow-manager handled it. correct it, like the late success of a call.
	return h.correctToSuccess(ctx, cc)
}

// EventhandleReferenceCallHungup handles reference call's hangup.
func (h *campaigncallHandler) EventHandleReferenceCallHungup(ctx context.Context, c *cmcall.Call, cc *campaigncall.Campaigncall) (*campaigncall.Campaigncall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "EventhandleReferenceCallHungup",
		"campaigncall_id": cc.ID,
	})

	result := calcCampaigncallResultByCallHangupReason(c.HangupReason)

	// the campaigncall is already done. a second Done would repeat the webhook, the metric and the outdial target update.
	// the only legitimate second write is a late success after a recorded failure (the create request errored although
	// the call was created and answered): it corrects the result and the outdial target.
	if cc.Status == campaigncall.StatusDone && (cc.Result != campaigncall.ResultFail || result != campaigncall.ResultSuccess) {
		log.Infof("The campaigncall is already done. Skipping. campaigncall_id: %s, stored_result: %s, new_result: %s", cc.ID, cc.Result, result)
		return cc, nil
	}

	_, errDone := h.DoneIfOpen(ctx, cc, result)

	// the given campaigncall may be stale, so a success always tries the correction. it changes nothing
	// unless a failure is recorded.
	var errCorrect error
	if result == campaigncall.ResultSuccess {
		errCorrect = h.correctToSuccess(ctx, cc)
	}

	if err := errors.Join(errDone, errCorrect); err != nil {
		log.Errorf("Could not done the campaigncall. err: %v", err)
		return nil, err
	}

	res, err := h.Get(ctx, cc.ID)
	if err != nil {
		return nil, fmt.Errorf("could not get the campaigncall. campaigncall_id: %s, err: %w", cc.ID, err)
	}

	return res, nil
}

// calcCampaigncallResultByCallHangupReason returns the result of an ended call. A reason that is not known
// here is a failure: the campaigncall must not stay open.
func calcCampaigncallResultByCallHangupReason(reason cmcall.HangupReason) campaigncall.Result {
	if reason == cmcall.HangupReasonNormal {
		return campaigncall.ResultSuccess
	}

	return campaigncall.ResultFail
}
