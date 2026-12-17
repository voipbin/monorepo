package activeflowhandler

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The sms_verification action. See docs/plans/VOIP-1811-sms-verification-design.md.
//
// The action handles one step per visitor message (ask for the number, send the code, check the code) and ends the
// run of the activeflow until the visitor is verified. The text of the visitor is read from the variable of the
// message and is never an option of an action, so it is not stored in the executed actions, the webhooks or the
// logs. Logging rule: nothing here logs a prompt, a full phone number or a code.

// smsVerificationVariableText is the variable that holds the text of the visitor message.
const smsVerificationVariableText = "voipbin.conversation_message.text"

// smsVerificationOptionPrompts is the key of the prompts in the option of sms_verification.
const smsVerificationOptionPrompts = "prompts"

// outcomes of the metric. They are fixed, there is no customer or visitor data in a label.
const (
	smsVerificationOutcomeVerified      = "verified"
	smsVerificationOutcomeCodeSent      = "code_sent"
	smsVerificationOutcomeWrongCode     = "wrong_code"
	smsVerificationOutcomeRetry         = "retry"
	smsVerificationOutcomeAskPhone      = "ask_phone"
	smsVerificationOutcomeInvalidNumber = "invalid_number"
	smsVerificationOutcomeFailed        = "failed"
	smsVerificationOutcomeError         = "error"
)

var promSMSVerificationTotal = prometheus.NewCounterVec(
	prometheus.CounterOpts{
		Namespace: metricsNamespace,
		Name:      "sms_verification_total",
		Help:      "Total number of the steps that sms_verification handled. The outcome label is one of the fixed values.",
	},
	[]string{"outcome"},
)

func init() {
	prometheus.MustRegister(promSMSVerificationTotal)
}

// smsVerificationShape is what the text of the visitor looks like.
type smsVerificationShape int

const (
	smsVerificationShapeOther        smsVerificationShape = iota // a question or anything else
	smsVerificationShapePhone                                    // a phone number with + and the country code
	smsVerificationShapeInvalidPhone                             // looks like a phone number but can not be used
	smsVerificationShapeCode                                     // 4 to 8 digits, spaces and hyphens allowed
)

var (
	smsVerificationRegexCodeChars  = regexp.MustCompile(`^[0-9][0-9 \-]*$`)
	smsVerificationRegexNumberLike = regexp.MustCompile(`^[0-9 ()\-.]+$`)
	smsVerificationRegexDigit      = regexp.MustCompile(`[0-9]`)
)

// smsVerificationClassify decides the step of the text by its shape, not by the stored state. The code shape is
// decided first. It returns the normalized phone number or the code without separators.
func smsVerificationClassify(text string) (smsVerificationShape, string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return smsVerificationShapeOther, ""
	}

	if smsVerificationRegexCodeChars.MatchString(t) {
		compact := strings.NewReplacer(" ", "", "-", "").Replace(t)
		if smsCodeCodeRegex.MatchString(compact) {
			return smsVerificationShapeCode, compact
		}
	}

	if strings.HasPrefix(t, "+") {
		if phone, ok := smsCodeNormalizePhone(t); ok {
			return smsVerificationShapePhone, phone
		}
		return smsVerificationShapeInvalidPhone, ""
	}

	if smsVerificationRegexNumberLike.MatchString(t) {
		digits := len(smsVerificationRegexDigit.FindAllString(t, -1))
		if digits >= 9 || (digits >= 7 && strings.Trim(t, "0123456789") != "") {
			return smsVerificationShapeInvalidPhone, ""
		}
	}

	return smsVerificationShapeOther, ""
}

// smsVerificationRun holds what one run of the action needs.
type smsVerificationRun struct {
	log   *logrus.Entry
	af    *activeflow.Activeflow
	opt   action.OptionSMSVerification
	limit int // the issues that the conversation may have for this action
	shape smsVerificationShape

	// trusted is true when the conversation is a webchat conversation of the customer. The store is read and written
	// only then.
	trusted bool
}

