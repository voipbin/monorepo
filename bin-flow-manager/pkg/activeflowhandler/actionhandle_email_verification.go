package activeflowhandler

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The email_verification action. See docs/plans/VOIP-1853-email-verification-design.md.
//
// It handles one step per visitor message, like sms_verification, on a store of its own. Unlike sms_verification a
// waiting visitor can get a new code by sending an address again, only a code uses an attempt, and an expired code
// is not a failure while a send is left. Logging rule: nothing here logs a prompt, an email address, the message of
// the visitor or a code.

// emailVerificationRun holds what one run of the action needs.
type emailVerificationRun struct {
	log   *logrus.Entry
	af    *activeflow.Activeflow
	opt   action.OptionEmailVerification
	limit int // the issues that the conversation may have for this action: 1 + max_retries
	text  string

	// fromCollect is true when the email option is the address that the visitor typed.
	fromCollect bool
	// typed is the address that the visitor typed in this message while a code was waiting, empty when there is none.
	typed string

	// trusted is true when the conversation is a webchat conversation of the customer. The store is read and written
	// only then.
	trusted bool

	// visitor is true when the run is of visitor_verification: the code goes to the address that the visitor typed, and
	// the run that verifies the visitor, or finds that another message did, ends.
	visitor bool
}

// prompts returns the prompts of the option, empty when there are none.
func (r *emailVerificationRun) prompts() action.OptionEmailVerificationPrompts {
	if r.opt.Prompts == nil {
		return action.OptionEmailVerificationPrompts{}
	}

	return *r.opt.Prompts
}

// actionHandleEmailVerification handles action email_verification. An error is returned only when the gate of the
// verification could not be closed: the caller then stops the activeflow, so a visitor who is not verified never
// reaches the next action.
func (h *activeflowHandler) actionHandleEmailVerification(ctx context.Context, af *activeflow.Activeflow) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleEmailVerification",
		"activeflow_id": af.ID,
	})

	run := &emailVerificationRun{log: log, af: af}

	if reason := emailVerificationLoadOption(log, af, run); reason != "" {
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
		h.smsVerificationSetVars(ctx, run.vars(), emailVerificationFailureVars(reason, nil))
		return h.verificationCloseRound(ctx, log, af)
	}

	retries := verification.MaxRetriesEmailDefault
	if run.opt.MaxRetries != nil {
		retries = *run.opt.MaxRetries
	}
	run.limit = min(retries+1, verification.ConversationMax)

	text, errText := h.verificationGetText(ctx, af)
	if errText != nil {
		log.Errorf("Could not read the text of the visitor. err: %v", errText)
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
		return errText
	}
	run.text = text

	// the values of this run are registered before anything is sent or logged.
	if code, ok := verificationCodeShape(text); ok {
		logredact.Register(code, text)
	} else if emailMayHold(text) {
		logredact.RegisterEmail(text)
	}

	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	if reason != "" {
		return h.emailVerificationTerminate(ctx, run, reason, nil, false)
	}
	run.trusted = true

	// an earlier failure of the conversation is answered before anything else.
	if failed := h.emailVerificationStoredFailure(ctx, run); failed != "" {
		return h.emailVerificationTerminate(ctx, run, failed, nil, false)
	}

	pg := h.emailVerificationProgress(ctx, run)

	switch pg.State {
	case verification.StateVerified:
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		return h.emailVerificationScrubText(ctx, log, af, text)

	case verification.StatePending:
		return h.emailVerificationPending(ctx, run, widgetID, pg)
	}

	return h.emailVerificationIssue(ctx, run, widgetID, pg)
}

// emailVerificationStoredFailure returns the reason of the failure of the conversation, empty when there is none.
func (h *activeflowHandler) emailVerificationStoredFailure(ctx context.Context, run *emailVerificationRun) verification.IssueReason {
	failed, err := h.db.VerificationEmailFailureGet(ctx, run.af.ReferenceID)
	if err != nil {
		run.log.Errorf("Could not get the failure of the conversation. err: %v", err)
	}

	return verification.IssueReason(failed)
}

