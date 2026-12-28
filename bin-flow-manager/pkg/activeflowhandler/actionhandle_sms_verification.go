package activeflowhandler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The sms_verification action. See docs/plans/VOIP-1811-three-actions-design.md.
//
// The action sends a code to the phone number of its option and checks the code that the visitor enters in the next
// messages, one step per visitor message. The number is the option phone_number (a variable that phone_number_collect
// wrote is substituted into it). The text of the visitor is read from the variable of the message and is never an
// option of an action. Logging rule: nothing here logs a prompt, a full phone number or a code.

// smsVerificationRun holds what one run of the action needs.
type smsVerificationRun struct {
	log   *logrus.Entry
	af    *activeflow.Activeflow
	opt   action.OptionSMSVerification
	limit int // the issues that the conversation may have for this action: 1 + max_retries
	text  string

	// trusted is true when the conversation is a webchat conversation of the customer. The store is read and written
	// only then.
	trusted bool

	// visitor is true when the run is of visitor_verification: the run that verifies the visitor, or finds that another
	// message did, ends instead of going on to the next action.
	visitor bool
}

// smsVerificationPrompts returns the prompts of the option, empty when there are none.
func (r *smsVerificationRun) prompts() action.OptionSMSVerificationPrompts {
	if r.opt.Prompts == nil {
		return action.OptionSMSVerificationPrompts{}
	}

	return *r.opt.Prompts
}

// actionHandleSMSVerification handles action sms_verification. An error is returned only when the gate of the
// verification could not be closed (the run could not be ended, the target could not be set, the text of the visitor
// could not be removed): the caller then stops the activeflow, so a visitor who is not verified never reaches the next
// action.
func (h *activeflowHandler) actionHandleSMSVerification(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleSMSVerification",
		"activeflow_id": af.ID,
	})

	run := &smsVerificationRun{log: log, af: af}

	if reason := smsVerificationLoadOption(log, af, &run.opt); reason != "" {
		// the option is not usable: nothing is sent, the store is not touched and there is no target to go to.
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
		h.smsVerificationSetVars(ctx, run, smsVerificationFailureVars(reason, nil))
		return h.verificationCloseRound(ctx, log, af)
	}

	run.limit = run.opt.MaxRetries + 1
	if run.limit > verification.ConversationMax {
		run.limit = verification.ConversationMax
	}

	// the text of the visitor. Not being able to read it is an error: the step is not known.
	text, errText := h.verificationGetText(ctx, af)
	if errText != nil {
		log.Errorf("Could not read the text of the visitor. err: %v", errText)
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
		return errText
	}
	run.text = text

	// the values of this run are registered before anything is sent or logged.
	if code, ok := verificationCodeShape(text); ok {
		logredact.Register(code, text)
	} else if shape, phone := verificationClassifyPhone(text); shape == verificationShapePhone {
		logredact.Register(phone, text)
	} else if shape == verificationShapeInvalidPhone {
		logredact.Register(text)
	}

	// the conversation. An untrusted conversation gets no text, no flag, and the store is not touched.
	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	if reason != "" {
		return h.smsVerificationTerminate(ctx, run, reason, nil, false)
	}
	run.trusted = true

	// an earlier failure of the conversation is answered before anything else.
	if failed := h.smsVerificationStoredFailure(ctx, run); failed != "" {
		return h.smsVerificationTerminate(ctx, run, failed, nil, false)
	}

	pg := h.smsVerificationProgress(ctx, run)

	switch pg.State {
	case verification.StateVerified:
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		return h.verificationScrubText(ctx, log, af, text)

	case verification.StatePending:
		return h.smsVerificationCheck(ctx, run)
	}

	return h.smsVerificationIssue(ctx, run, widgetID)
}

// smsVerificationStoredFailure returns the reason of the failure of the conversation, empty when there is none.
func (h *activeflowHandler) smsVerificationStoredFailure(ctx context.Context, run *smsVerificationRun) verification.IssueReason {
	failed, err := h.db.VerificationFailureGet(ctx, run.af.ReferenceID)
	if err != nil {
		// the flag is checked again by the reserve of an issue, and a code that is waiting is checked by the store.
		run.log.Errorf("Could not get the failure of the conversation. err: %v", err)
	}

	return verification.IssueReason(failed)
}

// smsVerificationProgress reads the stored state. Not knowing the state is none, which never lets a visitor pass.
func (h *activeflowHandler) smsVerificationProgress(ctx context.Context, run *smsVerificationRun) *verification.Progress {
	pg, err := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if err != nil {
		run.log.Errorf("Could not get the verification state. err: %v", err)
		return &verification.Progress{State: verification.StateNone}
	}

	return pg
}

