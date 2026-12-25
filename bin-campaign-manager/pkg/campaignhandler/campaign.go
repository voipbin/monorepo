package campaignhandler

import (
	"context"
	stderrors "errors"
	"fmt"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmflow "monorepo/bin-flow-manager/models/flow"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
)

// Create creates a new campaign
func (h *campaignHandler) Create(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	campaignType campaign.Type,
	name string,
	detail string,

	actions []fmaction.Action,
	serviceLevel int,
	endHandle campaign.EndHandle,

	outplanID uuid.UUID,
	outdialID uuid.UUID,
	queueID uuid.UUID,
	nextCampaignID uuid.UUID,
) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Create",
		"customer_id": customerID,
	})

	if id == uuid.Nil {
		id = h.util.UUIDCreate()
	}

	// validate
	if errNext := h.validateNextCampaignSave(ctx, id, customerID, nextCampaignID); errNext != nil {
		log.Errorf("Could not pass the next campaign validation. next_campaign_id: %s, err: %v", nextCampaignID, errNext)
		return nil, errNext
	}

	if !h.validateResources(ctx, id, customerID, outplanID, outdialID, queueID, nextCampaignID) {
		log.Errorf("Could not pass the resource validation. outplan_id: %s, outdial: %s, queue_id: %s, next_campaign_id: %s", outplanID, outdialID, queueID, nextCampaignID)
		return nil, fmt.Errorf("could not pass the resource validation")
	}

	// create a flow actions
	flowActions, err := h.createFlowActions(ctx, actions, queueID)
	if err != nil {
		log.Errorf("Could not create a flowaction. err: %v", err)
		return nil, err
	}

	// create a flow
	f, err := h.reqHandler.FlowV1FlowCreate(ctx, customerID, fmflow.TypeCampaign, "", "", flowActions, uuid.Nil, true)
	if err != nil {
		log.Errorf("Could not create a flow. err: %v", err)
		return nil, err
	}
	log.WithField("flow", f).Debugf("Created a flow for campaign. flow_id: %s", f.ID)

	t := &campaign.Campaign{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		Type:           campaignType,
		Name:           name,
		Detail:         detail,
		Status:         campaign.StatusStop,
		Execute:        campaign.ExecuteStop,
		ServiceLevel:   serviceLevel,
		EndHandle:      endHandle,
		FlowID:         f.ID,
		Actions:        actions,
		OutplanID:      outplanID,
		OutdialID:      outdialID,
		QueueID:        queueID,
		NextCampaignID: nextCampaignID,
	}
	log.WithField("campaign", t).Debug("Creating a new campaign.")

	if errCreate := h.db.CampaignCreate(ctx, t); errCreate != nil {
		log.Errorf("Could not create the campaign. err: %v", errCreate)

		// no campaign row owns the flow. remove it so it does not count against the customer's flow cap.
		if _, errDelete := h.reqHandler.FlowV1FlowDelete(ctx, f.ID); errDelete != nil {
			log.WithField("flow_id", f.ID).Errorf("Could not delete the flow of the failed campaign. err: %v", errDelete)
		}
		return nil, errCreate
	}

	res, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get created campaign. err: %v", err)
		return nil, err
	}
	promCampaignCreateTotal.Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignCreated, res)

	log.WithField("campaign", res).Debugf("Created a new campaign. campaign_id: %s", res.ID)

	// update resource
	if !h.updateReferencedResources(ctx, res) {
		log.Errorf("Could not update the resources info.")
		return nil, fmt.Errorf("could not update the resources info")
	}

	return res, nil
}