// emailVerificationPending handles a run that finds a waiting code, also an expired one.
func (h *activeflowHandler) emailVerificationPending(ctx context.Context, run *emailVerificationRun, widgetID uuid.UUID, pg *verification.EmailProgress) error {
	// a code is checked. Anything else may be an address that is sent again.
	if _, isCode := verificationCodeShape(run.text); isCode && !pg.Expired {
		return h.emailVerificationCheck(ctx, run)
	}
	if emailMayHold(run.text) {
		raw, errRaw := h.emailVisitorText(ctx, run.af)
		if errRaw != nil {
			// what the visitor typed is not known: nothing is done with it.
			run.log.Errorf("Could not get the visitor message. err: %v", errRaw)
			promEmailVerificationTotal.WithLabelValues(verificationOutcomeError).Inc()
			return h.emailVerificationCloseRound(ctx, run)
		}
		logredact.RegisterEmail(raw)
		if address, ok := verification.NormalizeEmail(raw); ok {
			logredact.RegisterEmail(address)
			run.typed = address
		}
	}

	if pg.Expired {
		if pg.ConversationIssues >= run.limit {
			return h.emailVerificationTerminate(ctx, run, verification.ReasonCodeExpired, nil, true)
		}
		if run.typed == "" {
			return h.emailVerificationRetry(ctx, run, pg)
		}
		return h.emailVerificationIssue(ctx, run, widgetID, pg)
	}

	if run.typed == "" {
		return h.emailVerificationAnswer(ctx, run, pg, run.prompts().Waiting, verification.PromptKeyWaiting, verificationOutcomeWaiting)
	}

	return h.emailVerificationIssue(ctx, run, widgetID, pg)
}

// emailVerificationLoadOption reads the option of the action into the run. The email option is not required here: a
// run that checks a code can have no address. The returned reason is empty when the option is usable.
func emailVerificationLoadOption(log *logrus.Entry, af *activeflow.Activeflow, run *emailVerificationRun) verification.IssueReason {
	option := verificationOptionCopy(af.CurrentAction.Option, "failure_target_id")

	if errLen := action.ValidateSMSCodeLength(option); errLen != nil {
		log.Errorf("The email_verification option is not valid. err: %v", errLen)
		return verification.ReasonInvalidCodeLen
	}
	if errValidate := action.ValidateEmailVerification(option, af.CurrentAction.ID, false); errValidate != nil {
		log.Errorf("The email_verification option is not valid. err: %v", errValidate)
		return verification.ReasonInternal
	}
	if errOpt := smsCodeParseOption(option, &run.opt); errOpt != nil {
		log.Errorf("Could not parse the email_verification option. err: %v", errOpt)
		return verification.ReasonInternal
	}
	run.fromCollect, _ = option[verificationOptionEmailFromCollect].(bool)

	return ""
}

// emailVerificationProgress reads the stored state. Not knowing the state is none, which never lets a visitor pass.
func (h *activeflowHandler) emailVerificationProgress(ctx context.Context, run *emailVerificationRun) *verification.EmailProgress {
	pg, err := h.db.VerificationEmailProgressGet(ctx, run.af.ReferenceID, smsCodeNow().UTC())
	if err != nil {
		run.log.Errorf("Could not get the verification state. err: %v", err)
		return &verification.EmailProgress{State: verification.StateNone}
	}
	logredact.RegisterEmail(pg.PendingEmail, pg.Email)

	return pg
}