// smsVerificationLoadOption reads the option of the action into opt. The option is read from a copy so that a target
// that is an empty string (a field that an editor left empty) is no target. The option of a flow that was saved before
// the validation is checked again here; phone_number is not required here: a run that checks a code has no phone
// number (the variable that the template reads is empty in a new run of the flow). The returned reason is empty when
// the option is usable.
func smsVerificationLoadOption(log *logrus.Entry, af *activeflow.Activeflow, opt *action.OptionSMSVerification) verification.IssueReason {
	option := verificationOptionCopy(af.CurrentAction.Option, "failure_target_id")

	if errLen := action.ValidateSMSCodeLength(option); errLen != nil {
		log.Errorf("The sms_verification option is not valid. err: %v", errLen)
		return verification.ReasonInvalidCodeLen
	}
	if errValidate := action.ValidateSMSVerification(option, af.CurrentAction.ID, false); errValidate != nil {
		log.Errorf("The sms_verification option is not valid. err: %v", errValidate)
		return verification.ReasonInternal
	}
	if errOpt := smsCodeParseOption(option, opt); errOpt != nil {
		log.Errorf("Could not parse the sms_verification option. err: %v", errOpt)
		return verification.ReasonInternal
	}

	return ""
}

// smsVerificationIssue sends a code to the phone number of the option.
func (h *activeflowHandler) smsVerificationIssue(ctx context.Context, run *smsVerificationRun, widgetID uuid.UUID) error {
	// the number comes from a variable that phone_number_collect wrote in this run. A run that reached here without it
	// (a parallel message used the code of the conversation first) has no number to send to: nothing is sent, counted or
	// recorded, and the visitor is asked to send the number again.
	if phone := strings.TrimSpace(run.opt.PhoneNumber); phone == "" || strings.Contains(phone, "${") {
		run.log.Info("The phone number is not collected in this run.")
		return h.smsVerificationRetry(ctx, run, nil)
	}

	codeLength := run.opt.CodeLength
	if codeLength == 0 {
		codeLength = verification.CodeLengthDefault
	}
	codeTimeout := time.Duration(run.opt.CodeTimeout) * time.Second
	if codeTimeout == 0 {
		codeTimeout = verification.CodeTimeoutDefault * time.Second
	}

	res := h.smsCodeIssueRun(ctx, run.log, run.af, widgetID, &smsCodeIssueInput{
		PhoneNumber:       run.opt.PhoneNumber,
		Source:            run.opt.Source,
		Message:           run.opt.Message,
		CodeLength:        codeLength,
		MaxAttempts:       run.opt.MaxAttempts,
		ConversationLimit: run.limit,
		CodeTimeout:       codeTimeout,
		KeepExpired:       verification.ConversationTTL,
	}, false)

	if res.Reason == "" {
		h.smsVerificationSetVars(ctx, run, res.Vars)
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeCodeSent).Inc()
		prompts := run.prompts()
		h.verificationPrompt(ctx, run.log, run.af, prompts.CodeSent, verification.PromptKeyCodeSent)
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	switch res.Reason {
	case verification.ReasonAlreadyFailed:
		// a failure was recorded since the check at the start of the run.
		return h.smsVerificationTerminate(ctx, run, verification.IssueReason(res.Detail), nil, false)

	case verification.ReasonAlreadyVerified:
		// another message verified the conversation in the meantime: the visitor is verified, so the failure of this
		// issue is not written.
		return h.smsVerificationVerifiedElsewhere(ctx, run)

	case verification.ReasonRateLimited, verification.ReasonDailyCap:
		return h.smsVerificationRefused(ctx, run, res)
	}

	// invalid_number is also the refusal of the send; every other reason is a failure of the send or of the option.
	return h.smsVerificationTerminate(ctx, run, res.Reason, nil, true)
}

// smsVerificationRefused handles an issue that the reserve refused (a limit). The store is read again, because a
// parallel message may have issued a code.
func (h *activeflowHandler) smsVerificationRefused(ctx context.Context, run *smsVerificationRun, res *smsCodeIssueResult) error {
	now, errPg := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if errPg != nil {
		run.log.Errorf("Could not get the verification state. err: %v", errPg)
		now = &verification.Progress{State: verification.StateNone}
	}
	prompts := run.prompts()

	// another message verified the conversation after the start of the run: visitor_verification says nothing.
	if run.visitor && now.State == verification.StateVerified {
		return h.smsVerificationVerifiedElsewhere(ctx, run)
	}

	// a valid code that is waiting is not a failure: the same number is told that the code was sent, another number is
	// told to wait.
	if now.State == verification.StatePending && !now.Expired {
		h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))

		key, tmpl, outcome := verification.PromptKeyRetry, prompts.Retry, verificationOutcomeRetry
		if now.PendingPhone == res.Phone {
			key, tmpl, outcome = verification.PromptKeyCodeSent, prompts.CodeSent, verificationOutcomeCodeSent
		}
		promSMSVerificationTotal.WithLabelValues(outcome).Inc()
		h.verificationPrompt(ctx, run.log, run.af, tmpl, key)
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	switch {
	case res.Reason == verification.ReasonRateLimited && res.Detail == "cooldown":
		if now.ConversationIssues >= run.limit {
			return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
		}
		return h.smsVerificationRetry(ctx, run, now)

	case res.Reason == verification.ReasonRateLimited && res.Detail == "conversation":
		return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
	}

	return h.smsVerificationTerminate(ctx, run, res.Reason, now, true)
}

