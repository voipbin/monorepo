package activeflowhandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The visitor_verification action. See docs/plans/2026-12-29-VOIP-1871-visitor-verification-design.md.
//
// It is one action for sms_verification and email_verification, with the collection of the contact in it. It uses the
// functions, the stores and the variables of those two actions with the visitor mark set on the run. Only a run that
// starts with a verified visitor goes on to the next action. Logging rule: nothing here logs a prompt, a full phone
// number, an email address, the message of the visitor or a code.

// actionHandleVisitorVerification handles action visitor_verification. An error is returned only when the gate of the
// verification could not be closed: the caller then stops the activeflow.
func (h *activeflowHandler) actionHandleVisitorVerification(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleVisitorVerification",
		"activeflow_id": af.ID,
	})

	opt, reason := visitorVerificationLoadOption(log, af)

	text, errText := h.verificationGetText(ctx, af)
	if errText != nil {
		log.Errorf("Could not read the text of the visitor. err: %v", errText)
		visitorVerificationCountError(opt.Method)
		return errText
	}

	// the values of this run are registered before anything is sent or logged, whatever the method is.
	if code, ok := verificationCodeShape(text); ok {
		logredact.Register(code, text)
	} else if shape, phone := verificationClassifyPhone(text); shape == verificationShapePhone {
		logredact.Register(phone, text)
	} else if shape == verificationShapeInvalidPhone {
		logredact.Register(text)
	}
	if emailMayHold(text) {
		logredact.RegisterEmail(text)
	}

	if reason != "" {
		return h.visitorVerificationBadOption(ctx, log, af, opt.Method, reason, text)
	}

	if verification.Method(opt.Method) == verification.MethodEmail {
		return h.visitorVerificationEmail(ctx, log, af, opt, text)
	}

	return h.visitorVerificationSMS(ctx, log, af, opt, text)
}

// visitorVerificationLoadOption reads the option of the action. The option of the other method is removed before the
// option is read: it is not checked and not used. The option struct has no contact, so a contact that an option holds
// is not read. The returned reason is empty
// when the option is usable; the method is returned also when it is not.
func visitorVerificationLoadOption(log *logrus.Entry, af *activeflow.Activeflow) (action.OptionVisitorVerification, verification.IssueReason) {
	res := action.OptionVisitorVerification{}
	option := verificationOptionCopy(af.CurrentAction.Option, "failure_target_id")

	method, _ := option["method"].(string)
	switch verification.Method(method) {
	case verification.MethodSMS:
		delete(option, verificationOptionSubject)
	case verification.MethodEmail:
		delete(option, "source")
	default:
		log.Errorf("The visitor_verification option has no usable method.")
		return res, verification.ReasonInternal
	}
	res.Method = method

	if errLen := action.ValidateSMSCodeLength(option); errLen != nil {
		log.Errorf("The visitor_verification option is not valid. err: %v", errLen)
		return res, verification.ReasonInvalidCodeLen
	}
	if errValidate := action.ValidateVisitorVerification(option, af.CurrentAction.ID); errValidate != nil {
		log.Errorf("The visitor_verification option is not valid. err: %v", errValidate)
		return res, verification.ReasonInternal
	}
	if errOpt := smsCodeParseOption(option, &res); errOpt != nil {
		log.Errorf("Could not parse the visitor_verification option. err: %v", errOpt)
		return res, verification.ReasonInternal
	}

	return res, ""
}

// visitorVerificationCountError counts an error of the step in the counter of the method, when the method is known.
func visitorVerificationCountError(method string) {
	switch verification.Method(method) {
	case verification.MethodSMS:
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
	case verification.MethodEmail:
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
	}
}