// emailVerificationDestination decides where a new code goes, and whether the visitor may replace that address
// later. An empty address means that this run has no destination.
//   - the email option, when it has a value in this run.
//   - else the address that the visitor typed, when the waiting code was sent to an address that the visitor typed.
//   - else the address of the waiting code, when the flow decided it: the visitor can not move the code.
func emailVerificationDestination(run *emailVerificationRun, pg *verification.EmailProgress) (string, bool) {
	// visitor_verification has no address option and never sends to a stored one.
	if run.visitor {
		return run.typed, true
	}
	if option := strings.TrimSpace(run.opt.Email); option != "" && !strings.Contains(option, "${") {
		return option, run.fromCollect
	}
	if pg.State != verification.StatePending {
		return "", false
	}
	if pg.FromVisitor {
		return run.typed, true
	}

	return pg.PendingEmail, false
}

// emailVerificationIssue sends a code.
func (h *activeflowHandler) emailVerificationIssue(ctx context.Context, run *emailVerificationRun, widgetID uuid.UUID, pg *verification.EmailProgress) error {
	destination, fromVisitor := emailVerificationDestination(run, pg)
	if destination == "" {
		run.log.Info("The email address is not collected in this run.")
		return h.emailVerificationRetry(ctx, run, nil)
	}

	res := h.emailCodeIssueRun(ctx, run, widgetID, destination, fromVisitor)

	switch res.reason {
	case "":
		h.smsVerificationSetVars(ctx, run.vars(), map[string]string{
			verification.VariableEmailState:    string(verification.StatePending),
			verification.VariableEmailExpireAt: smsCodeFormatTime(res.expireAt),
			verification.VariableIssueResult:   string(verification.IssueResultSent),
			verification.VariableIssueReason:   "",
		})
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeCodeSent).Inc()
		h.emailVerificationPrompt(ctx, run, run.prompts().CodeSent, verification.PromptKeyCodeSent)
		return h.emailVerificationCloseRound(ctx, run)

	case verification.ReasonAlreadyFailed:
		return h.emailVerificationTerminate(ctx, run, verification.IssueReason(res.detail), nil, false)

	case verification.ReasonAlreadyVerified:
		return h.emailVerificationVerifiedElsewhere(ctx, run)

	case verification.ReasonRateLimited, verification.ReasonDailyCap:
		return h.emailVerificationRefused(ctx, run, res)
	}

	return h.emailVerificationTerminate(ctx, run, res.reason, nil, true)
}

// emailVerificationRefused handles an issue that the reserve refused (a limit).
func (h *activeflowHandler) emailVerificationRefused(ctx context.Context, run *emailVerificationRun, res *emailCodeIssueResult) error {
	now := h.emailVerificationProgress(ctx, run)
	prompts := run.prompts()

	// another message verified the conversation after the start of the run: visitor_verification says nothing.
	if run.visitor && now.State == verification.StateVerified {
		return h.emailVerificationVerifiedElsewhere(ctx, run)
	}

	// a valid code that is waiting is not a failure.
	if now.State == verification.StatePending && !now.Expired {
		if res.reason == verification.ReasonRateLimited && res.detail == "cooldown" {
			// the code that was just sent is valid for the same address; another address has to wait.
			if strings.EqualFold(now.PendingEmail, res.email) {
				return h.emailVerificationAnswer(ctx, run, now, prompts.CodeSent, verification.PromptKeyCodeSent, verificationOutcomeCodeSent)
			}
			return h.emailVerificationRetry(ctx, run, now)
		}
		return h.emailVerificationAnswer(ctx, run, now, prompts.NoResend, verification.PromptKeyNoResend, verificationOutcomeNoResend)
	}

	switch {
	case res.reason == verification.ReasonRateLimited && res.detail == "cooldown":
		if now.ConversationIssues >= run.limit {
			return h.emailVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
		}
		return h.emailVerificationRetry(ctx, run, now)

	case res.reason == verification.ReasonRateLimited && res.detail == "conversation":
		return h.emailVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
	}

	return h.emailVerificationTerminate(ctx, run, res.reason, now, true)
}

