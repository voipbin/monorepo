package callhandler

import (
	"context"
	"fmt"
	"strings"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmverification "monorepo/bin-flow-manager/models/verification"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-call-manager/models/dtmf"
)

// digitsReceived handles DTMF Received event
// The pressed key is never logged: it can be a part of a verification code or of a phone number.
func (h *callHandler) digitsReceived(ctx context.Context, cn *channel.Channel, digit string, duration int, pressed *time.Time) error {
	log := logrus.WithFields(logrus.Fields{
		"func":     "digitsReceived",
		"channel":  cn,
		"duration": duration,
	})

	c, err := h.db.CallGetByChannelID(ctx, cn.ID)
	if err != nil {
		log.Infof("The channel is not call type.")
		return nil //nolint:nilerr // any lookup failure, not only not-found, is logged and the DTMF event is ignored
	}
	log.WithField("call", c).Debug("Found call info.")

	log = log.WithFields(
		logrus.Fields{
			"call_id": c.ID,
		},
	)

	verificationResult := h.digitVerification(ctx, c, digit, pressed)
	h.digitNotifyDTMFEvent(ctx, c, digit, duration, verificationResult)
	if verificationResult != nil {
		// the key belongs to the verification of the caller: it is not written to the variables and no action uses it.
		return nil
	}

	switch c.Action.Type {
	case fmaction.TypeDigitsReceive:

		digits := fmt.Sprintf("${%s}%s", variableCallDigits, digit)
		variables := map[string]string{
			variableCallDigits: digits,
		}
		if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, c.ActiveflowID, variables); errSet != nil {
			log.Errorf("Could not set DTMF. err: %v", err)
			return nil //nolint:nilerr // the failure is logged and the DTMF event is dropped, not retried
		}

		var option fmaction.OptionDigitsReceive
		if errParse := fmaction.ParseOption(c.Action.Option, &option); errParse != nil {
			return errors.Wrapf(errParse, "could not parse the option. action: %v, err: %v", c.Action, errParse)
		}

		condition, err := h.checkDigitsCondition(ctx, c.ActiveflowID, &option)
		if err != nil {
			log.Errorf("Could not validate the digits. err: %v", err)
			return nil
		}

		if !condition {
			log.Debug("The digit received not finished yet. Waiting next digit.")
			return nil
		}

		if errNext := h.reqHandler.CallV1CallActionNext(ctx, c.ID, false); errNext != nil {
			log.Errorf("Could not get next action. err: %v", errNext)
			_, _ = h.HangingUp(ctx, c.ID, call.HangupReasonNormal)
		}

		return nil

	case fmaction.TypeTalk:
		// overwrite dtmf receive cache.
		// we are setting the dtmf here even it is not dtmf receive action.
		// this is needed, because if the user press the dtmf in the prior of dtmf receive(i.e play action),
		// the user exepects pressed dtmf could be collected in the dtmf received action in next.
		variables := map[string]string{
			variableCallDigits: digit,
		}
		if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, c.ActiveflowID, variables); errSet != nil {
			log.Errorf("Could not set DTMF. err: %v", err)
		}

		var option fmaction.OptionTalk
		if errParse := fmaction.ParseOption(c.Action.Option, &option); errParse != nil {
			return errors.Wrapf(errParse, "could not parse the option. action: %v, err: %v", c.Action, errParse)
		}

		// send next action request
		if option.DigitsHandle == fmaction.OptionTalkDigitsHandleNext {
			log.Debugf("Digits handle is next. Moving to the next. digits_handle: %s", option.DigitsHandle)
			if errNext := h.reqHandler.CallV1CallActionNext(ctx, c.ID, true); errNext != nil {
				log.Errorf("Could not get next action. err: %v", errNext)
				_, _ = h.HangingUp(ctx, c.ID, call.HangupReasonNormal)
			}
		}

		return nil

	default:
		log.WithField("action_type", c.Action.Type).Debug("The current action is not dtmf receive.")

		// overwrite dtmf receive cache.
		// we are setting the dtmf here even it is not dtmf receive action.
		// this is needed, because if the user press the dtmf in the prior of dtmf receive(i.e play action),
		// the user exepects pressed dtmf could be collected in the dtmf received action in next.
		variables := map[string]string{
			variableCallDigits: digit,
		}
		if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, c.ActiveflowID, variables); errSet != nil {
			log.Errorf("Could not set DTMF. err: %v", err)
		}

		return nil
	}
}