// Delete deletes the campaign
func (h *campaignHandler) Delete(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Delete",
		"campaign_id": id,
	})
	log.Debugf("Deleting a campaign. campaign_id: %s", id)

	c, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	if c.Status != campaign.StatusStop {
		log.Errorf("The campaign is not stop. status: %s", c.Status)
		return nil, errCampaignNotStopped()
	}
	log.WithField("campaign", c).Debugf("Deleting.")

	deleted, errDelete := h.db.CampaignDelete(ctx, id)
	if errDelete != nil {
		log.Errorf("Could not delete campaign. err: %v", errDelete)
		return nil, errDelete
	}
	if !deleted {
		log.Errorf("The campaign was started before it could be deleted.")
		return nil, errCampaignNotStopped()
	}

	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get deleted campaign. err: %v", err)
		return nil, err
	}
	log.WithField("campaign", res).Debugf("Deleted campaign. campaign_id: %s", res.ID)
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignDeleted, res)

	// delete flow
	f, err := h.reqHandler.FlowV1FlowDelete(ctx, res.FlowID)
	if err != nil {
		// we got an error here, but we've deleted the campaign already.
		// just write the log and a metric; do not fail the campaign delete over
		// a best-effort cleanup step. reason distinguishes a benign idempotent
		// re-delete (flow already gone) from a real failure that leaves the flow
		// orphaned and counting against bin-flow-manager's per-customer hard cap.
		//
		// NOTE: this classification relies on bin-flow-manager's flow-delete path
		// still returning a bare 404 (which surfaces here as the sentinel
		// requesthandler.ErrNotFound) rather than a typed *cerrors.VoipbinError.
		// If that path is ever migrated to the typed-error envelope, this check
		// needs to switch to stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound,
		// since VoipbinError doesn't implement Is() against this sentinel.
		reason := "error"
		if stderrors.Is(err, requesthandler.ErrNotFound) {
			reason = "not_found"
		}
		promCampaignFlowDeleteFailedTotal.WithLabelValues(reason).Inc()
		log.WithFields(logrus.Fields{
			"flow_id":     res.FlowID,
			"customer_id": res.CustomerID,
			"reason":      reason,
		}).Errorf("Could not delete the flow. err: %v", err)
	} else {
		log.WithField("flow", f).Debugf("Deleted campaign flow. flow_id: %s", f.ID)
	}

	return res, nil
}

// errCampaignNotStopped is the refusal of a delete of a campaign that is not stopped.
func errCampaignNotStopped() error {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameCampaignManager, "CAMPAIGN_NOT_STOPPED", "The campaign must be stopped before it can be deleted.")
}

// Get returns campaign.
//
// When the underlying DB layer returns dbhandler.ErrNotFound, Get returns a
// typed *cerrors.VoipbinError (Status=NotFound) so the api-manager edge can
// recover the upstream domain/reason via errors.As.
func (h *campaignHandler) Get(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Get",
		"campaign_id": id,
	})
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, campaignGetError(err)
	}

	return res, nil
}

// getFromDB returns the campaign from the database, without the cache, with the errors of Get.
func (h *campaignHandler) getFromDB(ctx context.Context, id uuid.UUID) (*campaign.Campaign, error) {
	res, err := h.db.CampaignGetFromDB(ctx, id)
	if err != nil {
		return nil, campaignGetError(err)
	}

	return res, nil
}

// campaignGetError types the not found error of a campaign read.
func campaignGetError(err error) error {
	if stderrors.Is(err, dbhandler.ErrNotFound) {
		return errCampaignNotFound().Wrap(err)
	}

	return err
}

// errCampaignNotFound is the answer for a campaign that does not exist.
func errCampaignNotFound() *cerrors.VoipbinError {
	return cerrors.NotFound(
		commonoutline.ServiceNameCampaignManager,
		"CAMPAIGN_NOT_FOUND",
		"The campaign was not found.",
	)
}

// List returns list of campaigns with filters
func (h *campaignHandler) List(ctx context.Context, token string, limit uint64, filters map[campaign.Field]any) ([]*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "List",
		"token":   token,
		"limit":   limit,
		"filters": filters,
	})
	log.Debug("Getting campaigns with filters.")

	res, err := h.db.CampaignList(ctx, token, limit, filters)
	if err != nil {
		log.Errorf("Could not get campaigns. err: %v", err)
		return nil, err
	}

	return res, nil
}

// ListByCustomerID returns list of campaigns
func (h *campaignHandler) ListByCustomerID(ctx context.Context, customerID uuid.UUID, token string, limit uint64) ([]*campaign.Campaign, error) {
	log := logrus.WithFields(
		logrus.Fields{
			"func":        "GetsByCustomerID",
			"customer_id": customerID,
			"token":       token,
			"limit":       limit,
		})
	log.Debug("Getting campaigns.")

	res, err := h.db.CampaignListByCustomerID(ctx, customerID, token, limit)
	if err != nil {
		log.Errorf("Could not get campaigns. err: %v", err)
		return nil, err
	}

	return res, nil
}