// emailVerificationAnswer writes the stored state, sends one prompt and ends the run. Nothing is recorded.
func (h *activeflowHandler) emailVerificationAnswer(ctx context.Context, run *emailVerificationRun, pg *verification.EmailProgress, prompt *string, key string, outcome string) error {
	if pg != nil {
		h.smsVerificationSetVars(ctx, run.vars(), emailVerificationStoredVars(pg))
	}

	promEmailVerificationTotal.WithLabelValues(outcome).Inc()
	h.emailVerificationPrompt(ctx, run, prompt, key)

	return h.emailVerificationCloseRound(ctx, run)
}

// emailVerificationRetry tells the visitor to send the address again.
func (h *activeflowHandler) emailVerificationRetry(ctx context.Context, run *emailVerificationRun, pg *verification.EmailProgress) error {
	return h.emailVerificationAnswer(ctx, run, pg, run.prompts().Retry, verification.PromptKeyRetry, verificationOutcomeRetry)
}

func (h *activeflowHandler) emailVerificationPrompt(ctx context.Context, run *emailVerificationRun, prompt *string, key string) {
	h.verificationPromptFrom(ctx, run.log, run.af, verification.DefaultEmailPrompts, prompt, key)
}

// emailVerificationCloseRound removes a code or an address from the text of the visitor and ends the run.
func (h *activeflowHandler) emailVerificationCloseRound(ctx context.Context, run *emailVerificationRun) error {
	if errScrub := h.emailVerificationScrubOpen(ctx, run.log, run.af, run.text); errScrub != nil {
		return errScrub
	}

	return h.verificationCloseRound(ctx, run.log, run.af)
}

// emailVerificationVerifiedElsewhere goes on after the store said that the conversation is verified.
func (h *activeflowHandler) emailVerificationVerifiedElsewhere(ctx context.Context, run *emailVerificationRun) error {
	now := h.emailVerificationProgress(ctx, run)
	if now.State == verification.StateVerified {
		h.smsVerificationSetVars(ctx, run.vars(), emailVerificationStoredVars(now))
	}

	promEmailVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
	return h.emailVerificationVerifiedExit(ctx, run)
}

// emailVerificationVerifiedExit leaves a run that knows now that the visitor is verified, like
// smsVerificationVerifiedExit.
func (h *activeflowHandler) emailVerificationVerifiedExit(ctx context.Context, run *emailVerificationRun) error {
	if run.visitor {
		return h.verificationCloseRound(ctx, run.log, run.af)
	}

	return h.emailVerificationScrubText(ctx, run.log, run.af, run.text)
}