// actionHandleSMSVerification handles action sms_verification. An error is returned only when the gate of the
// verification could not be closed (the run could not be ended, the target could not be set, the text of the visitor
// could not be removed): the caller then stops the activeflow, so a visitor who is not verified never reaches the next action.
func (h *activeflowHandler) actionHandleSMSVerification(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleSMSVerification",
		"activeflow_id": af.ID,
	})

	run := &smsVerificationRun{log: log, af: af}

	if reason := smsVerificationLoadOption(log, af, &run.opt); reason != "" {
		return h.smsVerificationCloseUntrusted(ctx, run, reason)
	}

	maxRetries := verification.MaxRetriesDefault
	if run.opt.MaxRetries != nil {
		maxRetries = *run.opt.MaxRetries
	}
	run.limit = maxRetries + 1
	if run.limit > verification.ConversationMax {
		run.limit = verification.ConversationMax
	}

	// the text of the visitor. Not being able to read it is an error: the step is not known.
	vars, errGet := h.variableHandler.Get(ctx, af.ID)
	if errGet != nil {
		log.Errorf("Could not get the variables. err: %v", errGet)
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeError).Inc()
		return errors.Wrap(errGet, "could not get the variables")
	}
	text := vars.Variables[smsVerificationVariableText]

	// the values of this run are registered before anything is sent or logged.
	var normalized string
	run.shape, normalized = smsVerificationClassify(text)
	switch run.shape {
	case smsVerificationShapePhone:
		logredact.Register(normalized, strings.TrimSpace(text))
	case smsVerificationShapeCode:
		logredact.Register(normalized, strings.TrimSpace(text))
	case smsVerificationShapeInvalidPhone:
		logredact.Register(strings.TrimSpace(text))
	}

	// the conversation. An untrusted conversation gets no text and the store is not touched.
	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	if reason != "" {
		return h.smsVerificationTerminate(ctx, run, reason, nil)
	}
	run.trusted = true

	pg, errPg := h.db.VerificationProgressGet(ctx, af.ReferenceID, smsCodeNow().UTC())
	if errPg != nil {
		// not knowing the state is none, which never lets a visitor pass.
		log.Errorf("Could not get the verification state. err: %v", errPg)
		pg = &verification.Progress{State: verification.StateNone}
	}

	if pg.State == verification.StateVerified {
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeVerified).Inc()
		return nil
	}
	if h.smsVerificationExhausted(run, pg) {
		return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, pg)
	}

	switch run.shape {
	case smsVerificationShapePhone:
		return h.smsVerificationIssue(ctx, run, widgetID, normalized, pg)

	case smsVerificationShapeCode:
		return h.smsVerificationCheck(ctx, run, normalized, pg)

	case smsVerificationShapeInvalidPhone:
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeInvalidNumber).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyInvalid)
		return h.smsVerificationCloseRound(ctx, run)

	default:
		if pg.State == verification.StatePending {
			promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeWrongCode).Inc()
			h.smsVerificationPrompt(ctx, run, verification.PromptKeyWrongCode)
		} else {
			promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeAskPhone).Inc()
			h.smsVerificationPrompt(ctx, run, verification.PromptKeyAskPhone)
		}
		return h.smsVerificationCloseRound(ctx, run)
	}
}

// smsVerificationExhausted tells whether the conversation can not get another code from this action: no valid code
// is waiting and the issues are used.
func (h *activeflowHandler) smsVerificationExhausted(run *smsVerificationRun, pg *verification.Progress) bool {
	return pg.State != verification.StatePending && pg.ConversationIssues >= run.limit
}