// DigitsGet returns received dtmfs
func (h *callHandler) DigitsGet(ctx context.Context, id uuid.UUID) (string, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "DigitsGet",
		"call_id": id,
	})

	// get call
	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return "", err
	}

	vars, err := h.reqHandler.FlowV1VariableGet(ctx, c.ActiveflowID)
	if err != nil {
		log.Errorf("Could not get variables. err: %v", err)
		return "", err
	}

	// check finish condition
	res := vars.Variables[variableCallDigits]

	return res, nil
}

// DigitsSet sets the dtmfs
func (h *callHandler) DigitsSet(ctx context.Context, id uuid.UUID, digits string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "DigitsSet",
		"call_id": id,
	})

	// get call
	c, err := h.Get(ctx, id)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return err
	}

	variables := map[string]string{
		variableCallDigits: digits,
	}
	if errSet := h.reqHandler.FlowV1VariableSetVariable(ctx, c.ActiveflowID, variables); errSet != nil {
		log.Errorf("Could not set DTMF. err: %v", err)
		return errSet
	}

	return nil
}

// checkDigitsCondition checks the received digits with option
func (h *callHandler) checkDigitsCondition(ctx context.Context, variableID uuid.UUID, option *fmaction.OptionDigitsReceive) (bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "checkDigitsCondition",
		"variable_id": variableID,
		"option":      option,
	})

	vars, err := h.reqHandler.FlowV1VariableGet(ctx, variableID)
	if err != nil {
		log.Errorf("Could not get activeflow variable. err: %v", err)
		return false, err
	}

	digits := vars.Variables[variableCallDigits]
	if option.Length > 0 && len(digits) >= option.Length {
		// matched length
		log.Debugf("Length matched. len: %d", option.Length)
		return true, nil
	}

	l := len(digits)
	for i := 0; i < l; i++ {
		if strings.Contains(option.Key, string(digits[i])) {
			log.Debugf("Key matched. key: %s", option.Key)
			return true, nil
		}
	}

	return false, nil
}

// digitVerification passes a key of an AI talk to the verification of the caller. It returns nil when the key is a
// normal key. When it can not be known whether a verification waits for the key, the key is consumed without an
// outcome, so that a code does not reach the variables or the AI.
func (h *callHandler) digitVerification(ctx context.Context, c *call.Call, digit string, pressed *time.Time) *fmverification.AIResult {
	log := logrus.WithFields(logrus.Fields{"func": "digitVerification", "call_id": c.ID})

	// an AI talk runs as the join of a confbridge of the AI.
	if c.Action.Type != fmaction.TypeConfbridgeJoin {
		return nil
	}
	unknown := &fmverification.AIResult{Consumed: true}

	var option fmaction.OptionConfbridgeJoin
	if errParse := fmaction.ParseOption(c.Action.Option, &option); errParse != nil {
		log.Errorf("Could not parse the option. err: %v", errParse)
		return unknown
	}
	cb, err := h.confbridgeHandler.Get(ctx, option.ConfbridgeID)
	if err != nil {
		log.Errorf("Could not get the confbridge. err: %v", err)
		return unknown
	}
	if cb.ReferenceType != confbridge.ReferenceTypeAI {
		return nil
	}

	res, err := h.reqHandler.FlowV1VerificationDigit(ctx, c.CustomerID, c.ID, digit, pressed)
	if errors.Is(err, requesthandler.ErrNotFound) {
		// flow-manager has no verification route (an older version during a deploy): no verification waits.
		return nil
	}
	if err != nil {
		log.Errorf("Could not pass the key to the verification. err: %v", err)
		return unknown
	}
	if !res.Consumed {
		return nil
	}

	return res
}

func (h *callHandler) digitNotifyDTMFEvent(ctx context.Context, c *call.Call, digits string, duration int, verificationResult *fmverification.AIResult) {
	id := h.utilHandler.UUIDCreate()
	e := &dtmf.DTMF{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: c.CustomerID,
		},

		CallID:   c.ID,
		Digit:    digits,
		Duration: duration,

		Verification: verificationResult,

		TMCreate: h.utilHandler.TimeNow(),
	}

	h.notifyHandler.PublishEvent(ctx, dtmf.EventTypeDTMFReceived, e)
}
