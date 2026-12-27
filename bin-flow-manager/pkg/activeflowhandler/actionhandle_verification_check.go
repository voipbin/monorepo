package activeflowhandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// actionHandleVerificationCheck handles action verification_check: it goes on to the next action when the visitor is
// verified, and moves to pending_target_id when a code is waiting (an expired code is waiting too: sms_verification
// fails it) or when the conversation has failed (the failure is kept, so sms_verification fails every message at
// once, with no number asked again), or to none_target_id when neither is. The state is read first, so a verified
// visitor goes on whatever else is stored. It sends nothing and never writes the store. An error is returned only
// when the run could be neither ended nor moved: the caller then stops the activeflow, so a visitor who is not
// verified never reaches the next action. When the state or the failure can not be read, the visitor is not verified
// and goes to none_target_id; the failure is read again by sms_verification and the reserve of a code, so no code is
// sent to a conversation that has failed.
func (h *activeflowHandler) actionHandleVerificationCheck(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleVerificationCheck",
		"activeflow_id": af.ID,
	})

	option := verificationOptionCopy(af.CurrentAction.Option)
	if errValidate := action.ValidateVerificationCheck(option, af.CurrentAction.ID); errValidate != nil {
		log.Errorf("The verification_check option is not valid. err: %v", errValidate)
		promVerificationCheckTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	var opt action.OptionVerificationCheck
	if errOpt := smsCodeParseOption(option, &opt); errOpt != nil {
		log.Errorf("Could not parse the verification_check option. err: %v", errOpt)
		promVerificationCheckTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	// the store is read only for a webchat conversation of the customer. Anything else is not verified.
	if _, reason := h.smsCodeResolveConversation(ctx, log, af); reason != "" {
		return h.verificationCheckGo(ctx, log, af, opt.NoneTargetID, verificationOutcomeNone)
	}

	email := verification.Method(opt.Method) == verification.MethodEmail

	state, errPg := h.verificationCheckState(ctx, af.ReferenceID, email)
	if errPg != nil {
		// not knowing the state is not verified, which never lets a visitor pass.
		log.Errorf("Could not get the verification state. err: %v", errPg)
		return h.verificationCheckGo(ctx, log, af, opt.NoneTargetID, verificationOutcomeError)
	}

	switch state {
	case verification.StateVerified:
		promVerificationCheckTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		return nil

	case verification.StatePending:
		return h.verificationCheckGo(ctx, log, af, opt.PendingTargetID, verificationOutcomePending)
	}

	// no state: the conversation has failed before when its failure is kept (the failure drops the state).
	failureGet := h.db.VerificationFailureGet
	if email {
		failureGet = h.db.VerificationEmailFailureGet
	}
	failed, errFailed := failureGet(ctx, af.ReferenceID)
	if errFailed != nil {
		log.Errorf("Could not get the failure of the conversation. err: %v", errFailed)
		return h.verificationCheckGo(ctx, log, af, opt.NoneTargetID, verificationOutcomeError)
	}
	if failed != "" {
		return h.verificationCheckGo(ctx, log, af, opt.PendingTargetID, verificationOutcomeFailed)
	}

	return h.verificationCheckGo(ctx, log, af, opt.NoneTargetID, verificationOutcomeNone)
}

// verificationCheckState returns the state of the verification of the method.
func (h *activeflowHandler) verificationCheckState(ctx context.Context, conversationID uuid.UUID, email bool) (verification.State, error) {
	if email {
		pg, err := h.db.VerificationEmailProgressGet(ctx, conversationID, smsCodeNow().UTC())
		if err != nil {
			return verification.StateNone, err
		}
		logredact.RegisterEmail(pg.PendingEmail, pg.Email)
		return pg.State, nil
	}

	pg, err := h.db.VerificationProgressGet(ctx, conversationID, smsCodeNow().UTC())
	if err != nil {
		return verification.StateNone, err
	}
	return pg.State, nil
}

// verificationCheckGo moves the run to the target. When the target can not be found the run ends.
func (h *activeflowHandler) verificationCheckGo(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, targetID uuid.UUID, outcome string) error {
	promVerificationCheckTotal.WithLabelValues(outcome).Inc()

	moved, err := h.verificationGoToTarget(ctx, log, af, targetID, nil)
	if err != nil || moved {
		return err
	}

	return h.verificationCloseRound(ctx, log, af)
}

// actionHandlePhoneNumberCollect handles action phone_number_collect: a text of the visitor that is a phone number is
// written to the variable voipbin.collect.phone_number and the activeflow goes on; any other text gets a prompt and the
// run ends. An error is returned only when the gate could not be closed.
func (h *activeflowHandler) actionHandlePhoneNumberCollect(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandlePhoneNumberCollect",
		"activeflow_id": af.ID,
	})

	if errValidate := action.ValidatePhoneNumberCollect(af.CurrentAction.Option); errValidate != nil {
		log.Errorf("The phone_number_collect option is not valid. err: %v", errValidate)
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	var opt action.OptionPhoneNumberCollect
	if errOpt := smsCodeParseOption(af.CurrentAction.Option, &opt); errOpt != nil {
		log.Errorf("Could not parse the phone_number_collect option. err: %v", errOpt)
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}
	var prompts action.OptionPhoneNumberCollectPrompts
	if opt.Prompts != nil {
		prompts = *opt.Prompts
	}

	// a conversation that is not a webchat conversation of the customer gets no text and no number.
	if _, reason := h.smsCodeResolveConversation(ctx, log, af); reason != "" {
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeIgnored).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	text, errText := h.verificationGetText(ctx, af)
	if errText != nil {
		log.Errorf("Could not read the text of the visitor. err: %v", errText)
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return errText
	}

	shape, phone := verificationClassifyPhone(text)
	switch shape {
	case verificationShapePhone:
		// the values are registered before anything is written or logged.
		logredact.Register(phone, text)

		vars := map[string]string{
			verificationVariableCollectPhone: phone,
			verificationVariableText:         "",
		}
		if errSet := h.variableHandler.SetVariable(ctx, af.ID, vars); errSet != nil {
			log.Errorf("Could not set the phone number. err: %v", errSet)
			promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
			return errSet
		}

		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeCollected).Inc()
		return nil

	case verificationShapeInvalidPhone:
		logredact.Register(text)
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeInvalidNumber).Inc()
		h.verificationPrompt(ctx, log, af, prompts.InvalidNumber, verification.PromptKeyInvalid)

	default:
		promPhoneNumberCollectTotal.WithLabelValues(verificationOutcomeAskPhone).Inc()
		h.verificationPrompt(ctx, log, af, prompts.AskPhone, verification.PromptKeyAskPhone)
	}

	return h.verificationCloseRound(ctx, log, af)
}