// smsVerificationIssue handles a phone number.
func (h *activeflowHandler) smsVerificationIssue(ctx context.Context, run *smsVerificationRun, widgetID uuid.UUID, phone string, pg *verification.Progress) error {
	codeLength := run.opt.CodeLength
	if codeLength == 0 {
		codeLength = verification.CodeLengthDefault
	}

	res := h.smsCodeIssueRun(ctx, run.log, run.af, widgetID, &smsCodeIssueInput{
		PhoneNumber:       phone,
		Source:            run.opt.Source,
		Message:           run.opt.Message,
		CodeLength:        codeLength,
		MaxAttempts:       run.opt.MaxAttempts,
		ConversationLimit: run.limit,
	}, false)

	if res.Reason == "" {
		h.smsVerificationSetVars(ctx, run, res.Vars)
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeCodeSent).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyCodeSent)
		return h.smsVerificationCloseRound(ctx, run)
	}

	// the state after the issue, for the answer and for the variables.
	now, errPg := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if errPg != nil {
		run.log.Errorf("Could not get the verification state. err: %v", errPg)
		now = &verification.Progress{State: verification.StateNone}
	}

	switch res.Reason {
	case verification.ReasonAlreadyVerified:
		// another message verified the conversation in the meantime: the visitor is verified, so the failure of this
		// issue is not written and the verified number comes from the store.
		h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))
		return h.smsVerificationAdvance(ctx, run)

	case verification.ReasonRateLimited, verification.ReasonDailyCap:
		// the reserve refused and kept the stored state. A valid code that is waiting is not a failure.
		if now.State == verification.StatePending {
			h.smsVerificationSetVars(ctx, run, res.Vars)
			h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))
			key := verification.PromptKeyRetry
			outcome := smsVerificationOutcomeRetry
			if now.PendingPhone == phone {
				key = verification.PromptKeyCodeSent
				outcome = smsVerificationOutcomeCodeSent
			}
			promSMSVerificationTotal.WithLabelValues(outcome).Inc()
			h.smsVerificationPrompt(ctx, run, key)
			return h.smsVerificationCloseRound(ctx, run)
		}

		switch {
		case res.Reason == verification.ReasonRateLimited && res.Detail == "cooldown":
			if h.smsVerificationExhausted(run, now) {
				return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now)
			}
			h.smsVerificationSetVars(ctx, run, res.Vars)
			h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))
			promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeRetry).Inc()
			h.smsVerificationPrompt(ctx, run, verification.PromptKeyRetry)
			return h.smsVerificationCloseRound(ctx, run)

		case res.Reason == verification.ReasonRateLimited && res.Detail == "conversation":
			return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now)
		}
		return h.smsVerificationTerminate(ctx, run, res.Reason, now)

	case verification.ReasonInvalidNumber:
		// the destination was refused by the send. Only the send can give this reason: the number was checked above.
		if h.smsVerificationExhausted(run, now) {
			return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now)
		}
		h.smsVerificationSetVars(ctx, run, res.Vars)
		h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeInvalidNumber).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyInvalid)
		return h.smsVerificationCloseRound(ctx, run)
	}

	return h.smsVerificationTerminate(ctx, run, res.Reason, now)
}

// smsVerificationCheck handles a code.
func (h *activeflowHandler) smsVerificationCheck(ctx context.Context, run *smsVerificationRun, code string, pg *verification.Progress) error {
	result, vars := h.smsCodeVerifyCode(ctx, run.log, run.af.ReferenceID, code)
	run.log.Infof("Checked the verification code. conversation_id: %s, result: %s", run.af.ReferenceID, result)
	h.smsVerificationSetVars(ctx, run, vars)

	switch result {
	case verification.ResultSuccess:
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeVerified).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyVerified)
		return h.smsVerificationAdvance(ctx, run)

	case verification.ResultAlreadyVerified:
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeVerified).Inc()
		return h.smsVerificationAdvance(ctx, run)

	case verification.ResultMismatch, verification.ResultInvalidFormat:
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeWrongCode).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyWrongCode)
		return h.smsVerificationCloseRound(ctx, run)

	case verification.ResultLocked, verification.ResultExpired, verification.ResultNone:
		if result == verification.ResultNone && pg.State != verification.StatePending {
			promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeAskPhone).Inc()
			h.smsVerificationPrompt(ctx, run, verification.PromptKeyAskPhone)
			return h.smsVerificationCloseRound(ctx, run)
		}

		// the stored code is gone, so a new one needs an issue of this action.
		now, errPg := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
		if errPg != nil {
			run.log.Errorf("Could not get the verification state. err: %v", errPg)
			now = &verification.Progress{State: verification.StateNone}
		}
		if h.smsVerificationExhausted(run, now) {
			return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now)
		}
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeRetry).Inc()
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyRetry)
		return h.smsVerificationCloseRound(ctx, run)
	}

	return h.smsVerificationTerminate(ctx, run, verification.ReasonInternal, nil)
}

// smsVerificationStoredVars returns the variables of the stored state.
func smsVerificationStoredVars(pg *verification.Progress) map[string]string {
	vars := map[string]string{
		verification.VariableState:    string(pg.State),
		verification.VariableExpireAt: smsCodeFormatTime(pg.ExpireAt),
	}
	if pg.State == verification.StateVerified {
		vars[verification.VariablePhoneNumber] = pg.PhoneNumber
		logredact.Register(pg.PhoneNumber)
	}

	return vars
}

// smsVerificationSetVars writes the result variables. A failure is only logged: the answer comes from the store and
// from the handler, the variables tell the result to the flow.
func (h *activeflowHandler) smsVerificationSetVars(ctx context.Context, run *smsVerificationRun, vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	if errSet := h.variableHandler.SetVariable(ctx, run.af.ID, vars); errSet != nil {
		run.log.Errorf("Could not set the verification variables. err: %v", errSet)
	}
}

