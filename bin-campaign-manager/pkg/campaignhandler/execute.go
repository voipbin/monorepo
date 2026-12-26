package campaignhandler

import (
	"context"
	"errors"
	"fmt"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-flow-manager/models/activeflow"

	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	amagent "monorepo/bin-agent-manager/models/agent"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-campaign-manager/models/campaign"
	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/models/outplan"
)

// errDestinationTypeNotSupported is returned for a destination of a call campaign that can not be called.
var errDestinationTypeNotSupported = errors.New("the destination type can not be called")

// isTargetRefusal reports whether a dial error concerns only the dialed target. Every other error can
// concern all targets of the campaign and stops its execution.
func isTargetRefusal(err error) bool {
	if errors.Is(err, errDestinationTypeNotSupported) {
		return true
	}

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Domain != string(commonoutline.ServiceNameCallManager) {
		return false
	}

	return ve.Reason == cmcall.ReasonDestinationNotWhitelisted || ve.Reason == cmcall.ReasonNoRouteAvailable
}

// Execute executes the campaign.
func (h *campaignHandler) Execute(ctx context.Context, id uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "Execute",
		"campaign_id": id,
	})

	promCampaignExecuteTotal.Inc()

	// get campaign. a stale cache would leave a restarted campaign without dialing
	c, err := h.getFromDB(ctx, id)
	if err != nil {
		log.Errorf("Could not get campaign. Stopping the campaign execution. campaign_id: %s, err: %v", id, err)
		if err := h.updateExecuteStop(ctx, id); err != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", err)
		}
		return
	}

	// check the campaign's status
	if c.Status != campaign.StatusRun {
		log.WithField("campaign", c).Infof("The campaign status is not run. Stopping the campaign execution. campaign_id: %s, status: %s", c.ID, c.Status)
		h.leaveExecution(ctx, id)
		return
	}

	// get outplan
	p, err := h.outplanHandler.Get(ctx, c.OutplanID)
	if err != nil {
		log.Errorf("Could not get outplan. Stopping the campaign execution. err: %v", err)

		if err := h.updateExecuteStop(ctx, id); err != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", err)
		}
		return
	}

	// get target
	target, err := h.getTarget(ctx, c, p)
	if err != nil {
		log.Errorf("Could not get outdial target. Stopping the campaign. err: %v", err)
		if err := h.updateExecuteStop(ctx, id); err != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", err)
		}
		return
	}

	if target == nil {
		// no more target left.
		if c.EndHandle == campaign.EndHandleStop {
			// a target in use is not available, but it may become retryable.
			h.executeWaitOrStop(ctx, c, p)
			return
		}

		// the endhandle is not stop. continue the campaign execution with 5 seconds of delay.
		// send a campaign execute request with 5 seconds of delay
		_ = h.reqHandler.CampaignV1CampaignExecute(ctx, id, 5000)
		return
	}

	// check the campaign is dial-able
	if !h.isDialable(ctx, c.ID, c.QueueID, c.ServiceLevel) {
		log.Debugf("Campaign is not dialable now.")

		// send an execute request with 5 seconds of delay
		if errExecute := h.reqHandler.CampaignV1CampaignExecute(ctx, id, 5000); errExecute != nil {
			log.Errorf("Could not execute the campaign. Stopping the campaign execution.")

			if errUpdate := h.updateExecuteStop(ctx, id); errUpdate != nil {
				log.Errorf("Could not stop the campaign execute. err: %v", errUpdate)
			}
		}
		return
	}

	// validate the target is dialable
	if !h.isDialableTarget(ctx, target, p.TryInterval) {
		// the campaign has dialble outdial targets.
		// but need to wait until the tryinterval.
		// send a campaign execute request with 5 seconds of delay
		_ = h.reqHandler.CampaignV1CampaignExecute(ctx, id, 5000)
		return
	}

	// get destination
	destination, destinationIndex, tryCount := h.getTargetDestination(ctx, target, p)
	if destination == nil {
		log.WithFields(logrus.Fields{
			"target":  target,
			"outplan": p,
		}).Error("Something went wrong. Could not get destination from the target. Stopping the campaign.")

		if err := h.updateExecuteStop(ctx, id); err != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", err)
		}
		return
	}

	var cc *campaigncall.Campaigncall
	switch c.Type {
	case campaign.TypeCall:
		cc, err = h.executeCall(ctx, c, p, target, destination, destinationIndex, tryCount)
	case campaign.TypeFlow:
		cc, err = h.executeFlow(ctx, c, p, target, destination, destinationIndex, tryCount)
	default:
		err = fmt.Errorf("unsupported campaign type. type: %s", c.Type)
	}
	switch {
	case err == nil:
		log.WithField("camapaigncall", cc).Debugf("Created a new campaigncall. campaigncall_id: %s", cc.ID)

	case isTargetRefusal(err):
		// only this target is refused. its attempt is recorded as failed, so go on with the next one.
		log.Infof("The dial was refused for this target. Continuing the campaign execution. outdialtarget_id: %s, err: %v", target.ID, err)

	default:
		log.Infof("Could not execute the campaign correctly. Stopping campaign execution. err: %v", err)
		if err := h.updateExecuteStop(ctx, id); err != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", err)
		}
		return
	}

	// send a campaignexecute request with 500ms delay
	if errExecute := h.reqHandler.CampaignV1CampaignExecute(ctx, id, 500); errExecute != nil {
		log.Infof("Could not send the campaign execution correctly. Stopping campaign execution. err: %v", err)
		if errStop := h.updateExecuteStop(ctx, id); errStop != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", errStop)
		}
		return
	}
}