// UpdateBasicInfo updates campaign's basic info
func (h *campaignHandler) UpdateBasicInfo(
	ctx context.Context,
	id uuid.UUID,
	name *string,
	detail *string,
	campaignType *campaign.Type,
	serviceLevel *int,
	endHandle *campaign.EndHandle,
) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "UpdateBasicInfo",
		"id":            id,
		"name":          name,
		"detail":        detail,
		"type":          campaignType,
		"service_level": serviceLevel,
		"end_handle":    endHandle,
	})
	log.Debug("Updating campaign basic info.")

	fields := map[campaign.Field]any{}
	if name != nil {
		fields[campaign.FieldName] = *name
	}
	if detail != nil {
		fields[campaign.FieldDetail] = *detail
	}
	if campaignType != nil {
		fields[campaign.FieldType] = *campaignType
	}
	if serviceLevel != nil {
		fields[campaign.FieldServiceLevel] = *serviceLevel
	}
	if endHandle != nil {
		fields[campaign.FieldEndHandle] = *endHandle
	}

	if len(fields) == 0 {
		return h.Get(ctx, id)
	}

	if err := h.db.CampaignUpdate(ctx, id, fields); err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, err
	}

	// get updated campaign
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignUpdated, res)

	return res, nil
}

// UpdateResourceInfo updates campaign's resource info
func (h *campaignHandler) UpdateResourceInfo(
	ctx context.Context,
	id uuid.UUID,
	outplanID uuid.UUID,
	outdialID uuid.UUID,
	queueID uuid.UUID,
	nextCampaignID uuid.UUID,
) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":             "UpdateResourceInfo",
		"campaign_id":      id,
		"outplan_id":       outplanID,
		"outdial_id":       outdialID,
		"queue_id":         queueID,
		"next_campaign_id": nextCampaignID,
	})
	log.Debug("Updating campaign resource info.")

	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	if errNext := h.validateNextCampaignSave(ctx, id, c.CustomerID, nextCampaignID); errNext != nil {
		log.Errorf("Could not pass the next campaign validation. next_campaign_id: %s, err: %v", nextCampaignID, errNext)
		return nil, errNext
	}

	if !h.validateResources(ctx, id, c.CustomerID, outplanID, outdialID, queueID, nextCampaignID) {
		log.Errorf("Could not pass the resource validation. outplan_id: %s, outdial_id: %s, queue_id: %s, nex_campaign_id: %s",
			outplanID, outdialID, queueID, nextCampaignID)
		return nil, fmt.Errorf("could not pass the resource validation")
	}

	if err := h.db.CampaignUpdateResourceInfo(ctx, id, outplanID, outdialID, queueID, nextCampaignID); err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, err
	}

	actions, err := h.createFlowActions(ctx, c.Actions, queueID)
	if err != nil {
		log.Errorf("Could not create a flow actions. err: %v", err)
		return nil, err
	}

	// update flow
	f, err := h.reqHandler.FlowV1FlowUpdateActions(ctx, c.FlowID, actions)
	if err != nil {
		log.Errorf("Could not update the flow. err: %v", err)
		return nil, err
	}
	log.WithField("flow", f).Debugf("Updated flow. campaign_id: %s, flow_id: %s", id, f.ID)

	// get updated campaign
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignUpdated, res)

	// update resources
	if !h.updateReferencedResources(ctx, res) {
		log.Errorf("Could not update the resources")
		return nil, fmt.Errorf("could not update the resources")
	}

	return res, nil
}

// UpdateNextCampaignID updates campaign's next_campaign_id info
func (h *campaignHandler) UpdateNextCampaignID(ctx context.Context, id, nextCampaignID uuid.UUID) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":             "UpdateResourceInfo",
		"id":               id,
		"next_campaign_id": nextCampaignID,
	})
	log.Debug("Updating campaign next_campaign_id info.")

	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	if errNext := h.validateNextCampaignSave(ctx, id, c.CustomerID, nextCampaignID); errNext != nil {
		log.Errorf("Could not pass the next campaign validation. next_campaign_id: %s, err: %v", nextCampaignID, errNext)
		return nil, errNext
	}

	if err := h.db.CampaignUpdateNextCampaignID(ctx, id, nextCampaignID); err != nil {
		log.Errorf("Could not update campaign. err: %v", err)
		return nil, err
	}

	// get updated campaign
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignUpdated, res)

	return res, nil
}

// UpdateServiceLevel updates campaign's service_level
func (h *campaignHandler) UpdateServiceLevel(ctx context.Context, id uuid.UUID, serviceLevel int) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "UpdateServiceLevel",
		"id":            id,
		"service_level": serviceLevel,
	})
	log.Debug("Updating campaign service_level.")

	if err := h.db.CampaignUpdateServiceLevel(ctx, id, serviceLevel); err != nil {
		log.Errorf("Could not update campaign service_level. err: %v", err)
		return nil, err
	}

	// get updated info
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignUpdated, res)

	return res, nil
}