// smsVerificationAdvance goes on to the next action: the visitor is verified. A text that was a number or a code is
// removed first, so the next actions do not see it.
func (h *activeflowHandler) smsVerificationAdvance(ctx context.Context, run *smsVerificationRun) error {
	return h.smsVerificationScrubText(ctx, run)
}

// smsVerificationScrubText empties the variable of the text of the visitor when the text was a phone number or a
// code (or looked like one). A text that is a question stays, for the actions that follow a failure.
func (h *activeflowHandler) smsVerificationScrubText(ctx context.Context, run *smsVerificationRun) error {
	if run.shape == smsVerificationShapeOther {
		return nil
	}

	if errSet := h.variableHandler.SetVariable(ctx, run.af.ID, map[string]string{smsVerificationVariableText: ""}); errSet != nil {
		run.log.Errorf("Could not remove the text of the visitor. err: %v", errSet)
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeError).Inc()
		return errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	return nil
}

// smsVerificationCloseRound ends the run of the activeflow for this message.
func (h *activeflowHandler) smsVerificationCloseRound(ctx context.Context, run *smsVerificationRun) error {
	if errPush := h.PushStack(ctx, run.af, uuid.Nil, []action.Action{action.ActionFinish}); errPush != nil {
		run.log.Errorf("Could not end the run. err: %v", errPush)
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeError).Inc()
		return errors.Wrap(errPush, "could not end the run")
	}

	return nil
}

// smsVerificationCloseUntrusted closes a run whose option is not usable: nothing is sent, the store is not touched
// and there is no target to go to.
func (h *activeflowHandler) smsVerificationCloseUntrusted(ctx context.Context, run *smsVerificationRun, reason verification.IssueReason) error {
	promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeError).Inc()
	h.smsVerificationSetVars(ctx, run, smsVerificationFailureVars(reason, nil))

	return h.smsVerificationCloseRound(ctx, run)
}

// smsVerificationFailureVars returns the variables of a verification that can not be completed. pg is the stored
// state, nil when the store is not used.
func smsVerificationFailureVars(reason verification.IssueReason, pg *verification.Progress) map[string]string {
	vars := map[string]string{
		verification.VariableIssueResult: string(verification.IssueResultFailed),
		verification.VariableIssueReason: string(reason),
		verification.VariableSenderNote:  "",
		verification.VariableState:       string(verification.StateNone),
		verification.VariableExpireAt:    "",
	}
	if pg != nil {
		for k, v := range smsVerificationStoredVars(pg) {
			vars[k] = v
		}
	}

	return vars
}

// smsVerificationLoadOption reads the option of the action into opt. The option is read from a copy so that a target
// that is an empty string (a field that an editor left empty) is no target. The option of a flow that was saved before
// the validation is checked again here. The returned reason is empty when the option is usable.
func smsVerificationLoadOption(log *logrus.Entry, af *activeflow.Activeflow, opt *action.OptionSMSVerification) verification.IssueReason {
	option := make(map[string]any, len(af.CurrentAction.Option))
	for k, v := range af.CurrentAction.Option {
		option[k] = v
	}
	if s, ok := option["failure_target_id"].(string); ok && s == "" {
		delete(option, "failure_target_id")
	}

	if errLen := action.ValidateSMSCodeLength(option); errLen != nil {
		log.Errorf("The sms_verification option is not valid. err: %v", errLen)
		return verification.ReasonInvalidCodeLen
	}
	if errValidate := action.ValidateSMSVerification(option, af.CurrentAction.ID); errValidate != nil {
		log.Errorf("The sms_verification option is not valid. err: %v", errValidate)
		return verification.ReasonInternal
	}
	if errOpt := smsCodeParseOption(option, opt); errOpt != nil {
		log.Errorf("Could not parse the sms_verification option. err: %v", errOpt)
		return verification.ReasonInternal
	}

	return ""
}