// getTarget returns target for dialing
func (h *campaignHandler) getTarget(ctx context.Context, c *campaign.Campaign, p *outplan.Outplan) (*omoutdialtarget.OutdialTarget, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "getTarget",
		"campaign": c,
		"outplan":  p,
	})

	// get available outdial target
	targets, err := h.reqHandler.OutdialV1OutdialtargetGetsAvailable(
		ctx,
		c.OutdialID,
		p.MaxTryCount0,
		p.MaxTryCount1,
		p.MaxTryCount2,
		p.MaxTryCount3,
		p.MaxTryCount4,
		1,
	)
	if err != nil {
		log.Errorf("Could not get available outdial target. Stopping the campaign. err: %v", err)
		return nil, err
	}

	if len(targets) == 0 {
		return nil, nil
	}

	res := targets[0]
	return &res, nil
}

// executeWaitOrStop decides what to do when a campaign with the stop end handle has no available target.
// It keeps the execution alive while a campaigncall is ongoing, and ends the campaign only when nothing is left.
func (h *campaignHandler) executeWaitOrStop(ctx context.Context, c *campaign.Campaign, p *outplan.Outplan) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "executeWaitOrStop",
		"campaign_id": c.ID,
	})

	delay := 5000
	ccs, err := h.campaigncallHandler.ListOngoingByCampaignID(ctx, c.ID, h.util.TimeGetCurTime(), 1)
	switch {
	case err != nil:
		// unknown is not "none". try again later.
		log.Errorf("Could not get ongoing campaigncalls. err: %v", err)

	case len(ccs) == 0:
		// a call may have finished after the target lookup. its target is updated before the campaigncall
		// is marked done, so look up once more before stopping.
		target, errTarget := h.getTarget(ctx, c, p)
		if errTarget != nil {
			log.Infof("Could not look up the outdial target. Stopping the campaign execution. err: %v", errTarget)
			if errStop := h.updateExecuteStop(ctx, c.ID); errStop != nil {
				log.Errorf("Could not stop the campaign execute. err: %v", errStop)
			}
			return
		}
		if target == nil {
			log.Info("The campaign has no outdial target left and end handle is stop. Ending the campaign.")
			h.executeEnd(ctx, c)
			return
		}
		delay = 500
	}

	if errExecute := h.reqHandler.CampaignV1CampaignExecute(ctx, c.ID, delay); errExecute != nil {
		log.Errorf("Could not execute the campaign. Stopping the campaign execution. err: %v", errExecute)
		if errStop := h.updateExecuteStop(ctx, c.ID); errStop != nil {
			log.Errorf("Could not stop the campaign execute. err: %v", errStop)
		}
	}
}

// getDestination returns outdialtarget and target address.
// returns outdialtarget, destination, destinationindex, trycount, error
func (h *campaignHandler) isDialableTarget(ctx context.Context, target *omoutdialtarget.OutdialTarget, interval int) bool {

	// is the target never tried before
	if (target.TMCreate == nil && target.TMUpdate == nil) || (target.TMCreate != nil && target.TMUpdate != nil && target.TMCreate.Equal(*target.TMUpdate)) {
		return true
	}

	// the target is retry-able
	ts := time.Now().Add(-time.Duration(interval) * time.Millisecond).UTC()
	return target.TMUpdate != nil && !target.TMUpdate.After(ts)
}

