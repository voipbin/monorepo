package campaignhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
)

// maxCampaignChainLength bounds the reads of one walk along next_campaign_id.
const maxCampaignChainLength = 1000

// errCampaignChainLoop is returned when following next_campaign_id comes back to a visited campaign.
var errCampaignChainLoop = stderrors.New("the next campaign chain loops")

// executeEnd ends a campaign that has no contact left to dial and no ongoing campaigncall, and starts its
// next campaign. A campaign whose contact list can not be confirmed stops without starting anything.
func (h *campaignHandler) executeEnd(ctx context.Context, c *campaign.Campaign) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "executeEnd",
		"campaign_id": c.ID,
	})

	// a deleted contact list also has no target left, so it is checked after the target lookup
	if !h.isOutdialInUse(ctx, c) {
		h.releaseExecution(ctx, c.ID)
		return
	}

	ended, err := h.db.CampaignUpdateEnd(ctx, c.ID, c.OutdialID)
	if err != nil {
		log.Errorf("Could not end the campaign. err: %v", err)
		h.releaseExecution(ctx, c.ID)
		return
	}
	if !ended {
		// stopped by the customer, or changed during the check
		h.leaveExecution(ctx, c.ID)
		return
	}
	promCampaignStatusStopTotal.Inc()

	res, err := h.getFromDB(ctx, c.ID)
	if err != nil {
		log.Errorf("Could not get the ended campaign. The next campaign is not started. err: %v", err)
		h.publishEnd(ctx, c)
		return
	}
	h.publishEnd(ctx, res)

	h.startNextCampaign(ctx, res)
}

// publishEnd publishes the stop webhook of a campaign that ended. The campaign may have been started
// again since, so the event carries the state of the end.
func (h *campaignHandler) publishEnd(ctx context.Context, c *campaign.Campaign) {
	ended := *c
	ended.Status = campaign.StatusStop
	ended.Execute = campaign.ExecuteStop
	h.notifyHandler.PublishWebhookEvent(ctx, ended.CustomerID, campaign.EventTypeCampaignStatusStop, &ended)
}

// isOutdialInUse returns true when the campaign has a contact list that can be read and is not deleted.
func (h *campaignHandler) isOutdialInUse(ctx context.Context, c *campaign.Campaign) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":        "isOutdialInUse",
		"campaign_id": c.ID,
		"outdial_id":  c.OutdialID,
	})

	if c.OutdialID == uuid.Nil {
		log.Info("The campaign has no outdial.")
		return false
	}

	od, err := h.reqHandler.OutdialV1OutdialGet(ctx, c.OutdialID)
	if err != nil {
		log.Errorf("Could not get the outdial. err: %v", err)
		return false
	}

	if od.TMDelete != nil {
		log.Info("The outdial is deleted.")
		return false
	}

	return true
}

// leaveExecution ends the execution loop of a campaign that is not to run. When the campaign runs again in
// the meantime the loop goes on.
func (h *campaignHandler) leaveExecution(ctx context.Context, id uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "leaveExecution",
		"campaign_id": id,
	})

	released, err := h.db.CampaignUpdateExecuteStopIfNotRun(ctx, id)
	switch {
	case err != nil:
		// unknown. the next execution tries again.
		log.Errorf("Could not stop the campaign execute. err: %v", err)

	case released:
		if h.isStoppable(ctx, id) {
			if _, errStop := h.campaignStopNow(ctx, id, campaign.StatusStopping); errStop != nil {
				log.Errorf("Could not stop the campaign. err: %v", errStop)
			}
		}
		return

	default:
		c, errGet := h.getFromDB(ctx, id)
		if errGet != nil {
			log.Errorf("Could not get campaign. err: %v", errGet)
		} else if c.Status != campaign.StatusRun || c.Execute != campaign.ExecuteRun {
			return
		}
	}

	if errExecute := h.reqHandler.CampaignV1CampaignExecute(ctx, id, 5000); errExecute != nil {
		log.Errorf("Could not execute the campaign. Stopping the campaign execution. err: %v", errExecute)
		h.releaseExecution(ctx, id)
	}
}