// smsVerificationTerminate ends the verification as failed: it writes the reason, then goes to the failure target
// or, without one (or when it can not be found), sends the failed text and ends the run. pg is the stored state
// for the variables, nil when the store was not used. An untrusted conversation (run.trusted false) gets no text.
func (h *activeflowHandler) smsVerificationTerminate(ctx context.Context, run *smsVerificationRun, reason verification.IssueReason, pg *verification.Progress) error {
	promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeFailed).Inc()
	run.log.Infof("The verification can not be completed. reason: %s", reason)

	h.smsVerificationSetVars(ctx, run, smsVerificationFailureVars(reason, pg))

	if moved, errMove := h.smsVerificationGoToTarget(ctx, run); errMove != nil || moved {
		return errMove
	}

	if run.trusted {
		h.smsVerificationPrompt(ctx, run, verification.PromptKeyFailed)
	}

	return h.smsVerificationCloseRound(ctx, run)
}

// smsVerificationGoToTarget moves the run to the failure target. It returns false without an error when there is
// no target or it can not be found (the run ends then). An error means that the gate could not be closed.
func (h *activeflowHandler) smsVerificationGoToTarget(ctx context.Context, run *smsVerificationRun) (bool, error) {
	if run.opt.FailureTargetID == uuid.Nil {
		return false, nil
	}

	targetStackID, target, errGet := h.stackmapHandler.GetAction(run.af.StackMap, run.af.CurrentStackID, run.opt.FailureTargetID, false)
	if errGet != nil {
		run.log.Errorf("Could not find the failure target. The run ends. err: %v", errGet)
		return false, nil
	}

	if errScrub := h.smsVerificationScrubText(ctx, run); errScrub != nil {
		return false, errScrub
	}

	run.af.ForwardStackID = targetStackID
	run.af.ForwardActionID = target.ID
	if errSet := h.updateStackProgress(ctx, run.af); errSet != nil {
		run.log.Errorf("Could not move to the failure target. err: %v", errSet)
		promSMSVerificationTotal.WithLabelValues(smsVerificationOutcomeError).Inc()
		return false, errors.Wrap(errSet, "could not move to the failure target")
	}

	return true, nil
}

// smsVerificationPromptTemplate returns the template of the prompt and whether it is sent. A key that is left out is the
// default text, an empty string is not sent.
func smsVerificationPromptTemplate(prompts *action.OptionSMSVerificationPrompts, key string) (string, bool) {
	var p *string
	if prompts != nil {
		switch key {
		case verification.PromptKeyAskPhone:
			p = prompts.AskPhone
		case verification.PromptKeyCodeSent:
			p = prompts.CodeSent
		case verification.PromptKeyInvalid:
			p = prompts.InvalidNumber
		case verification.PromptKeyWrongCode:
			p = prompts.WrongCode
		case verification.PromptKeyRetry:
			p = prompts.Retry
		case verification.PromptKeyFailed:
			p = prompts.Failed
		case verification.PromptKeyVerified:
			p = prompts.Verified
		}
	}

	if p == nil {
		return verification.DefaultPrompts[key], true
	}

	return *p, *p != ""
}

// smsVerificationPrompt sends the prompt to the visitor. The template is substituted now, with the variables of the
// activeflow in which the code and the text of the visitor are empty. A failure is only logged.
func (h *activeflowHandler) smsVerificationPrompt(ctx context.Context, run *smsVerificationRun, key string) {
	tmpl, send := smsVerificationPromptTemplate(run.opt.Prompts, key)
	if !send {
		return
	}

	text := tmpl
	if strings.Contains(tmpl, "${") {
		vars, errGet := h.variableHandler.Get(ctx, run.af.ID)
		if errGet != nil {
			run.log.Errorf("Could not get the variables for the prompt. The default text is sent. err: %v", errGet)
			text = verification.DefaultPrompts[key]
		} else {
			cp := &variable.Variable{ID: vars.ID, Variables: make(map[string]string, len(vars.Variables)+2)}
			for k, v := range vars.Variables {
				cp.Variables[k] = v
			}
			cp.Variables[verification.VariableCode] = ""
			cp.Variables[smsVerificationVariableText] = ""

			tmp := map[string]any{"text": tmpl}
			h.variableHandler.SubstituteOption(ctx, tmp, cp)
			text, _ = tmp["text"].(string)
		}
	}

	if strings.TrimSpace(text) == "" {
		return
	}
	if smsVerificationLength(text) > verification.PromptMaxLength {
		text = verification.DefaultPrompts[key]
	}

	if _, errSend := h.reqHandler.ConversationV1MessageSend(ctx, run.af.ReferenceID, text, nil); errSend != nil {
		run.log.Errorf("Could not send the prompt. key: %s, err: %v", key, errSend)
	}
}

// smsVerificationLength returns the length in UTF-16 code units.
func smsVerificationLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}

	return n
}