// emailVerificationCheck checks the code that the visitor entered.
func (h *activeflowHandler) emailVerificationCheck(ctx context.Context, run *emailVerificationRun) error {
	code, _ := verificationCodeShape(run.text)

	res, errAttempt := h.db.VerificationEmailAttempt(ctx, run.af.ReferenceID, code, run.limit, smsCodeNow().UTC())
	if errAttempt != nil {
		run.log.Errorf("Could not check the code. err: %v", errAttempt)
		return h.emailVerificationTerminate(ctx, run, verification.ReasonInternal, nil, true)
	}
	run.log.Infof("Checked the verification code. conversation_id: %s, result: %s", run.af.ReferenceID, res.Result)

	vars := map[string]string{
		verification.VariableResult:            string(res.Result),
		verification.VariableRemainingAttempts: strconv.Itoa(res.RemainingAttempts),
	}
	prompts := run.prompts()

	switch res.Result {
	case verification.ResultSuccess, verification.ResultAlreadyVerified:
		logredact.RegisterEmail(res.Email)
		vars[verification.VariableEmailState] = string(verification.StateVerified)
		vars[verification.VariableEmailExpireAt] = smsCodeFormatTime(res.ExpireAt)
		vars[verification.VariableEmail] = res.Email
		h.smsVerificationSetVars(ctx, run.vars(), vars)

		promEmailVerificationTotal.WithLabelValues(verificationOutcomeVerified).Inc()
		if res.Result == verification.ResultSuccess {
			defaults := verification.DefaultEmailPrompts
			if run.visitor {
				defaults = verification.VisitorVerifiedPrompts
			}
			h.verificationPromptFrom(ctx, run.log, run.af, defaults, prompts.Verified, verification.PromptKeyVerified)
		}
		return h.emailVerificationVerifiedExit(ctx, run)

	case verification.ResultMismatch:
		vars[verification.VariableEmailState] = string(verification.StatePending)
		h.smsVerificationSetVars(ctx, run.vars(), vars)

		promEmailVerificationTotal.WithLabelValues(verificationOutcomeWrongCode).Inc()
		h.emailVerificationPrompt(ctx, run, prompts.WrongCode, verification.PromptKeyWrongCode)
		return h.emailVerificationCloseRound(ctx, run)

	case verification.ResultLocked:
		// the attempts of this code are used and the conversation may send again. Nothing is recorded.
		vars[verification.VariableEmailState] = string(verification.StateNone)
		vars[verification.VariableEmailExpireAt] = ""
		h.smsVerificationSetVars(ctx, run.vars(), vars)
		return h.emailVerificationRetry(ctx, run, nil)

	case verification.ResultLockedFinal:
		h.smsVerificationSetVars(ctx, run.vars(), vars)
		return h.emailVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, nil, true)

	case verification.ResultExpired:
		// the code expired between the read and the check.
		h.smsVerificationSetVars(ctx, run.vars(), vars)
		now := h.emailVerificationProgress(ctx, run)
		if run.visitor && now.State == verification.StateVerified {
			return h.emailVerificationVerifiedElsewhere(ctx, run)
		}
		if now.ConversationIssues >= run.limit {
			return h.emailVerificationTerminate(ctx, run, verification.ReasonCodeExpired, nil, true)
		}
		return h.emailVerificationRetry(ctx, run, nil)

	case verification.ResultNone:
		// a parallel message used the state first. What it decided is in the store.
		return h.emailVerificationAfterNone(ctx, run)
	}

	run.log.Errorf("Unexpected attempt result. result: %s", res.Result)
	return h.emailVerificationTerminate(ctx, run, verification.ReasonInternal, nil, true)
}

// emailVerificationAfterNone answers a check that found no state.
func (h *activeflowHandler) emailVerificationAfterNone(ctx context.Context, run *emailVerificationRun) error {
	failed, errFailed := h.db.VerificationEmailFailureGet(ctx, run.af.ReferenceID)
	if errFailed != nil {
		run.log.Errorf("Could not get the failure of the conversation. err: %v", errFailed)
	}
	if failed != "" {
		return h.emailVerificationTerminate(ctx, run, verification.IssueReason(failed), nil, false)
	}

	now := h.emailVerificationProgress(ctx, run)
	switch now.State {
	case verification.StateVerified:
		return h.emailVerificationVerifiedElsewhere(ctx, run)

	case verification.StatePending:
		// a parallel message issued a new code: the input of this message is not a code of it.
		promEmailVerificationTotal.WithLabelValues(verificationOutcomeWrongCode).Inc()
		h.emailVerificationPrompt(ctx, run, run.prompts().WrongCode, verification.PromptKeyWrongCode)
		return h.emailVerificationCloseRound(ctx, run)
	}

	if now.ConversationIssues >= run.limit {
		return h.emailVerificationTerminate(ctx, run, verification.ReasonRetriesExhausted, now, true)
	}

	return h.emailVerificationRetry(ctx, run, now)
}

// emailVerificationStoredVars returns the variables of the stored state.
func emailVerificationStoredVars(pg *verification.EmailProgress) map[string]string {
	vars := map[string]string{
		verification.VariableEmailState:    string(pg.State),
		verification.VariableEmailExpireAt: smsCodeFormatTime(pg.ExpireAt),
	}
	if pg.State == verification.StateVerified {
		vars[verification.VariableEmail] = pg.Email
		logredact.RegisterEmail(pg.Email)
	}

	return vars
}

