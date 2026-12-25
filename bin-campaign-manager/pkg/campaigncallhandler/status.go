package campaigncallhandler

import (
	"context"
	"errors"
	"fmt"

	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaigncall"
)

// Done finishes the campaigncall with the given result and returns it. A campaigncall that is finished
// already, or being finished, is returned as it is.
func (h *campaigncallHandler) Done(ctx context.Context, id uuid.UUID, result campaigncall.Result) (*campaigncall.Campaigncall, error) {
	// get the campaigncall for the outdial target id
	cc, err := h.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("could not get the campaigncall. campaigncall_id: %s, err: %w", id, err)
	}

	if _, errDone := h.DoneIfOpen(ctx, cc, result); errDone != nil {
		return nil, errDone
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("could not get the finished campaigncall. campaigncall_id: %s, err: %w", id, err)
	}

	return res, nil
}

// DoneIfOpen finishes the campaigncall unless somebody else did or does, so concurrent callers update the
// outdial target, publish the webhook and count the metric once. changed is true for the caller that
// claimed it, even when a later step of that caller failed.
func (h *campaigncallHandler) DoneIfOpen(ctx context.Context, cc *campaigncall.Campaigncall, result campaigncall.Result) (bool, error) {
	claimed, err := h.db.CampaigncallClaimResult(ctx, cc.ID, result)
	if err != nil {
		return false, fmt.Errorf("could not claim the campaigncall. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if !claimed {
		return false, nil
	}

	return true, h.finish(ctx, cc, result, false)
}

// finish completes a claimed campaigncall. The outdial target is updated before the campaigncall is marked
// done. The campaign execution relies on this order: once it sees no ongoing campaigncall, every finished
// target is already updated.
//
// With checkNewer the target is left alone when it has a newer campaigncall: it was released and dialed
// again, and this update would release it during the new call.
func (h *campaigncallHandler) finish(ctx context.Context, cc *campaigncall.Campaigncall, result campaigncall.Result, checkNewer bool) error {
	updateTarget := true
	if checkNewer && cc.TMCreate != nil {
		newer, err := h.db.CampaigncallExistsNewer(ctx, cc.OutdialTargetID, *cc.TMCreate)
		if err != nil {
			return fmt.Errorf("could not check newer campaigncalls. campaigncall_id: %s, err: %w", cc.ID, err)
		}
		updateTarget = !newer
	}

	var errTarget error
	if updateTarget {
		errTarget = h.updateDialtargetStatus(ctx, cc.OutdialTargetID, result)
	}

	// mark done. this runs even if the target update failed.
	done, err := h.db.CampaigncallUpdateStatusDone(ctx, cc.ID, result)
	if err != nil {
		return fmt.Errorf("could not mark the campaigncall done. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if !done && result != campaigncall.ResultSuccess {
		// a late success can have corrected the result meanwhile
		result = campaigncall.ResultSuccess
		done, err = h.db.CampaigncallUpdateStatusDone(ctx, cc.ID, result)
		if err != nil {
			return fmt.Errorf("could not mark the corrected campaigncall done. campaigncall_id: %s, err: %w", cc.ID, err)
		}
		if done && updateTarget {
			// the target update above must not be the last write
			errTarget = h.updateDialtargetStatus(ctx, cc.OutdialTargetID, result)
		}
	}
	if !done {
		return errTarget
	}

	return errors.Join(errTarget, h.publishDone(ctx, cc.ID, result))
}

// publishDone counts and publishes a finished campaigncall.
func (h *campaigncallHandler) publishDone(ctx context.Context, id uuid.UUID, result campaigncall.Result) error {
	promCampaigncallDoneTotal.WithLabelValues(string(result)).Inc()

	res, err := h.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("could not get the done campaigncall. campaigncall_id: %s, err: %w", id, err)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaigncall.EventTypeCampaigncallUpdated, res)

	return nil
}

// correctToSuccess records a success that arrives after a failure was recorded, although the dial worked.
// The row still being finished is tried first: a campaigncall only moves from open to done, so this order
// misses no row. It does nothing for any other campaigncall.
func (h *campaigncallHandler) correctToSuccess(ctx context.Context, cc *campaigncall.Campaigncall) error {
	open, err := h.db.CampaigncallUpdateResultSuccess(ctx, cc.ID, false)
	if err != nil {
		return fmt.Errorf("could not correct the campaigncall result. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if open {
		// whoever finishes the campaigncall publishes it
		return h.updateDialtargetStatus(ctx, cc.OutdialTargetID, campaigncall.ResultSuccess)
	}

	done, err := h.db.CampaigncallUpdateResultSuccess(ctx, cc.ID, true)
	if err != nil {
		return fmt.Errorf("could not correct the done campaigncall result. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if !done {
		return nil
	}

	errTarget := h.updateDialtargetStatus(ctx, cc.OutdialTargetID, campaigncall.ResultSuccess)

	return errors.Join(errTarget, h.publishDone(ctx, cc.ID, campaigncall.ResultSuccess))
}

// updateDialtargetStatus updates the outdialtarget's status depends on the campaigncall result.
func (h *campaigncallHandler) updateDialtargetStatus(ctx context.Context, outdialTargetID uuid.UUID, result campaigncall.Result) error {
	log := logrus.WithFields(logrus.Fields{
		"func":             "updateDialtargetStatus",
		"outdialtarget_id": outdialTargetID,
		"result":           result,
	})

	// calculate omoutdialtarget status
	otStatus, err := calcDialtargetStatus(result)
	if err != nil {
		log.Errorf("Could not calculate the dialtarget status. err: %v", err)
		return err
	}
	log.Debugf("Calculated dialtarget status. status: %s", otStatus)

	// send request to update outdial target
	ot, err := h.reqHandler.OutdialV1OutdialtargetUpdateStatus(ctx, outdialTargetID, otStatus)
	if err != nil {
		log.Errorf("Could not update the outdialtarget status correctly. status: %s, err: %v", otStatus, err)
		return err
	}
	log.WithField("otdialtarget", ot).Debugf("Updated outdial target status. status: %s", otStatus)

	return nil
}

// Progressing updates the campaigncall status to progressing and update the outdialtarget's status depends on the result.
func (h *campaigncallHandler) Progressing(ctx context.Context, id uuid.UUID) (*campaigncall.Campaigncall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "Progress",
		"campaigncall_id": id,
	})
	log.Debug("Updating campaigncall status progress.")

	// update campaigncall to done
	cc, err := h.updateStatus(ctx, id, campaigncall.StatusProgressing)
	if err != nil {
		log.Errorf("Could not update the campaigncall status to done. err: %v", err)
		return nil, err
	}

	return cc, nil
}

// calcDialtargetStatus returns calculated omoutdialtarget status based on campaigncall result
func calcDialtargetStatus(result campaigncall.Result) (omoutdialtarget.Status, error) {

	mapStatus := map[campaigncall.Result]omoutdialtarget.Status{
		campaigncall.ResultNone:    omoutdialtarget.StatusIdle,
		campaigncall.ResultSuccess: omoutdialtarget.StatusDone,
		campaigncall.ResultFail:    omoutdialtarget.StatusIdle,
	}

	res, ok := mapStatus[result]
	if !ok {
		return omoutdialtarget.StatusIdle, fmt.Errorf("status not found")
	}

	return res, nil
}