// startNextCampaign starts the next campaign of a campaign that ended normally. It is tried once: whatever
// keeps the next campaign from starting is logged.
func (h *campaignHandler) startNextCampaign(ctx context.Context, prev *campaign.Campaign) {
	nextID := prev.NextCampaignID
	if nextID == uuid.Nil {
		return
	}

	log := logrus.WithFields(logrus.Fields{
		"func":             "startNextCampaign",
		"campaign_id":      prev.ID,
		"next_campaign_id": nextID,
	})

	if err := h.validateCampaignChain(ctx, prev.ID, prev.CustomerID, nextID); err != nil {
		log.Errorf("Not starting the next campaign. err: %v", err)
		return
	}

	next, err := h.getFromDB(ctx, nextID)
	if err != nil {
		log.Errorf("Not starting the next campaign. Could not get it. err: %v", err)
		return
	}

	switch {
	case next.CustomerID != prev.CustomerID, next.TMDelete != nil:
		log.Info("Not starting the next campaign. It is not available.")
		return

	case next.Status != campaign.StatusStop || next.Execute == campaign.ExecuteRun:
		log.Infof("Not starting the next campaign. It is not stopped. status: %s, execute: %s", next.Status, next.Execute)
		return

	case !h.validateResources(ctx, next.ID, next.CustomerID, next.OutplanID, next.OutdialID, next.QueueID, next.NextCampaignID):
		log.Info("Not starting the next campaign. Its resources are not valid.")
		return
	}

	_, started, err := h.startExecution(ctx, next.ID, []campaign.Status{campaign.StatusStop})
	switch {
	case err != nil:
		log.Errorf("Could not start the next campaign. err: %v", err)

	case !started:
		log.Info("Not starting the next campaign. It was started or deleted in the meantime.")

	default:
		log.Info("Started the next campaign.")
	}
}

// validateCampaignChain follows next_campaign_id from nextID, the next campaign of the campaign id. It
// returns errCampaignChainLoop when a campaign comes up twice. The walk ends where the chain can not go
// on: an empty id, or a campaign that is missing, deleted or of another customer.
func (h *campaignHandler) validateCampaignChain(ctx context.Context, id uuid.UUID, customerID uuid.UUID, nextID uuid.UUID) error {
	visited := map[uuid.UUID]bool{id: true}

	for cur := nextID; cur != uuid.Nil; {
		if visited[cur] {
			return errCampaignChainLoop
		}
		if len(visited) > maxCampaignChainLength {
			return fmt.Errorf("the next campaign chain is longer than %d campaigns", maxCampaignChainLength)
		}
		visited[cur] = true

		c, err := h.db.CampaignGetFromDB(ctx, cur)
		switch {
		case stderrors.Is(err, dbhandler.ErrNotFound):
			return nil

		case err != nil:
			return fmt.Errorf("could not get the campaign. campaign_id: %s, err: %w", cur, err)

		case c.TMDelete != nil || c.CustomerID != customerID:
			return nil
		}
		cur = c.NextCampaignID
	}

	return nil
}

// validateNextCampaignSave verifies the next campaign of the campaign id before it is saved. A campaign
// that is missing, deleted or of another customer is refused with one and the same error.
func (h *campaignHandler) validateNextCampaignSave(ctx context.Context, id uuid.UUID, customerID uuid.UUID, nextID uuid.UUID) error {
	if nextID == uuid.Nil {
		return nil
	}

	errLoop := cerrors.InvalidArgument(
		commonoutline.ServiceNameCampaignManager,
		"CAMPAIGN_CHAIN_LOOP",
		"The next campaign leads back to a campaign of the same chain.",
	)
	if nextID == id {
		return errLoop
	}

	if !h.isValidNextCampaignID(ctx, nextID, customerID) {
		return fmt.Errorf("could not pass the resource validation")
	}

	err := h.validateCampaignChain(ctx, id, customerID, nextID)
	if stderrors.Is(err, errCampaignChainLoop) {
		return errLoop.Wrap(err)
	}

	return err
}
