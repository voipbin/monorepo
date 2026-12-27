package activeflowhandler

import (
	"context"

	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// actionHandleEmailCollect handles action email_collect: a message of the visitor that is one email address is
// written to the variable voipbin.collect.email and the activeflow goes on; any other message gets a prompt and the
// run ends. An error is returned only when the gate could not be closed.
func (h *activeflowHandler) actionHandleEmailCollect(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleEmailCollect",
		"activeflow_id": af.ID,
	})

	fail := func() error {
		promEmailCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	if errValidate := action.ValidateEmailCollect(af.CurrentAction.Option); errValidate != nil {
		log.Errorf("The email_collect option is not valid. err: %v", errValidate)
		return fail()
	}

	var opt action.OptionEmailCollect
	if errOpt := smsCodeParseOption(af.CurrentAction.Option, &opt); errOpt != nil {
		log.Errorf("Could not parse the email_collect option. err: %v", errOpt)
		return fail()
	}
	var prompts action.OptionEmailCollectPrompts
	if opt.Prompts != nil {
		prompts = *opt.Prompts
	}

	// a conversation that is not a webchat conversation of the customer gets no text and no address.
	if _, reason := h.smsCodeResolveConversation(ctx, log, af); reason != "" {
		promEmailCollectTotal.WithLabelValues(verificationOutcomeIgnored).Inc()
		return h.verificationCloseRound(ctx, log, af)
	}

	text, errText := h.verificationGetText(ctx, af)
	if errText != nil {
		log.Errorf("Could not read the text of the visitor. err: %v", errText)
		promEmailCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return errText
	}

	if !emailMayHold(text) {
		promEmailCollectTotal.WithLabelValues(verificationOutcomeAskEmail).Inc()
		h.verificationPromptFrom(ctx, log, af, verification.DefaultEmailPrompts, prompts.AskEmail, verification.PromptKeyAskEmail)
		return h.verificationCloseRound(ctx, log, af)
	}

	raw, errRaw := h.emailVisitorText(ctx, af)
	if errRaw != nil {
		log.Errorf("Could not get the visitor message. err: %v", errRaw)
		return fail()
	}

	address, ok := verification.NormalizeEmail(raw)
	if !ok {
		logredact.RegisterEmail(raw, text)
		promEmailCollectTotal.WithLabelValues(verificationOutcomeInvalidEmail).Inc()
		h.verificationPromptFrom(ctx, log, af, verification.DefaultEmailPrompts, prompts.InvalidEmail, verification.PromptKeyInvalidEmail)
		return h.verificationCloseRound(ctx, log, af)
	}

	// the values are registered before anything is written or logged.
	logredact.RegisterEmail(address, raw, text)

	vars := map[string]string{
		verificationVariableCollectEmail: address,
		verificationVariableText:         "",
	}
	if errSet := h.variableHandler.SetVariable(ctx, af.ID, vars); errSet != nil {
		log.Errorf("Could not set the email address. err: %v", errSet)
		promEmailCollectTotal.WithLabelValues(verificationOutcomeError).Inc()
		return errSet
	}

	promEmailCollectTotal.WithLabelValues(verificationOutcomeCollected).Inc()
	return nil
}