// smsVerificationRetry tells the visitor to send the number again. Nothing is recorded: the visitor still has an issue.
func (h *activeflowHandler) smsVerificationRetry(ctx context.Context, run *smsVerificationRun, pg *verification.Progress) error {
	if pg != nil {
		h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(pg))
	}

	prompts := run.prompts()
	promSMSVerificationTotal.WithLabelValues(verificationOutcomeRetry).Inc()
	h.verificationPrompt(ctx, run.log, run.af, prompts.Retry, verification.PromptKeyRetry)

	return h.verificationCloseRound(ctx, run.log, run.af)
}

// smsVerificationVerifiedElsewhere goes on after the store said that the conversation is verified: the variables come
// from the store.
func (h *activeflowHandler) smsVerificationVerifiedElsewhere(ctx context.Context, run *smsVerificationRun) error {
	now, errPg := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if errPg != nil {
		run.log.Errorf("Could not get the verification state. err: %v", errPg)
	} else {
		h.smsVerificationSetVars(ctx, run, smsVerificationStoredVars(now))
	}

	promSMSVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
	return h.smsVerificationVerifiedExit(ctx, run)
}

// smsVerificationVerifiedExit leaves a run that knows now that the visitor is verified. sms_verification goes on to
// the next action. visitor_verification ends the run: only a run that starts verified goes on. Its text was emptied
// before anything was done with it.
func (h *activeflowHandler) smsVerificationVerifiedExit(ctx context.Context, run *smsVerificationRun) error {
	if run.visitor {
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	return h.verificationScrubText(ctx, run.log, run.af, run.text)
}

// smsVerificationCheck checks the text of the visitor against the code that is waiting. A text that is not a code, a
// text of another length and a phone number that is sent again are wrong attempts too.
func (h *activeflowHandler) smsVerificationCheck(ctx context.Context, run *smsVerificationRun) error {
	code, _ := verificationCodeShape(run.text)

	res, errAttempt := h.db.VerificationAttempt(ctx, run.af.ReferenceID, code, run.limit, smsCodeNow().UTC())
	if errAttempt != nil {
		run.log.Errorf("Could not check the code. err: %v", errAttempt)
		return h.smsVerificationTerminate(ctx, run, verification.ReasonInternal, nil, true)
	}
	run.log.Infof("Checked the verification code. conversation_id: %s, result: %s", run.af.ReferenceID, res.Result)

	vars := map[string]string{
		verification.VariableResult:            string(res.Result),
		verification.VariableRemainingAttempts: strconv.Itoa(res.RemainingAttempts),
	}
	prompts := run.prompts()

	switch res.Result {
	case verification.ResultSuccess, verification.ResultAlreadyVerified:
		logredact.Register(res.PhoneNumber)
		vars[verification.VariableState] = string(verification.StateVerified)
		vars[verification.VariableExpireAt] = smsCodeFormatTime(res.ExpireAt)
		vars[verification.VariablePhoneNumber] = res.PhoneNumber
		h.smsVerificationSetVars(ctx, run, vars)

		promSMSVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		if res.Result == verification.ResultSuccess {
			defaults := verification.DefaultPrompts
			if run.visitor {
				defaults = verification.VisitorVerifiedPrompts
			}
			h.verificationPromptFrom(ctx, run.log, run.af, defaults, prompts.Verified, verification.PromptKeyVerified)
		}
		return h.smsVerificationVerifiedExit(ctx, run)

	case verification.ResultMismatch:
		vars[verification.VariableState] = string(verification.StatePending)
		h.smsVerificationSetVars(ctx, run, vars)

		promSMSVerificationTotal.WithLabelValues(verificationOutcomeWrongCode).Inc()
		h.verificationPrompt(ctx, run.log, run.af, prompts.WrongCode, verification.PromptKeyWrongCode)
		return h.verificationCloseRound(ctx, run.log, run.af)

	case verification.ResultLocked:
		// the attempts of this code are used and the conversation may send again: the code is dropped and the visitor
		// is not verified. Nothing is recorded.
		vars[verification.VariableState] = string(verification.StateNone)
		vars[verification.VariableExpireAt] = ""
		vars[verification.VariablePhoneNumber] = ""
		h.smsVerificationSetVars(ctx, run, vars)

		return h.smsVerificationRetry(ctx, run, nil)

	case verification.ResultLockedFinal:
		h.smsVerificationSetVars(ctx, run, vars)
		return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, nil, true)

	case verification.ResultExpired:
		h.smsVerificationSetVars(ctx, run, vars)
		return h.smsVerificationTerminate(ctx, run, verification.ReasonCodeExpired, nil, true)

	case verification.ResultNone:
		// a parallel message used the state first. What it decided is in the store.
		return h.smsVerificationAfterNone(ctx, run)
	}

	run.log.Errorf("Unexpected attempt result. result: %s", res.Result)
	return h.smsVerificationTerminate(ctx, run, verification.ReasonInternal, nil, true)
}

