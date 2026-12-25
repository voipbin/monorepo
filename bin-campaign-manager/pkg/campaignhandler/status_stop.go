package campaignhandler

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
)

// UpdateStatusStopping updates the campaign's status to the stopping.
// it checks the condition for status update and returns updated campaign and error
func (h *campaignHandler) UpdateStatus(ctx context.Context, id uuid.UUID, status campaign.Status) (*campaign.Campaign, error) {
	switch status {
	case campaign.StatusRun:
		return h.campaignRun(ctx, id)
	case campaign.StatusStop:
		return h.campaignStop(ctx, id)

	default:
		return nil, fmt.Errorf("unsupported status. status: %s", status)
	}
}

// UpdateStatusStopping updates the campaign's status to the stopping.
// it checks the condition for status update and returns updated campaign and error
func (h *campaignHandler) campaignStop(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "campaignStop",
		"id":   id,
	})
	log.Debug("Updating the campaign status to stopping.")

	var res *campaign.Campaign
	var err error
	if h.isStoppable(ctx, id) {
		log.Debugf("The campaign is stoppable. Stop now. campaign_id: %s", id)
		res, err = h.campaignStopNow(ctx, id)
		if err == nil && res.Status == campaign.StatusRun {
			// the execution was started again since the check. the request still stands.
			res, err = h.campaignStopping(ctx, id)
		}
	} else {
		res, err = h.campaignStopping(ctx, id)
	}
	if err != nil {
		log.Errorf("Could not stop the campaign. err: %v", err)
		return nil, err
	}

	return res, nil
}

// campaignStopping updates the campaign's status to the stopping.
// it checks the condition for status update and returns updated campaign and error
func (h *campaignHandler) campaignStopping(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "campaignStopping",
		"id":   id,
	})
	log.Debug("Updating the campaign status to stopping.")

	// get campaign
	c, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	if c.Status == campaign.StatusStop || c.Status == campaign.StatusStopping {
		log.Infof("Status is already stop or stopping. campaign_id: %s, status: %s", c.ID, c.Status)
		return c, nil
	}

	// Set status stopping
	// the write applies to a running campaign only: the last campaigncall can finish and stop the campaign
	// between the stoppable check and here, and a later event would not stop it again.
	changed, err := h.db.CampaignUpdateStatusStopping(ctx, id)
	if err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, err
	}

	// get updated campaign
	res, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	if !changed {
		return res, nil
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignStatusStopping, res)

	return res, nil
}

// campaignStopNow updates the status of a campaign, whose execution is stopped, to stop.
// from limits the statuses it stops from; without it a running or stopping campaign is stopped.
// Only the caller that changed the status publishes the webhook and counts the metric.
func (h *campaignHandler) campaignStopNow(ctx context.Context, id uuid.UUID, from ...campaign.Status) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func": "campaignStopNow",
		"id":   id,
	})
	log.Debug("Updating the campaign status to stop now.")

	// get campaign
	c, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	if c.Status == campaign.StatusStop {
		// already stopped.
		return c, nil
	}

	// Set status stop
	if len(from) == 0 {
		from = []campaign.Status{campaign.StatusRun, campaign.StatusStopping}
	}
	changed, err := h.db.CampaignUpdateStatusStop(ctx, id, from)
	if err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, err
	}

	// get updated campaign
	res, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	if !changed {
		return res, nil
	}
	promCampaignStatusStopTotal.Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignStatusStop, res)

	return res, nil
}

// isStoppable returns true if the campaign is stoppable
func (h *campaignHandler) isStoppable(ctx context.Context, id uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":        "isStopable",
		"campaign_id": id,
	})

	// get campaign
	c, err := h.getFromDB(ctx, id)
	if err != nil {
		// could not get campaign info.
		log.Errorf("Could not get campaign. err: %v", err)
		return false
	}

	if c.Execute != campaign.ExecuteStop {
		// campaign exeuction is still running.
		return false
	}

	// get campaign calls
	ccs, err := h.campaigncallHandler.ListOngoingByCampaignID(ctx, c.ID, h.util.TimeGetCurTime(), 1)
	if err != nil {
		log.Errorf("Could not get ongoing campaigncalls. err: %s", err)
	}

	if len(ccs) > 0 {
		return false
	}

	return true
}
