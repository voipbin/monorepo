package campaignhandler

import (
	"context"
	"fmt"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
)

// Bounds of one reconcile pass. Variables, so tests can use small values.
var (
	// reconcileMinAge keeps the pass away from campaigncalls whose call may not exist yet, and from
	// campaigns whose execution may still be about to stop.
	reconcileMinAge = 10 * time.Minute

	// The two time budgets together stay below the timeout of the schedule that requests the pass, and
	// are separate so slow lookups of the campaigncalls can not starve the stopping campaigns.
	reconcileRowsTimeout      = 60 * time.Second
	reconcileCampaignsTimeout = 30 * time.Second

	reconcilePageSize = uint64(100)
	reconcileLimit    = 500
)

// reconcileCursor is where the next pass of this process continues, so rows that stay open can not hide
// the rows behind them.
type reconcileCursor struct {
	tmCreate *time.Time
	id       uuid.UUID

	campaignToken string
}

// ReconcileCampaigncalls finishes the campaigncalls whose end was lost, and then stops the stopping
// campaigns that have nothing left. err is non-nil only when a list could not be read; every other failure
// is counted in the result.
func (h *campaignHandler) ReconcileCampaigncalls(ctx context.Context) (campaigncall.ReconcileResult, error) {
	res := campaigncall.ReconcileResult{}

	h.reconcileMu.Lock()
	defer h.reconcileMu.Unlock()

	cutoff := h.util.TimeNow().Add(-reconcileMinAge)

	errRows := h.reconcileRows(ctx, cutoff, &res)
	errCampaigns := h.reconcileStoppingCampaigns(ctx, cutoff, &res)
	if errRows != nil {
		return res, errRows
	}

	return res, errCampaigns
}

// reconcileRows finishes the open campaigncalls created before the cutoff, oldest first.
func (h *campaignHandler) reconcileRows(ctx context.Context, cutoff time.Time, res *campaigncall.ReconcileResult) error {
	log := logrus.WithField("func", "reconcileRows")

	pctx, cancel := context.WithTimeout(ctx, reconcileRowsTimeout)
	defer cancel()

	for res.Checked < reconcileLimit {
		if pctx.Err() != nil {
			// the time budget ran out at the end of a page
			res.Partial = true
			return nil
		}

		ccs, err := h.campaigncallHandler.ListOpen(pctx, h.reconcileCursor.tmCreate, h.reconcileCursor.id, cutoff, reconcilePageSize)
		if err != nil {
			return fmt.Errorf("could not list open campaigncalls. err: %w", err)
		}

		for _, cc := range ccs {
			if pctx.Err() != nil || res.Checked >= reconcileLimit {
				res.Partial = true
				return nil
			}

			res.Checked++
			h.reconcileCursor.tmCreate, h.reconcileCursor.id = cc.TMCreate, cc.ID

			finished, err := h.campaigncallHandler.Reconcile(pctx, cc, cutoff)
			switch {
			case err != nil:
				log.Errorf("Could not reconcile the campaigncall. campaigncall_id: %s, err: %v", cc.ID, err)
				promCampaigncallReconcileFailedTotal.Inc()
				res.Failed++

			case finished:
				log.Infof("Finished a campaigncall whose end was lost. campaigncall_id: %s", cc.ID)
				promCampaigncallReconcileFinishedTotal.Inc()
				res.Finished++

			default:
				res.Skipped++
			}
		}

		if uint64(len(ccs)) < reconcilePageSize {
			// the end of the list. start over next time.
			h.reconcileCursor.tmCreate, h.reconcileCursor.id = nil, uuid.Nil
			return nil
		}
	}

	res.Partial = true
	return nil
}

// reconcileStoppingCampaigns stops the stopping campaigns that have no ongoing campaigncall.
func (h *campaignHandler) reconcileStoppingCampaigns(ctx context.Context, cutoff time.Time, res *campaigncall.ReconcileResult) error {
	pctx, cancel := context.WithTimeout(ctx, reconcileCampaignsTimeout)
	defer cancel()

	filters := map[campaign.Field]any{
		campaign.FieldStatus:  campaign.StatusStopping,
		campaign.FieldDeleted: false,
	}

	for checked := 0; checked < reconcileLimit; {
		if pctx.Err() != nil {
			// the time budget ran out at the end of a page
			res.Partial = true
			return nil
		}

		cs, err := h.db.CampaignList(pctx, h.reconcileCursor.campaignToken, reconcilePageSize, filters)
		if err != nil {
			return fmt.Errorf("could not list stopping campaigns. err: %w", err)
		}

		for _, c := range cs {
			if pctx.Err() != nil || checked >= reconcileLimit {
				res.Partial = true
				return nil
			}

			checked++
			if c.TMCreate != nil {
				h.reconcileCursor.campaignToken = c.TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
			}
			h.reconcileStoppingCampaign(pctx, c, cutoff, res)
		}

		if uint64(len(cs)) < reconcilePageSize {
			h.reconcileCursor.campaignToken = ""
			return nil
		}
	}

	res.Partial = true
	return nil
}

// reconcileStoppingCampaign stops one stopping campaign if nothing is left of it.
func (h *campaignHandler) reconcileStoppingCampaign(ctx context.Context, c *campaign.Campaign, cutoff time.Time, res *campaigncall.ReconcileResult) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "reconcileStoppingCampaign",
		"campaign_id": c.ID,
	})

	ccs, err := h.campaigncallHandler.ListOngoingByCampaignID(ctx, c.ID, h.util.TimeGetCurTime(), 1)
	if err != nil {
		// unknown is not "none"
		log.Errorf("Could not get ongoing campaigncalls. err: %v", err)
		res.Failed++
		return
	}
	if len(ccs) > 0 {
		return
	}

	if c.Execute != campaign.ExecuteStop {
		// the execution stops it within seconds. if it did not change for long, the execution was lost.
		if c.TMUpdate == nil || !c.TMUpdate.Before(cutoff) {
			return
		}
		stopped, errUpdate := h.db.CampaignUpdateExecuteStopIfStopping(ctx, c.ID)
		if errUpdate != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", errUpdate)
			res.Failed++
			return
		}
		if !stopped {
			return
		}
	}

	tmp, err := h.campaignStopNow(ctx, c.ID, campaign.StatusStopping)
	if err != nil {
		log.Errorf("Could not stop the campaign. err: %v", err)
		res.Failed++
		return
	}
	if tmp.Status == campaign.StatusStop {
		log.Infof("Stopped a campaign that was left stopping. campaign_id: %s", c.ID)
		res.Stopped++
	}
}