// UpdateActions updates campaign's actions
func (h *campaignHandler) UpdateActions(ctx context.Context, id uuid.UUID, actions []fmaction.Action) (*campaign.Campaign, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "UpdateActions",
		"id":      id,
		"actions": actions,
	})
	log.Debug("Updating campaign actions.")

	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. err: %v", err)
		return nil, err
	}

	// generate flow actions
	tmpActions, err := h.createFlowActions(ctx, actions, c.QueueID)
	if err != nil {
		log.Errorf("Could not generate actions. err: %v", err)
		return nil, err
	}

	// update flow
	f, err := h.reqHandler.FlowV1FlowUpdateActions(ctx, c.FlowID, tmpActions)
	if err != nil {
		log.Errorf("Could not update the actions. err: %v", err)
		return nil, err
	}
	log.WithField("flow", f).Debugf("Updated actions. flow_id: %s", f.ID)

	// update campaign's actions
	if err := h.db.CampaignUpdateActions(ctx, id, actions); err != nil {
		log.Errorf("Could not update campaign service_level. err: %v", err)
		return nil, err
	}

	// get updated info
	res, err := h.db.CampaignGet(ctx, id)
	if err != nil {
		log.Errorf("Could not get updated campaign info. err: %v", err)
		return nil, err
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, campaign.EventTypeCampaignUpdated, res)

	return res, nil
}

// createFlowActions creates actions for campaign
func (h *campaignHandler) createFlowActions(ctx context.Context, actions []fmaction.Action, queueID uuid.UUID) ([]fmaction.Action, error) {

	flowActions := actions
	if queueID == uuid.Nil {
		return flowActions, nil
	}

	action := fmaction.Action{
		Type: fmaction.TypeQueueJoin,
		Option: fmaction.ConvertOption(fmaction.OptionQueueJoin{
			QueueID: queueID,
		}),
	}
	flowActions = append(flowActions, action)

	return flowActions, nil
}

// updateExecuteStop updates the campaign execute to stop.
// and it checks the campaign's stop-able then stops the campaign if it stop-able.
// otherwise, stopping the campaign.
func (h *campaignHandler) updateExecuteStop(ctx context.Context, id uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "updateExecuteStop",
		"campaign_id": id,
	})
	log.Debug("Updating campaign execute.")

	if err := h.db.CampaignUpdateExecute(ctx, id, campaign.ExecuteStop); err != nil {
		log.Errorf("Could not stop the campaign execute. err: %v", err)
		return err
	}

	// update campaign to stop
	c, err := h.campaignStop(ctx, id)
	if err != nil {
		log.Errorf("Could not stopping the campaign. err: %v", err)
		return err
	}
	log.WithField("campaign", c).Debugf("Stopping the campaign. campaign_id: %s", id)

	return nil
}

func (h *campaignHandler) validateResources(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	outplanID uuid.UUID,
	outdialID uuid.UUID,
	queueID uuid.UUID,
	nextCampaignID uuid.UUID,
) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":             "validateResources",
		"id":               id,
		"customer_id":      customerID,
		"outplan_id":       outplanID,
		"outdial_id":       outdialID,
		"queue_id":         queueID,
		"next_campaign_id": nextCampaignID,
	})

	// outplan id
	if !h.isValidOutplanID(ctx, outplanID, customerID) {
		log.Debugf("The outplan id is not valid. outplan_id: %s", outplanID)
		return false
	}

	// outdial id
	if !h.isValidOutdialID(ctx, outdialID, id, customerID) {
		log.Debugf("The outdial id is not valid. outplan_id: %s", outplanID)
		return false
	}

	// queue id
	if !h.isValidQueueID(ctx, queueID, customerID) {
		log.Debugf("The queue id is not valid. queue_id: %s", queueID)
		return false
	}

	// next campaign id
	if !h.isValidNextCampaignID(ctx, nextCampaignID, customerID) {
		log.Debugf("The next campaign id is not valid. next_campaign_id: %s", nextCampaignID)
		return false
	}

	return true
}

