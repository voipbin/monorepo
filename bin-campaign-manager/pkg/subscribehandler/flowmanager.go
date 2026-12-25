package subscribehandler

import (
	"context"
	"encoding/json"

	"monorepo/bin-common-handler/models/sock"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaigncall"
)

// processEventFMActiveflowDeleted handles the flow-manager's activeflow_deleted event.
func (h *subscribeHandler) processEventFMActiveflowDeleted(ctx context.Context, m *sock.Event) error {
	log := logrus.WithFields(logrus.Fields{
		"func":  "processEventFMActiveflowDeleted",
		"event": m,
	})

	c := fmactiveflow.Activeflow{}
	if err := json.Unmarshal([]byte(m.Data), &c); err != nil {
		log.Errorf("Could not unmarshal the data. err: %v", err)
		return err
	}

	h.finishFlowCampaigncall(ctx, c.ID, func(cc *campaigncall.Campaigncall) error {
		return h.campaigncallHandler.EventHandleActiveflowDeleted(ctx, cc)
	})

	return nil
}

// processEventFMActiveflowUpdated handles the flow-manager's activeflow_updated event.
// Only the end of an activeflow which a campaign started is of interest.
func (h *subscribeHandler) processEventFMActiveflowUpdated(ctx context.Context, m *sock.Event) error {
	log := logrus.WithFields(logrus.Fields{
		"func": "processEventFMActiveflowUpdated",
	})

	c := fmactiveflow.Activeflow{}
	if err := json.Unmarshal([]byte(m.Data), &c); err != nil {
		log.Errorf("Could not unmarshal the data. err: %v", err)
		return err
	}

	// flow-manager publishes this event for every step of every activeflow. drop it before any query.
	if c.Status != fmactiveflow.StatusEnded || c.ReferenceType != fmactiveflow.ReferenceTypeCampaign {
		return nil
	}

	h.finishFlowCampaigncall(ctx, c.ID, func(cc *campaigncall.Campaigncall) error {
		return h.campaigncallHandler.EventHandleActiveflowEnded(ctx, cc, c.ExecuteCount > 0)
	})

	return nil
}

// finishFlowCampaigncall finishes the flow campaigncall of the activeflow and stops its campaign if nothing is left.
func (h *subscribeHandler) finishFlowCampaigncall(ctx context.Context, activeflowID uuid.UUID, finish func(cc *campaigncall.Campaigncall) error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "finishFlowCampaigncall",
		"activeflow_id": activeflowID,
	})

	// the lookup is by the activeflow id: an on_complete_flow activeflow has the same reference but another id.
	cc, err := h.campaigncallHandler.GetByActiveflowID(ctx, activeflowID)
	if err != nil {
		// campaigncall does not exist.
		return
	}

	if cc.ReferenceType != campaigncall.ReferenceTypeFlow {
		// a call campaigncall is finished by the call hangup.
		return
	}

	if errFinish := finish(cc); errFinish != nil {
		log.Errorf("Could not finish the campaigncall. campaigncall_id: %s, err: %v", cc.ID, errFinish)
	}

	// check the campaign even if the campaigncall was done already.
	if errEvent := h.campaignHandler.EventHandleActiveflowFinished(ctx, cc.CampaignID); errEvent != nil {
		log.Errorf("Could not stop the campaign. campaign_id: %s, err: %v", cc.CampaignID, errEvent)
	}
}
