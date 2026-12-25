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

// Done updates the campaigncall status to done and update the outdialtarget's status depends on the result.
func (h *campaigncallHandler) Done(ctx context.Context, id uuid.UUID, result campaigncall.Result) (*campaigncall.Campaigncall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "Done",
		"campaigncall_id": id,
		"result":          result,
	})
	log.Debugf("Updating campaigncall status done. campagincall_id: %s, result: %s", id, result)

	// get the campaigncall for the outdial target id
	tmp, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get the campaigncall. err: %v", err)
		return nil, err
	}

	// update the outdial target before the campaigncall is marked done. The campaign execution relies on this
	// order: once it sees no ongoing campaigncall, every finished target is already updated.
	errTarget := h.updateDialtargetStatus(ctx, tmp.OutdialTargetID, result)

	// update campaigncall to done. this runs even if the target update failed.
	cc, err := h.updateStatusDone(ctx, id, result)
	if err != nil {
		log.Errorf("Could not update the campaigncall status to done. err: %v", err)
		return nil, err
	}
	promCampaigncallDoneTotal.WithLabelValues(string(result)).Inc()

	if errTarget != nil {
		return nil, errTarget
	}

	return cc, nil
}

// DoneIfOpen marks the campaigncall done unless it is done already, so concurrent callers finish it once.
// changed is true for the caller that finished it, even when a later step of that caller failed.
func (h *campaigncallHandler) DoneIfOpen(ctx context.Context, cc *campaigncall.Campaigncall, result campaigncall.Result) (bool, error) {
	changed, err := h.db.CampaigncallUpdateStatusDone(ctx, cc.ID, result)
	if err != nil {
		return false, fmt.Errorf("could not finish the campaigncall. campaigncall_id: %s, err: %w", cc.ID, err)
	}
	if !changed {
		return false, nil
	}

	return true, h.finished(ctx, cc, result)
}

// finished runs the side effects of a finish or a correction. Only the caller whose update changed the
// campaigncall may call it. The outdial target comes first: it must not depend on reading the campaigncall again.
func (h *campaigncallHandler) finished(ctx context.Context, cc *campaigncall.Campaigncall, result campaigncall.Result) error {
	errTarget := h.updateDialtargetStatus(ctx, cc.OutdialTargetID, result)
	promCampaigncallDoneTotal.WithLabelValues(string(result)).Inc()

	res, err := h.Get(ctx, cc.ID)
	if err != nil {
		return errors.Join(errTarget, err)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaigncall.EventTypeCampaigncallUpdated, res)

	return errTarget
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
