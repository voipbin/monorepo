package aicallhandler

import (
	"context"
	"fmt"

	commonservice "monorepo/bin-common-handler/models/service"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-ai-manager/models/aicall"
)

// ServiceStart is start a new aicall service.
func (h *aicallHandler) ServiceStart(
	ctx context.Context,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceType aicall.ReferenceType,
	referenceID uuid.UUID,
	durationSec int,
) (*commonservice.Service, error) {

	switch referenceType {
	case aicall.ReferenceTypeCall:
		return h.serviceStartReferenceTypeCall(ctx, assistanceType, assistanceID, activeflowID, referenceID, durationSec)

	case aicall.ReferenceTypeConversation:
		return h.serviceStartReferenceTypeConversation(ctx, assistanceType, assistanceID, activeflowID, referenceID)

	default:
		return nil, fmt.Errorf("unsupported reference type. reference_type: %s", referenceType)
	}
}

// serviceStartReferenceTypeCall is start a new aicall for call reference type.
func (h *aicallHandler) serviceStartReferenceTypeCall(
	ctx context.Context,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceID uuid.UUID,
	durationSec int,
) (*commonservice.Service, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "serviceStartReferenceTypeCall",
		"assistance_type": assistanceType,
		"assistance_id":   assistanceID,
		"activeflow_id":   activeflowID,
		"reference_id":    referenceID,
	})

	cc, err := h.Start(ctx, uuid.Nil, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeCall, referenceID)
	if err != nil {
		log.Errorf("Could not start aicall. err: %v", err)
		return nil, fmt.Errorf("could not start aicall. err: %v", err) //nolint:errorlint // opaque on purpose: %w would turn the 500 from listenhandler.errorResponse into a typed 404
	}
	log.WithField("aicall_id", cc.ID).Debugf("Started aicall. aicall_id: %s", cc.ID)

	h.scheduleTalkTimeout(ctx, cc.ID, durationSec)

	actions := []fmaction.Action{
		{
			ID:   h.utilHandler.UUIDCreate(),
			Type: fmaction.TypeConfbridgeJoin,
			Option: fmaction.ConvertOption(fmaction.OptionConfbridgeJoin{
				ConfbridgeID: cc.ConfbridgeID,
			}),
		},
	}

	res := &commonservice.Service{
		ID:          cc.ID,
		Type:        commonservice.TypeAIcall,
		PushActions: actions,
	}

	return res, nil
}

// serviceStartReferenceTypeConversation is start a new aicall for conversation reference type.
func (h *aicallHandler) serviceStartReferenceTypeConversation(
	ctx context.Context,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
	referenceID uuid.UUID,
) (*commonservice.Service, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "serviceStartReferenceTypeConversation",
		"assistance_type": assistanceType,
		"assistance_id":   assistanceID,
		"activeflow_id":   activeflowID,
		"reference_id":    referenceID,
	})

	cc, err := h.Start(ctx, uuid.Nil, assistanceType, assistanceID, activeflowID, aicall.ReferenceTypeConversation, referenceID)
	if err != nil {
		log.Errorf("Could not start aicall. err: %v", err)
		return nil, fmt.Errorf("could not start aicall. err: %v", err) //nolint:errorlint // opaque on purpose: %w would turn the 500 from listenhandler.errorResponse into a typed 404
	}
	log.WithField("aicall_id", cc.ID).Debugf("Started aicall. aicall_id: %s", cc.ID)

	res := &commonservice.Service{
		ID:   cc.ID,
		Type: commonservice.TypeAIcall,
		PushActions: []fmaction.Action{
			{
				// Note: Using the same action ID as the service ID here.
				// This is required because we need to continue/unblock the flow later using the AIcall's ID.
				ID:     cc.ID,
				Type:   fmaction.TypeBlock,
				Option: fmaction.ConvertOption(fmaction.OptionBlock{}),
			},
		},
	}

	return res, nil
}

func (h *aicallHandler) ServiceStartTypeTask(
	ctx context.Context,
	assistanceType aicall.AssistanceType,
	assistanceID uuid.UUID,
	activeflowID uuid.UUID,
) (*commonservice.Service, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "ServiceStartTypeTask",
		"assistance_type": assistanceType,
		"assistance_id":   assistanceID,
		"activeflow_id":   activeflowID,
	})

	cc, err := h.StartTask(ctx, assistanceType, assistanceID, activeflowID)
	if err != nil {
		log.Errorf("Could not start aicall. err: %v", err)
		return nil, fmt.Errorf("could not start aicall. err: %v", err) //nolint:errorlint // opaque on purpose: %w would turn the 500 from listenhandler.errorResponse into a typed 404
	}
	log.WithField("aicall_id", cc.ID).Debugf("Started aicall. aicall_id: %s", cc.ID)

	res := &commonservice.Service{
		ID:   cc.ID,
		Type: commonservice.TypeAIcall,
		PushActions: []fmaction.Action{
			{
				// Note: Using the same action ID as the service ID here.
				// This is required because we need to continue/unblock the flow later using the AIcall's ID.
				ID:     cc.ID,
				Type:   fmaction.TypeBlock,
				Option: fmaction.ConvertOption(fmaction.OptionBlock{}),
			},
		},
	}

	return res, nil
}

func (h *aicallHandler) serviceStop(ctx context.Context, c *aicall.AIcall) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "serviceStop",
		"aicall_id": c.ID,
	})
	log.Debugf("Stopping the aicall service.")

	tmp, err := h.ProcessTerminate(ctx, c.ID)
	if err != nil {
		return fmt.Errorf("could not start terminating the aicall. err: %w", err)
	}
	log.WithField("aicall_id", tmp.ID).Debugf("Stopped the aicall service successfully.")

	return nil
}

// talkDurationSec returns the effective ai_talk duration in seconds: a value of 0 or less (not set)
// is the default, and a value above the maximum is limited to it. The maximum and the default are
// both maxTalkDurationSec.
func talkDurationSec(durationSec int) int {
	if durationSec <= 0 || durationSec > maxTalkDurationSec {
		return maxTalkDurationSec
	}
	return durationSec
}

// scheduleTalkTimeout enqueues the delayed termination of a voice aicall. When it arrives the aicall
// is ended like a normal end and the flow moves to the next action; if the aicall has ended before,
// it does nothing. The enqueue is best effort: a failure is logged and the call runs without the
// time limit, like the task aicall timeout.
func (h *aicallHandler) scheduleTalkTimeout(ctx context.Context, aicallID uuid.UUID, durationSec int) {
	log := logrus.WithFields(logrus.Fields{
		"func":      "scheduleTalkTimeout",
		"aicall_id": aicallID,
	})

	// seconds are limited first and only then converted to milliseconds
	sec := talkDurationSec(durationSec)
	delay := sec * 1000
	if err := h.reqHandler.AIV1AIcallTerminateWithDelay(ctx, aicallID, delay); err != nil {
		log.Errorf("Could not schedule the talk time limit. The call runs without it. duration_sec: %d, err: %v", sec, err)
		return
	}
	log.Debugf("Scheduled the talk time limit. duration_sec: %d", sec)
}