// isValidOutdialID returns true if the given outdial id is valid
func (h *campaignHandler) isValidOutdialID(ctx context.Context, outdialID uuid.UUID, campaignID uuid.UUID, customerID uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":        "isValidOutdialID",
		"campaign_id": campaignID,
		"outdial_id":  outdialID,
		"customer_id": customerID,
	})

	if outdialID == uuid.Nil {
		// no outdial id has given. nothing to verify.
		return true
	}

	// get outdial
	od, err := h.reqHandler.OutdialV1OutdialGet(ctx, outdialID)
	if err != nil {
		log.Errorf("Could not get outdial info. err: %v", err)
		return false
	}
	log.WithField("outdial", od).Debugf("Checking outdial info. outdial_id: %s", od.ID)

	if od.CustomerID != customerID {
		log.Debugf("The customer id does not match. customer_id: %s", od.CustomerID)
		return false
	}

	if od.CampaignID != uuid.Nil && od.CampaignID != campaignID {
		log.Debugf("The outdial is used by other campaign already. campaign_id: %s", od.CampaignID)
		return false
	}

	if od.TMDelete != nil {
		log.Debugf("The outdial is already deleted.")
		return false
	}

	return true
}

// isValidOutplanID returns true if the outplan id is valid.
func (h *campaignHandler) isValidOutplanID(ctx context.Context, outplanID uuid.UUID, customerID uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":        "isValidOutplanID",
		"outplan_id":  outplanID,
		"customer_id": customerID,
	})

	if outplanID == uuid.Nil {
		return true
	}

	// get outplan
	op, err := h.outplanHandler.Get(ctx, outplanID)
	if err != nil {
		log.Errorf("Could not get outdial info. err: %v", err)
		return false
	}
	log.WithField("outplan", op).Debugf("Checking outdial info. outplan_id: %s", op.ID)

	if op.CustomerID != customerID {
		log.Debugf("The customer id does not match. customer_id: %s", op.CustomerID)
		return false
	}

	if op.TMDelete != nil {
		log.Debugf("The outdial is already deleted.")
		return false
	}

	return true
}

// isValidQueueID returns true if the queue id is valid for queue id.
func (h *campaignHandler) isValidQueueID(ctx context.Context, queueID uuid.UUID, customerID uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":        "isValidQueueID",
		"queue_id":    queueID,
		"customer_id": customerID,
	})

	if queueID == uuid.Nil {
		return true
	}

	// get queue
	q, err := h.reqHandler.QueueV1QueueGet(ctx, queueID)
	if err != nil {
		log.Errorf("Could not get outdial info. err: %v", err)
		return false
	}
	log.WithField("queue", q).Debugf("Checking outdial info. queue_id: %s", q.ID)

	if q.CustomerID != customerID {
		log.Debugf("The customer id does not match. customer_id: %s", q.CustomerID)
		return false
	}

	if q.TMDelete != nil {
		log.Debugf("The queue is already deleted.")
		return false
	}

	return true
}

// isValidNextCampaignID returns true if the given campaign id is valid for next campaign id
func (h *campaignHandler) isValidNextCampaignID(ctx context.Context, nextCampaignID uuid.UUID, customerID uuid.UUID) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":             "isValidNextCampaignID",
		"next_campaign_id": nextCampaignID,
		"customer_id":      customerID,
	})

	if nextCampaignID == uuid.Nil {
		return true
	}

	c, err := h.Get(ctx, nextCampaignID)
	if err != nil {
		log.Errorf("Could not get campaign info. err: %v", err)
		return false
	}
	log.WithField("campaign", c).Debugf("Checking campaign info. campaign_id: %s", c.ID)

	if c.CustomerID != customerID {
		log.Debugf("The customer id does not match. customer_id: %s", c.CustomerID)
		return false
	}

	if c.TMDelete != nil {
		log.Debugf("The campaign is already deleted.")
		return false
	}

	return true
}

// updateReferencedResources updates the referenced resources.
// campaign has referenced resources which has to be updated if the campaign info updated.
// this function updates the referenced resource info
// TODO: maybe in the future, this function will be removed because the referenced resource will listen the
// campaign's update notification to updates their resources info.
func (h *campaignHandler) updateReferencedResources(
	ctx context.Context,
	c *campaign.Campaign,
) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":     "updateReferencedResources",
		"campaign": c,
	})

	// outdial id
	if c.OutdialID != uuid.Nil {
		_, errUpdate := h.reqHandler.OutdialV1OutdialUpdateCampaignID(ctx, c.OutdialID, c.ID)
		if errUpdate != nil {
			log.Errorf("Could not update the campaign id to the outdial. err: %v", errUpdate)
			return false
		}
	}

	return true
}
