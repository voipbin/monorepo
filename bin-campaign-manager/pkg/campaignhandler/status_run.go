package campaignhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
)

// maxRunAttempts bounds how often campaignRun reads again after another writer changed the campaign.
const maxRunAttempts = 3

// campaignRun verifies the given campaign for run.
// if every condition is ok, it sets the status to run and starts the campaign execution.
func (h *campaignHandler) campaignRun(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "campaignRun",
		"id":   id,
	})
	log.Debug("Updating the campaign status to run.")

	for range maxRunAttempts {
		// get campaign
		c, err := h.getFromDB(ctx, id)
		if err != nil {
			log.Errorf("Could not get campaign. err: %v", err)
			return nil, err
		}

		if c.TMDelete != nil {
			log.Infof("The campaign is deleted. campaign_id: %s", c.ID)
			return nil, errCampaignNotFound()
		}

		if c.Status == campaign.StatusRun {
			log.Infof("Already status run. campaign_id: %s", c.ID)
			return c, nil
		}

		// check the campaign resource is valid
		if !h.validateResources(ctx, c.ID, c.CustomerID, c.OutplanID, c.OutdialID, c.QueueID, c.NextCampaignID) {
			log.Errorf("The campaign resource is not valid.")
			return nil, fmt.Errorf("the campaign resource is not valid")
		}

		if c.Execute == campaign.ExecuteRun {
			// the execution loop is still running. it only needs the status back.
			resumed, errResume := h.db.CampaignUpdateResume(ctx, id)
			if errResume != nil {
				log.Errorf("Could not update campaign. err: %v", errResume)
				return nil, errResume
			}
			if !resumed {
				continue
			}

			res, errGet := h.getFromDB(ctx, id)
			if errGet != nil {
				log.Errorf("Could not get updated campaign info. err: %v", errGet)
				return nil, errGet
			}
			h.publishStatusRun(ctx, res)
			return res, nil
		}

		res, started, err := h.startExecution(ctx, id, []campaign.Status{campaign.StatusStop, campaign.StatusStopping})
		if err != nil {
			return nil, err
		}
		if started {
			return res, nil
		}
	}

	return nil, fmt.Errorf("the campaign changed while it was being started. campaign_id: %s", id)
}

// startExecution takes the execution of the campaign and sends the first execute request. started is false
// when the campaign was not in one of the from statuses with a stopped execution. A failure after the
// execution was taken releases it, so the campaign can be started again.
func (h *campaignHandler) startExecution(ctx context.Context, id uuid.UUID, from []campaign.Status) (*campaign.Campaign, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "startExecution",
		"campaign_id": id,
	})

	started, err := h.db.CampaignUpdateStart(ctx, id, from)
	if err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, false, err
	}
	if !started {
		return nil, false, nil
	}

	res, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		h.releaseExecution(ctx, id)
		return nil, false, err
	}
	h.publishStatusRun(ctx, res)

	// execute campaign handle with 1 second delay
	log.Debugf("Starting campaign execute.")
	if errExecute := h.reqHandler.CampaignV1CampaignExecute(ctx, id, 1000); errExecute != nil {
		log.Errorf("Could not execute the campaign correctly. Stopping the campaign. err: %v", errExecute)
		h.releaseExecution(ctx, id)
		return nil, false, errExecute
	}

	return res, true, nil
}

// releaseExecution stops a campaign whose execution loop does not run.
func (h *campaignHandler) releaseExecution(ctx context.Context, id uuid.UUID) {
	if err := h.updateExecuteStop(ctx, id); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":        "releaseExecution",
			"campaign_id": id,
		}).Errorf("Could not stop the campaign execute. err: %v", err)
	}
}

// publishStatusRun counts and publishes a campaign that was set to run.
func (h *campaignHandler) publishStatusRun(ctx context.Context, c *campaign.Campaign) {
	promCampaignStatusRunTotal.Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, c.CustomerID, campaign.EventTypeCampaignStatusRun, c)
}