// visitorVerificationBadOption ends the run of an action whose option can not be used: no text is sent and there is no
// target to go to.
func (h *activeflowHandler) visitorVerificationBadOption(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, method string, reason verification.IssueReason, text string) error {
	visitorVerificationCountError(method)
	if errScrub := h.visitorScrubText(ctx, log, af, text); errScrub != nil {
		return errScrub
	}

	var vars map[string]string
	switch verification.Method(method) {
	case verification.MethodSMS:
		vars = smsVerificationFailureVars(reason, nil)
	case verification.MethodEmail:
		vars = emailVerificationFailureVars(reason, nil)
	default:
		vars = map[string]string{
			verification.VariableIssueResult: string(verification.IssueResultFailed),
			verification.VariableIssueReason: string(reason),
		}
	}
	h.smsVerificationSetVars(ctx, &smsVerificationRun{log: log, af: af}, vars)

	return h.verificationCloseRound(ctx, log, af)
}

// visitorScrubText empties the variable of the text of the visitor in a run that does not start verified, when the text
// is or can hold a code, a phone number or an email address. The next flows (on_complete_flow) get the variables. An
// error means that the text could not be removed: the gate must not be opened.
func (h *activeflowHandler) visitorScrubText(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, text string) error {
	if !emailMayHold(text) {
		return h.emailVerificationScrubOpen(ctx, log, af, text)
	}

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, map[string]string{verificationVariableText: ""}); errSet != nil {
		log.Errorf("Could not remove the text of the visitor. err: %v", errSet)
		return errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	return nil
}

// visitorVerificationSMS handles one step of the method sms.
func (h *activeflowHandler) visitorVerificationSMS(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, opt action.OptionVisitorVerification, text string) error {
	prompts := action.OptionVisitorVerificationPrompts{}
	if opt.Prompts != nil {
		prompts = *opt.Prompts
	}

	// the functions of sms_verification read an omitted value as no send again and as 300 seconds, so both are filled.
	retries := verification.VisitorMaxRetriesDefault
	if opt.MaxRetries != nil {
		retries = *opt.MaxRetries
	}
	codeTimeout := opt.CodeTimeout
	if codeTimeout == 0 {
		codeTimeout = verification.VisitorCodeTimeoutDefault
	}

	run := &smsVerificationRun{
		log:     log,
		af:      af,
		visitor: true,
		text:    text,
		limit:   min(retries+1, verification.ConversationMax),
		opt: action.OptionSMSVerification{
			Source:      opt.Source,
			Message:     opt.Message,
			CodeLength:  opt.CodeLength,
			MaxAttempts: opt.MaxAttempts,
			MaxRetries:  retries,
			CodeTimeout: codeTimeout,
			Prompts: &action.OptionSMSVerificationPrompts{
				CodeSent:  prompts.CodeSent,
				WrongCode: prompts.WrongCode,
				Retry:     prompts.Retry,
				Verified:  prompts.Verified,
				Failed:    prompts.Failed,
			},
			FailureTargetID: opt.FailureTargetID,
		},
	}

	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	pg := &verification.Progress{State: verification.StateNone}
	failed := verification.IssueReason("")
	if reason == "" {
		run.trusted = true
		if failed = h.smsVerificationStoredFailure(ctx, run); failed == "" {
			pg = h.smsVerificationProgress(ctx, run)
		}
	}

	if pg.State == verification.StateVerified {
		// the only way to the next action. The text stays for it.
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		return nil
	}

	if errScrub := h.visitorScrubText(ctx, log, af, text); errScrub != nil {
		return errScrub
	}

	switch {
	case reason != "":
		return h.smsVerificationTerminate(ctx, run, reason, nil, false)
	case failed != "":
		return h.smsVerificationTerminate(ctx, run, failed, nil, false)
	case pg.State == verification.StatePending:
		return h.smsVerificationCheck(ctx, run)
	}

	shape, phone := verificationClassifyPhone(text)
	switch shape {
	case verificationShapePhone:
		// the number is kept in the run only, never in the option of the action.
		run.opt.PhoneNumber = phone
		return h.smsVerificationIssue(ctx, run, widgetID)

	case verificationShapeInvalidPhone:
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeInvalidNumber).Inc()
		h.verificationPrompt(ctx, log, af, prompts.InvalidContact, verification.PromptKeyInvalid)

	default:
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeAskPhone).Inc()
		h.verificationPrompt(ctx, log, af, prompts.AskContact, verification.PromptKeyAskPhone)
	}

	return h.verificationCloseRound(ctx, log, af)
}