// executeCall handles call type of campaigncall's exeucte.
// it checks campaign's available outdial target and make a call.
func (h *campaignHandler) executeCall(
	ctx context.Context,
	c *campaign.Campaign,
	p *outplan.Outplan,
	target *omoutdialtarget.OutdialTarget,
	destination *commonaddress.Address,
	destinationIndex int,
	tryCount int,
) (*campaigncall.Campaigncall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":              "executeCall",
		"campaign":          c,
		"outplan":           p,
		"target":            target,
		"destination":       destination,
		"destination_index": destinationIndex,
		"tryCount":          tryCount,
	})
	log.Debug("Execute executeCall.")

	// the call request dereferences the source
	if p.Source == nil {
		return nil, fmt.Errorf("the outplan has no source. outplan_id: %s", p.ID)
	}

	// create call_id
	callID := h.util.UUIDCreate()
	activeflowID := h.util.UUIDCreate()

	// create campaigncall
	cc, err := h.campaigncallHandler.Create(
		ctx,
		c.CustomerID,
		c.ID,
		c.OutplanID,
		c.OutdialID,
		target.ID,
		c.QueueID,

		activeflowID,
		c.FlowID,

		campaigncall.ReferenceTypeCall,
		callID,

		p.Source,
		destination,
		destinationIndex,
		tryCount,
	)
	if err != nil {
		log.Errorf("Could not create a campaign call. err: %v", err)
		return nil, err
	}
	log.WithField("campaigncall", cc).Debugf("Created a new campaign call. campaigncall_id: %s", cc.ID)

	// call-manager refuses other address types with an untyped error, so they are refused here.
	// the campaigncall exists already, so the attempt counts like every other.
	if destination.Type != commonaddress.TypeSIP && destination.Type != commonaddress.TypeTel {
		_, _ = h.campaigncallHandler.Done(ctx, cc.ID, campaigncall.ResultFail)
		return nil, fmt.Errorf("%w. type: %s", errDestinationTypeNotSupported, destination.Type)
	}

	// an outplan stored before the range validation can hold an unusable value. Dial with the default
	// for it instead of failing the call, so the campaign keeps running.
	dialTimeout := p.DialTimeout
	if !cmcall.IsValidDialTimeout(dialTimeout) {
		log.Warnf("The outplan has an out of range dial timeout. Using the default. outplan_id: %s, dial_timeout: %d", p.ID, dialTimeout)
		dialTimeout = 0
	}

	// create a call
	newCall, err := h.reqHandler.CallV1CallCreateWithID(
		ctx,
		callID,
		c.CustomerID,
		c.FlowID,
		activeflowID,
		uuid.Nil,
		p.Source,
		destination,
		uuid.Nil,
		false,
		false,
		"",
		nil,
		nil,
		dialTimeout,
	)
	if err != nil {
		// update camapaign call to fail
		_, _ = h.campaigncallHandler.Done(ctx, cc.ID, campaigncall.ResultFail)
		log.Errorf("Could not create a call. err: %v", err)
		return nil, err
	}
	log.WithField("call", newCall).Debugf("Created a new call for campaign call. call_id: %s", newCall.ID)

	return cc, nil
}