// smsVerificationAfterNone answers a check that found no state: the failure that a parallel message recorded, or the
// end of the issues, or a new send.
func (h *activeflowHandler) smsVerificationAfterNone(ctx context.Context, run *smsVerificationRun) error {
	failed, errFailed := h.db.VerificationFailureGet(ctx, run.af.ReferenceID)
	if errFailed != nil {
		run.log.Errorf("Could not get the failure of the conversation. err: %v", errFailed)
	}
	if failed != "" {
		return h.smsVerificationTerminate(ctx, run, verification.IssueReason(failed), nil, false)
	}

	now, errPg := h.db.VerificationProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if errPg != nil {
		run.log.Errorf("Could not get the verification state. err: %v", errPg)
		now = &verification.Progress{State: verification.StateNone}
	}

	switch now.State {
	case verification.StateVerified:
		return h.smsVerificationVerifiedElsewhere(ctx, run)

	case verification.StatePending:
		// a parallel message issued a new code: the input of this message is not a code of it.
		prompts := run.prompts()
		promSMSVerificationTotal.WithLabelValues(verificationOutcomeWrongCode).Inc()
		h.verificationPrompt(ctx, run.log, run.af, prompts.WrongCode, verification.PromptKeyWrongCode)
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	if now.ConversationIssues >= run.limit {
		return h.smsVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
	}

	return h.smsVerificationRetry(ctx, run, now)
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

// smsVerificationFailureVars returns the variables of a verification that can not be completed. pg is the stored
// state, nil when the store is not used or the state is gone.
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

// smsVerificationTerminate ends the verification as failed. When record is true (and the reason is not internal) the failure is written to the store
// first (it is the one step that also consumes the state), so the next run of the action in the conversation fails at
// once. A verified conversation is never overwritten: the visitor was verified by a parallel message, so the action
// goes on. Then the reason is written to the variables and the run goes to the failure target or, without one (or when
// it can not be found), the failed text is sent and the run ends. An untrusted conversation (run.trusted false) gets no
// text. pg is the stored state for the variables, nil when the state is gone.
func (h *activeflowHandler) smsVerificationTerminate(ctx context.Context, run *smsVerificationRun, reason verification.IssueReason, pg *verification.Progress, record bool) error {
	promSMSVerificationTotal.WithLabelValues(verificationOutcomeFailed).Inc()
	run.log.Infof("The verification can not be completed. reason: %s", reason)

	// an error that is not the fault of the visitor (internal) takes the failure exit of this run only: no failure is
	// recorded, so the next message of the visitor can try again. The sends are still limited by the counters.
	if record && run.trusted && reason != verification.ReasonInternal {
		written, errFail := h.db.VerificationFail(ctx, run.af.ReferenceID, string(reason), true)
		if errFail != nil {
			// the failure exit is taken anyway; the limits are kept by the counters of the store.
			run.log.Errorf("Could not record the failure. err: %v", errFail)
		} else if !written {
			return h.smsVerificationVerifiedElsewhere(ctx, run)
		}
	}

	h.smsVerificationSetVars(ctx, run, smsVerificationFailureVars(reason, pg))

	moved, errMove := h.verificationGoToTarget(ctx, run.log, run.af, run.opt.FailureTargetID, func() error {
		return h.verificationScrubText(ctx, run.log, run.af, run.text)
	})
	if errMove != nil || moved {
		return errMove
	}

	if run.trusted {
		// the text of the visitor is removed before the failed text, as it is before a move: verification_check sends
		// every message of a failed conversation here, so no other action has emptied it.
		if errScrub := h.verificationScrubText(ctx, run.log, run.af, run.text); errScrub != nil {
			return errScrub
		}

		prompts := run.prompts()
		h.verificationPrompt(ctx, run.log, run.af, prompts.Failed, verification.PromptKeyFailed)
	}

	return h.verificationCloseRound(ctx, run.log, run.af)
}