// visitorVerificationEmail handles one step of the method email.
func (h *activeflowHandler) visitorVerificationEmail(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, opt action.OptionVisitorVerification, text string) error {
	prompts := action.OptionVisitorVerificationPrompts{}
	if opt.Prompts != nil {
		prompts = *opt.Prompts
	}

	retries := verification.VisitorMaxRetriesDefault
	if opt.MaxRetries != nil {
		retries = *opt.MaxRetries
	}

	run := &emailVerificationRun{
		log:     log,
		af:      af,
		visitor: true,
		text:    text,
		limit:   min(retries+1, verification.ConversationMax),
		opt: action.OptionEmailVerification{
			Subject:     opt.Subject,
			Message:     opt.Message,
			CodeLength:  opt.CodeLength,
			MaxAttempts: opt.MaxAttempts,
			MaxRetries:  &retries,
			CodeTimeout: opt.CodeTimeout,
			Prompts: &action.OptionEmailVerificationPrompts{
				CodeSent:  prompts.CodeSent,
				WrongCode: prompts.WrongCode,
				Waiting:   prompts.Waiting,
				NoResend:  prompts.NoResend,
				Retry:     prompts.Retry,
				Verified:  prompts.Verified,
				Failed:    prompts.Failed,
			},
			FailureTargetID: opt.FailureTargetID,
		},
	}

	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	pg := &verification.EmailProgress{State: verification.StateNone}
	failed := verification.IssueReason("")
	if reason == "" {
		run.trusted = true
		if failed = h.emailVerificationStoredFailure(ctx, run); failed == "" {
			pg = h.emailVerificationProgress(ctx, run)
		}
	}

	if pg.State == verification.StateVerified {
		// the only way to the next action. The text stays for it.
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		return nil
	}

	if errScrub := h.visitorScrubText(ctx, log, af, text); errScrub != nil {
		return errScrub
	}

	switch {
	case reason != "":
		return h.emailVerificationTerminate(ctx, run, reason, nil, false)
	case failed != "":
		return h.emailVerificationTerminate(ctx, run, failed, nil, false)
	case pg.State == verification.StatePending:
		return h.emailVerificationPending(ctx, run, widgetID, pg)
	}

	return h.visitorVerificationEmailContact(ctx, run, widgetID, pg, prompts)
}

// visitorVerificationEmailContact handles a run with no code waiting: the address is read from the message of the
// visitor itself, as email_collect does.
func (h *activeflowHandler) visitorVerificationEmailContact(ctx context.Context, run *emailVerificationRun, widgetID uuid.UUID, pg *verification.EmailProgress, prompts action.OptionVisitorVerificationPrompts) error {
	if !emailMayHold(run.text) {
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeAskEmail).Inc()
		h.emailVerificationPrompt(ctx, run, prompts.AskContact, verification.PromptKeyAskEmail)
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	raw, errRaw := h.emailVisitorText(ctx, run.af)
	if errRaw != nil {
		run.log.Errorf("Could not get the visitor message. err: %v", errRaw)
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
		return h.verificationCloseRound(ctx, run.log, run.af)
	}
	logredact.RegisterEmail(raw)

	address, ok := verification.NormalizeEmail(raw)
	if !ok {
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeInvalidEmail).Inc()
		h.emailVerificationPrompt(ctx, run, prompts.InvalidContact, verification.PromptKeyInvalidEmail)
		return h.verificationCloseRound(ctx, run.log, run.af)
	}
	logredact.RegisterEmail(address)
	run.typed = address

	return h.emailVerificationIssue(ctx, run, widgetID, pg)
}