// emailVerificationFailureVars returns the variables of a verification that can not be completed.
func emailVerificationFailureVars(reason verification.IssueReason, pg *verification.EmailProgress) map[string]string {
	vars := map[string]string{
		verification.VariableIssueResult:   string(verification.IssueResultFailed),
		verification.VariableIssueReason:   string(reason),
		verification.VariableEmailState:    string(verification.StateNone),
		verification.VariableEmailExpireAt: "",
	}
	if pg != nil {
		for k, v := range emailVerificationStoredVars(pg) {
			vars[k] = v
		}
	}

	return vars
}

// emailVerificationTerminate ends the verification as failed, like smsVerificationTerminate.
func (h *activeflowHandler) emailVerificationTerminate(ctx context.Context, run *emailVerificationRun, reason verification.IssueReason, pg *verification.EmailProgress, record bool) error {
	promEmailVerificationTotal.WithLabelValues(verificationOutcomeFailed).Inc()
	run.log.Infof("The verification can not be completed. reason: %s", reason)

	// an internal error takes the failure exit of this run only: the next message of the visitor can try again.
	if record && run.trusted && reason != verification.ReasonInternal {
		written, errFail := h.db.VerificationEmailFail(ctx, run.af.ReferenceID, string(reason), true)
		if errFail != nil {
			run.log.Errorf("Could not record the failure. err: %v", errFail)
		} else if !written {
			return h.emailVerificationVerifiedElsewhere(ctx, run)
		}
	}

	h.smsVerificationSetVars(ctx, run.vars(), emailVerificationFailureVars(reason, pg))

	moved, errMove := h.verificationGoToTarget(ctx, run.log, run.af, run.opt.FailureTargetID, func() error {
		return h.emailVerificationScrubOpen(ctx, run.log, run.af, run.text)
	})
	if errMove != nil || moved {
		return errMove
	}

	if run.trusted {
		if errScrub := h.emailVerificationScrubOpen(ctx, run.log, run.af, run.text); errScrub != nil {
			return errScrub
		}
		h.emailVerificationPrompt(ctx, run, run.prompts().Failed, verification.PromptKeyFailed)
	}

	return h.verificationCloseRound(ctx, run.log, run.af)
}

// vars returns the part of the run that the writer of the result variables needs.
func (r *emailVerificationRun) vars() *smsVerificationRun {
	return &smsVerificationRun{log: r.log, af: r.af}
}

// emailCodeIssueResult is the result of emailCodeIssueRun.
type emailCodeIssueResult struct {
	reason   verification.IssueReason // "" on success
	detail   string                   // the limit of a rate_limited reason of the reserve
	email    string                   // the address, "" when the input was not one
	expireAt time.Time
}

// emailCodeBuild returns the subject and the content that are sent. They are for the send only: they must not be
// written to the option, a variable or a log.
func emailCodeBuild(subject string, message string, code string) (string, string) {
	if strings.TrimSpace(subject) == "" {
		subject = verification.DefaultEmailSubject
	}
	if strings.TrimSpace(message) == "" {
		message = verification.DefaultEmailMessage
	}

	subject = strings.ReplaceAll(subject, verification.CodePlaceholder, code)
	subject = strings.NewReplacer("\r", " ", "\n", " ").Replace(subject)

	return subject, smsCodeBuildBody(message, code)
}