// executeFlow creates a new campaigncall for referencetype flow.
func (h *campaignHandler) executeFlow(
	ctx context.Context,
	c *campaign.Campaign,
	p *outplan.Outplan,
	target *omoutdialtarget.OutdialTarget,
	destination *commonaddress.Address,
	destinationIndex int,
	tryCount int,
) (*campaigncall.Campaigncall, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":              "executeFlow",
		"campaign":          c,
		"outplan":           p,
		"target":            target,
		"destination":       destination,
		"destination_index": destinationIndex,
		"tryCount":          tryCount,
	})
	log.Debug("Execute executeFlow.")

	// create activeflow_id
	activeflowID := h.util.UUIDCreate()

	// create a campaigncall
	tmpCC, err := h.campaigncallHandler.Create(
		ctx,
		c.CustomerID,
		c.ID,
		c.OutplanID,
		c.OutdialID,
		target.ID,
		c.QueueID,

		activeflowID,
		c.FlowID,

		campaigncall.ReferenceTypeFlow,
		uuid.Nil,

		p.Source,
		destination,
		destinationIndex,
		tryCount,
	)
	if err != nil {
		log.Errorf("Could not create a campaigncall. err: %v", err)
		return nil, err
	}
	log.WithField("campaigncall", tmpCC).Debugf("Created a new campaigncall. campaigncall_id: %s", tmpCC.ID)

	// update the campaigncall status to progressing
	cc, err := h.campaigncallHandler.Progressing(ctx, tmpCC.ID)
	if err != nil {
		log.Errorf("Could not update the campaigncall status to progressing. err: %v", err)

		_, _ = h.campaigncallHandler.Done(ctx, tmpCC.ID, campaigncall.ResultFail)
		return nil, err
	}

	// create a activeflow
	activeflow, err := h.reqHandler.FlowV1ActiveflowCreate(
		ctx,
		cc.ActiveflowID,
		c.CustomerID,
		cc.FlowID,
		activeflow.ReferenceTypeCampaign,
		cc.ID,
		uuid.Nil,
		nil,
		"",
		activeflow.WebhookMethodNone,
	)
	if err != nil {
		log.Errorf("Could not create an activeflow. err: %v", err)
		if _, errDone := h.campaigncallHandler.DoneIfOpen(ctx, cc, campaigncall.ResultFail); errDone != nil {
			log.Errorf("Could not finish the campaigncall as fail. campaigncall_id: %s, err: %v", cc.ID, errDone)
		}
		return nil, err
	}
	log.WithField("activeflow", activeflow).Debugf("Created a new activeflow. activeflow_id: %s", activeflow.ID)

	// execute the activeflow
	if errActiveflow := h.reqHandler.FlowV1ActiveflowExecute(ctx, activeflow.ID); errActiveflow != nil {
		log.Errorf("Could not execute the created activeflow. err: %s", errActiveflow)
		if _, errDone := h.campaigncallHandler.DoneIfOpen(ctx, cc, campaigncall.ResultFail); errDone != nil {
			log.Errorf("Could not finish the campaigncall as fail. campaigncall_id: %s, err: %v", cc.ID, errDone)
		}
		return nil, errActiveflow
	}

	return cc, nil
}

// isDialable returns true if a given campaign is dial-able
func (h *campaignHandler) isDialable(ctx context.Context, campaignID uuid.UUID, queueID uuid.UUID, serviceLevel int) bool {
	log := logrus.WithFields(logrus.Fields{
		"func":          "isDialable",
		"campaign_id":   campaignID,
		"queue_id":      queueID,
		"service_level": serviceLevel,
	})
	log.Debug("Checking the campaign is dial-able.")

	if queueID == uuid.Nil {
		// the campaign has no queue_id.
		return true
	}

	// get available agents
	filters := map[amagent.Field]any{
		amagent.FieldStatus: amagent.StatusAvailable,
	}
	agents, err := h.reqHandler.QueueV1QueueGetAgents(ctx, queueID, filters)
	if err != nil {
		log.Errorf("Could not get available agents. err: %v", err)
		return false
	}

	// get queuecall dialings
	dialings, err := h.campaigncallHandler.ListByCampaignIDAndStatus(ctx, campaignID, campaigncall.StatusDialing, "", 100)
	if err != nil {
		log.Errorf("Could not get campaigncalls. err: %v", err)
		return false
	}

	// calculate the capacity
	dialingLen := len(dialings)
	agentCapacity := (len(agents) * serviceLevel) / 100.0

	if agentCapacity <= dialingLen {
		// currerntly the campaign has enough number of dialings already
		log.Debugf("The campaign capacity is not enough. agent_capacity: %d, dialing_len: %d", agentCapacity, dialingLen)
		return false
	}
	log.Debugf("The campaign is dialable. agent_capacity: %d, dialing_len: %d", int(agentCapacity), dialingLen)

	return true
}

// getTargetDestination returns target destination
func (h *campaignHandler) getTargetDestination(ctx context.Context, target *omoutdialtarget.OutdialTarget, plan *outplan.Outplan) (*commonaddress.Address, int, int) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "getTargetDestination",
		"outdial_target": target,
		"outplan":        plan,
	})
	log.Debug("Getting destination address.")

	maxTryCounts := []int{
		plan.MaxTryCount0,
		plan.MaxTryCount1,
		plan.MaxTryCount2,
		plan.MaxTryCount3,
		plan.MaxTryCount4,
	}

	tryCounts := []int{
		target.TryCount0,
		target.TryCount1,
		target.TryCount2,
		target.TryCount3,
		target.TryCount4,
	}

	destinations := []*commonaddress.Address{
		target.Destination0,
		target.Destination1,
		target.Destination2,
		target.Destination3,
		target.Destination4,
	}

	for i, maxTryCount := range maxTryCounts {
		if destinations[i] == nil || destinations[i].Target == "" {
			continue
		}

		if tryCounts[i] >= maxTryCount {
			continue
		}

		return destinations[i], i, tryCounts[i] + 1
	}

	// should not reach to here.
	log.Errorf("Something went wrong. Could not find dial destination.")
	return nil, 0, 0
}