// emailCodeIssueRun generates a code, reserves the issue and sends the email, and cancels the issue when the send
// fails. The counters are not given back.
func (h *activeflowHandler) emailCodeIssueRun(ctx context.Context, run *emailVerificationRun, widgetID uuid.UUID, destination string, fromVisitor bool) *emailCodeIssueResult {
	out := &emailCodeIssueResult{}
	fail := func(reason verification.IssueReason) *emailCodeIssueResult {
		out.reason = reason
		return out
	}

	address, ok := verification.NormalizeEmail(destination)
	if !ok {
		return fail(verification.ReasonInvalidEmail)
	}
	out.email = address
	logredact.RegisterEmail(address, destination)

	codeLength := run.opt.CodeLength
	if codeLength == 0 {
		codeLength = verification.CodeLengthDefault
	}
	codeTimeout := time.Duration(run.opt.CodeTimeout) * time.Second
	if codeTimeout == 0 {
		codeTimeout = verification.CodeTimeoutEmailDefault * time.Second
	}

	code, errCode := smsCodeGenerate(codeLength)
	if errCode != nil {
		run.log.Errorf("Could not generate the code. err: %v", errCode)
		return fail(verification.ReasonInternal)
	}
	logredact.Register(code)

	subject, content := emailCodeBuild(run.opt.Subject, run.opt.Message, code)
	if verificationLength(subject) > verification.SubjectMaxLength || verificationLength(content) > verification.EmailBodyMaxLength {
		return fail(verification.ReasonMessageTooLong)
	}

	params := &verification.ReserveParams{
		ConversationID:    run.af.ReferenceID,
		CustomerID:        run.af.CustomerID,
		WidgetID:          widgetID,
		Method:            verification.MethodEmail,
		Email:             address,
		FromVisitor:       fromVisitor,
		Code:              code,
		IssueID:           uuid.Must(uuid.NewV4()).String(),
		Now:               smsCodeNow().UTC(),
		MaxAttempts:       run.opt.MaxAttempts,
		ConversationLimit: run.limit,
		CodeTimeout:       codeTimeout,
		KeepExpired:       verification.ConversationTTL,
	}

	reserved, errReserve := h.db.VerificationReserve(ctx, params)
	if errReserve != nil {
		run.log.Errorf("Could not reserve the verification. err: %v", errReserve)
		return fail(verification.ReasonInternal)
	}

	switch reserved.Result {
	case verification.ReserveOK:
		// go on

	case verification.ReserveAlreadyVerified:
		return fail(verification.ReasonAlreadyVerified)

	case verification.ReserveFailed:
		out.detail = reserved.Detail
		return fail(verification.ReasonAlreadyFailed)

	case verification.ReserveRateLimited:
		run.log.Infof("The verification issue is rate limited. limit: %s", reserved.Detail)
		out.detail = reserved.Detail
		return fail(verification.ReasonRateLimited)

	case verification.ReserveDailyCap:
		if reserved.Detail == "first" {
			promVerificationWidgetCapTotal.Inc()
			run.log.Warnf("The widget reached the daily verification code cap. widget_id: %s", widgetID)
		}
		return fail(verification.ReasonDailyCap)

	default:
		run.log.Errorf("Unexpected reserve result. result: %s", reserved.Result)
		return fail(verification.ReasonInternal)
	}

	destinations := []commonaddress.Address{{Type: commonaddress.TypeEmail, Target: address}}
	if _, errSend := h.reqHandler.EmailV1EmailSendRedacted(ctx, run.af.CustomerID, run.af.ID, destinations, subject, content); errSend != nil {
		reason := emailMapSendError(errSend)
		// the texts are cut out of the error before it is logged.
		msg := strings.NewReplacer(content, "[text]", subject, "[text]", address, "[address]", code, "[code]").Replace(errSend.Error())
		run.log.Infof("Could not send the verification email. reason: %s, err: %s", reason, msg)

		if _, errCancel := h.db.VerificationCancel(ctx, params, false); errCancel != nil {
			run.log.Errorf("Could not cancel the verification. err: %v", errCancel)
		}
		return fail(reason)
	}

	out.expireAt = params.Now.Add(codeTimeout)
	return out
}
