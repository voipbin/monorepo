package activeflowhandler

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	cvconversation "monorepo/bin-conversation-manager/models/conversation"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/variable"
	"monorepo/bin-flow-manager/models/verification"
	"monorepo/bin-flow-manager/pkg/logredact"
)

// The webchat SMS verification actions. See docs/plans/VOIP-1807-webchat-sms-verification-design.md.
//
// Both handlers never return an error: a verification that does not succeed is a normal branch of
// the flow, so the result is written to the verify.* variables and the activeflow continues.
//
// Logging rule: these handlers never log the issued code, the code the visitor entered, or a full
// phone number. They do not log the action option (which holds the visitor input).

// smsCodeOptionMessage is the key of the message in the option of sms_code_issue.
const smsCodeOptionMessage = "message"

// smsCodeSenderNoteKR is the note for destinations in +82, where the sender number is shown with
// an international prefix.
const smsCodeSenderNoteKR = "The sender number may appear with an international prefix such as 006."

var (
	// smsCodePhoneInputRegex is the raw format of the phone number input. It is checked before
	// the normalization, which drops every character that is not a digit, so free text that
	// contains digits can not become a number.
	smsCodePhoneInputRegex = regexp.MustCompile(verification.PhoneInputPattern)

	// smsCodeCodeRegex is the format of a code of any supported length. The length of the issued code is checked
	// against the store, where it is known.
	smsCodeCodeRegex = regexp.MustCompile(`^[0-9]{4,8}$`)

	// smsCodeRandReader and smsCodeNow are replaced by the tests.
	smsCodeRandReader io.Reader = rand.Reader
	smsCodeNow                  = time.Now

	promVerificationIssueTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "verification_issue_total",
			Help:      "Total number of sms_code_issue results. The result label is sent or one of the fixed failure reasons.",
		},
		[]string{"result"},
	)

	promVerificationVerifyTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "verification_verify_total",
			Help:      "Total number of sms_code_verify results. The result label is one of the fixed results.",
		},
		[]string{"result"},
	)

	// promVerificationWidgetCapTotal counts the first time a widget reaches the daily issue cap
	// of a day. It has no widget label on purpose (high cardinality); the widget id is in the log.
	promVerificationWidgetCapTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "verification_widget_cap_total",
			Help:      "Total number of times a widget reached the daily verification code cap for the first time of the day",
		},
	)
)

func init() {
	prometheus.MustRegister(
		promVerificationIssueTotal,
		promVerificationVerifyTotal,
		promVerificationWidgetCapTotal,
	)
}

// actionHandleSMSCodeIssue handles action sms_code_issue.
func (h *activeflowHandler) actionHandleSMSCodeIssue(ctx context.Context, af *activeflow.Activeflow) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleSMSCodeIssue",
		"activeflow_id": af.ID,
	})

	reason, vars := h.smsCodeIssue(ctx, log, af)
	if reason == "" {
		promVerificationIssueTotal.WithLabelValues(string(verification.IssueResultSent)).Inc()
	} else {
		promVerificationIssueTotal.WithLabelValues(string(reason)).Inc()
	}

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, vars); errSet != nil {
		// the sms may already be sent; nothing else can be done here.
		log.Errorf("Could not set the issue result variables. err: %v", errSet)
	}
}

// smsCodeIssue runs the issue steps. It returns the failure reason ("" on success) and the
// variables to set.
func (h *activeflowHandler) smsCodeIssue(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow) (verification.IssueReason, map[string]string) {
	fail := func(reason verification.IssueReason) (verification.IssueReason, map[string]string) {
		return reason, map[string]string{
			verification.VariableIssueResult: string(verification.IssueResultFailed),
			verification.VariableIssueReason: string(reason),
			verification.VariableSenderNote:  "",
		}
	}

	// a code length that the validation of the flow did not see (a flow that was saved before, an action that was
	// fetched) is refused here, before anything is generated, reserved or sent.
	if errLen := action.ValidateSMSCodeLength(af.CurrentAction.Option); errLen != nil {
		log.Errorf("The sms_code_issue code_length is not valid. err: %v", errLen)
		return fail(verification.ReasonInvalidCodeLen)
	}

	var opt action.OptionSMSCodeIssue
	if errOpt := smsCodeParseOption(af.CurrentAction.Option, &opt); errOpt != nil {
		log.Errorf("Could not parse the sms_code_issue option. err: %v", errOpt)
		return fail(verification.ReasonInternal)
	}
	codeLength := opt.CodeLength
	if codeLength == 0 {
		codeLength = verification.CodeLengthDefault
	}
	// the shared debug logs print the substituted options and the variables. The values of this
	// action are registered so the log hook removes them (see pkg/logredact). The visitor text is
	// registered only after it is a phone number; any other text is not a secret of this action.

	// the verification is for webchat conversations only.
	widgetID, reason := h.smsCodeResolveConversation(ctx, log, af)
	if reason != "" {
		return fail(reason)
	}

	res := h.smsCodeIssueRun(ctx, log, af, widgetID, &smsCodeIssueInput{
		PhoneNumber: opt.PhoneNumber,
		Source:      opt.Source,
		Message:     opt.Message,
		CodeLength:  codeLength,
	}, true)

	return res.Reason, res.Vars
}

// smsCodeIssueInput is the input of smsCodeIssueRun. MaxAttempts and ConversationLimit are 0 (the system limits)
// for sms_code_issue.
type smsCodeIssueInput struct {
	PhoneNumber       string
	Source            *commonaddress.Address
	Message           string
	CodeLength        int
	MaxAttempts       int
	ConversationLimit int

	// CodeTimeout is the life of the code; 0 is the default of the atomic actions. KeepExpired is how long the state
	// stays after the code expired; 0 is the default of the atomic actions.
	CodeTimeout time.Duration
	KeepExpired time.Duration

	// Redacted sends the sms so that its text is not stored with the message.
	Redacted bool
}

// smsCodeIssueResult is the result of smsCodeIssueRun.
type smsCodeIssueResult struct {
	Reason verification.IssueReason // "" on success
	Detail string                   // the limit of a rate_limited reason of the reserve (cooldown, conversation, number_10m, number_24h)
	Vars   map[string]string
	Phone  string // the normalized number, "" when the input was not a number
}

// smsCodeResolveConversation checks that the activeflow is for a webchat conversation of the customer and returns the
// widget id of the conversation. The reason is "" when it is.
func (h *activeflowHandler) smsCodeResolveConversation(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow) (uuid.UUID, verification.IssueReason) {
	if af.ReferenceType != activeflow.ReferenceTypeConversation {
		return uuid.Nil, verification.ReasonNotSupported
	}
	cv, errGet := h.reqHandler.ConversationV1ConversationGet(ctx, af.ReferenceID)
	if errGet != nil {
		log.Errorf("Could not get the conversation. err: %v", errGet)
		return uuid.Nil, verification.ReasonInternal
	}
	if cv.CustomerID != af.CustomerID || cv.Type != cvconversation.TypeWebchat {
		return uuid.Nil, verification.ReasonNotSupported
	}
	widgetID := uuid.FromStringOrNil(cv.Self.Target)
	if widgetID == uuid.Nil {
		log.Errorf("Could not parse the widget id of the conversation. conversation_id: %s", cv.ID)
		return uuid.Nil, verification.ReasonInternal
	}

	return widgetID, ""
}

// smsCodeIssueRun issues a code for the conversation: it normalizes the number, generates the code, reserves the
// issue and sends the sms, and cancels the issue when the send fails. withStoredState adds verify.state and
// verify.expire_at of the store to the variables of a failure after the store was used.
func (h *activeflowHandler) smsCodeIssueRun(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, widgetID uuid.UUID, in *smsCodeIssueInput, withStoredState bool) *smsCodeIssueResult {
	out := &smsCodeIssueResult{}
	fail := func(reason verification.IssueReason) *smsCodeIssueResult {
		out.Reason = reason
		out.Vars = map[string]string{
			verification.VariableIssueResult: string(verification.IssueResultFailed),
			verification.VariableIssueReason: string(reason),
			verification.VariableSenderNote:  "",
		}
		return out
	}

	// the phone number
	phone, ok := smsCodeNormalizePhone(in.PhoneNumber)
	if !ok {
		return fail(verification.ReasonInvalidNumber)
	}
	out.Phone = phone
	logredact.Register(phone, in.PhoneNumber)
	log = log.WithField("phone", smsCodeMaskPhone(phone))

	code, errCode := smsCodeGenerate(in.CodeLength)
	if errCode != nil {
		log.Errorf("Could not generate the code. err: %v", errCode)
		return fail(verification.ReasonInternal)
	}
	logredact.Register(code)

	// the sent text. It is built here and is not written back to the option or to any variable. A text that is
	// too long is refused before the counters are used.
	body := smsCodeBuildBody(in.Message, code)
	if smsCodeBodyLength(body) > verification.MessageMaxLength {
		return fail(verification.ReasonMessageTooLong)
	}

	params := &verification.ReserveParams{
		ConversationID:    af.ReferenceID,
		CustomerID:        af.CustomerID,
		WidgetID:          widgetID,
		Phone:             phone,
		Code:              code,
		IssueID:           uuid.Must(uuid.NewV4()).String(),
		Now:               smsCodeNow().UTC(),
		MaxAttempts:       in.MaxAttempts,
		ConversationLimit: in.ConversationLimit,
		CodeTimeout:       in.CodeTimeout,
		KeepExpired:       in.KeepExpired,
	}

	// from here on the store may be changed, so a failure writes the state of the store.
	failStored := func(reason verification.IssueReason) *smsCodeIssueResult {
		fail(reason)
		if withStoredState {
			h.smsCodeAddStoredState(ctx, log, af.ReferenceID, out.Vars)
		}
		return out
	}

	reserved, errReserve := h.db.VerificationReserve(ctx, params)
	if errReserve != nil {
		log.Errorf("Could not reserve the verification. err: %v", errReserve)
		return failStored(verification.ReasonInternal)
	}

	switch reserved.Result {
	case verification.ReserveOK:
		// go on

	case verification.ReserveAlreadyVerified:
		return failStored(verification.ReasonAlreadyVerified)

	case verification.ReserveFailed:
		// only sms_verification and visitor_verification (sms) write the failure of a conversation; Detail is the stored reason.
		out.Detail = reserved.Detail
		return failStored(verification.ReasonAlreadyFailed)

	case verification.ReserveRateLimited:
		log.Infof("The verification issue is rate limited. limit: %s", reserved.Detail)
		out.Detail = reserved.Detail
		return failStored(verification.ReasonRateLimited)

	case verification.ReserveDailyCap:
		if reserved.Detail == "first" {
			promVerificationWidgetCapTotal.Inc()
			log.Warnf("The widget reached the daily verification code cap. widget_id: %s", widgetID)
		}
		return failStored(verification.ReasonDailyCap)

	default:
		log.Errorf("Unexpected reserve result. result: %s", reserved.Result)
		return failStored(verification.ReasonInternal)
	}

	// send the sms. The body was built above from the message of the customer and the code.
	var source *commonaddress.Address
	if in.Source != nil && in.Source.Target != "" {
		tmp := *in.Source
		if tmp.Type == commonaddress.TypeNone {
			tmp.Type = commonaddress.TypeTel
		}
		source = &tmp
	}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: phone}}

	send := h.reqHandler.MessageV1MessageSend
	if in.Redacted {
		send = h.reqHandler.MessageV1MessageSendRedacted
	}

	if _, errSend := send(ctx, uuid.Nil, af.CustomerID, source, destinations, body); errSend != nil {
		reason, refund := smsCodeMapSendError(errSend)
		// the log hook does not see a code that is next to a letter of the customer text, so the text is cut
		// out of the error before it is logged.
		log.Infof("Could not send the verification sms. reason: %s, err: %v", reason, strings.ReplaceAll(errSend.Error(), body, "[text]"))

		// the sms may have been sent when the result of the request is not known; the pending
		// state is cancelled anyway, the visitor asks again.
		if _, errCancel := h.db.VerificationCancel(ctx, params, refund); errCancel != nil {
			log.Errorf("Could not cancel the verification. err: %v", errCancel)
		}
		return failStored(reason)
	}

	out.Reason = ""
	out.Vars = map[string]string{
		verification.VariableState:       string(verification.StatePending),
		verification.VariableExpireAt:    params.Now.Add(smsCodeTimeoutOrDefault(in.CodeTimeout)).Format(time.RFC3339),
		verification.VariableIssueResult: string(verification.IssueResultSent),
		verification.VariableIssueReason: "",
		verification.VariableSenderNote:  smsCodeSenderNote(phone),
	}
	return out
}

// smsCodeTimeoutOrDefault returns the life of the code: the given one, or the one of the atomic actions.
func smsCodeTimeoutOrDefault(timeout time.Duration) time.Duration {
	if timeout > 0 {
		return timeout
	}

	return verification.CodeTTL
}

// smsCodeAddStoredState adds verify.state and verify.expire_at of the store to the variables.
func (h *activeflowHandler) smsCodeAddStoredState(ctx context.Context, log *logrus.Entry, conversationID uuid.UUID, vars map[string]string) {
	st, err := h.db.VerificationStatusGet(ctx, conversationID, smsCodeNow().UTC())
	if err != nil {
		log.Errorf("Could not get the verification state. err: %v", err)
		return
	}

	vars[verification.VariableState] = string(st.State)
	vars[verification.VariableExpireAt] = smsCodeFormatTime(st.ExpireAt)
}

// actionHandleSMSCodeVerify handles action sms_code_verify.
func (h *activeflowHandler) actionHandleSMSCodeVerify(ctx context.Context, af *activeflow.Activeflow) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "actionHandleSMSCodeVerify",
		"activeflow_id": af.ID,
	})

	result, vars := h.smsCodeVerify(ctx, log, af)
	promVerificationVerifyTotal.WithLabelValues(string(result)).Inc()
	log.Infof("Checked the verification code. conversation_id: %s, result: %s", af.ReferenceID, result)

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, vars); errSet != nil {
		log.Errorf("Could not set the verify result variables. err: %v", errSet)
	}
}

func (h *activeflowHandler) smsCodeVerify(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow) (verification.VerifyResult, map[string]string) {
	only := func(result verification.VerifyResult, state verification.State) (verification.VerifyResult, map[string]string) {
		return result, map[string]string{
			verification.VariableResult:            string(result),
			verification.VariableRemainingAttempts: "0",
			verification.VariableState:             string(state),
			verification.VariableExpireAt:          "",
			verification.VariablePhoneNumber:       "",
		}
	}

	var opt action.OptionSMSCodeVerify
	if errOpt := smsCodeParseOption(af.CurrentAction.Option, &opt); errOpt != nil {
		log.Errorf("Could not parse the sms_code_verify option. err: %v", errOpt)
		return only(verification.ResultError, verification.StateNone)
	}
	// a text that is not a code is not registered (the shared logs keep it as they do for any text).

	if af.ReferenceType != activeflow.ReferenceTypeConversation {
		return only(verification.ResultNotSupported, verification.StateNone)
	}

	return h.smsCodeVerifyCode(ctx, log, af.ReferenceID, opt.Code)
}

// smsCodeVerifyCode checks the code against the store and returns the result with the variables to set. The code is
// registered for the log hook when it is a code.
func (h *activeflowHandler) smsCodeVerifyCode(ctx context.Context, log *logrus.Entry, conversationID uuid.UUID, input string) (verification.VerifyResult, map[string]string) {
	only := func(result verification.VerifyResult, state verification.State) (verification.VerifyResult, map[string]string) {
		return result, map[string]string{
			verification.VariableResult:            string(result),
			verification.VariableRemainingAttempts: "0",
			verification.VariableState:             string(state),
			verification.VariableExpireAt:          "",
			verification.VariablePhoneNumber:       "",
		}
	}

	// the code is never sent to the store when it is not 4 to 8 digits. The length that was issued is checked
	// by the store, in the same step as the comparison.
	code := strings.TrimSpace(input)
	formatOK := smsCodeCodeRegex.MatchString(code)
	if !formatOK {
		code = ""
	} else {
		logredact.Register(code)
	}

	res, errVerify := h.db.VerificationVerify(ctx, conversationID, code, formatOK, smsCodeNow().UTC())
	if errVerify != nil {
		log.Errorf("Could not verify the code. err: %v", errVerify)
		return only(verification.ResultError, verification.StateNone)
	}

	vars := map[string]string{
		verification.VariableResult:            string(res.Result),
		verification.VariableRemainingAttempts: strconv.Itoa(res.RemainingAttempts),
	}

	switch res.Result {
	case verification.ResultSuccess, verification.ResultAlreadyVerified:
		vars[verification.VariableState] = string(verification.StateVerified)
		vars[verification.VariableExpireAt] = smsCodeFormatTime(res.ExpireAt)
		vars[verification.VariablePhoneNumber] = res.PhoneNumber
		logredact.Register(res.PhoneNumber)

	case verification.ResultMismatch, verification.ResultInvalidFormat:
		vars[verification.VariableState] = string(verification.StatePending)
		vars[verification.VariablePhoneNumber] = ""

	case verification.ResultLocked, verification.ResultExpired, verification.ResultNone:
		vars[verification.VariableState] = string(verification.StateNone)
		vars[verification.VariableExpireAt] = ""
		vars[verification.VariablePhoneNumber] = ""

	default:
		log.Errorf("Unexpected verify result. result: %s", res.Result)
		return only(verification.ResultError, verification.StateNone)
	}

	return res.Result, vars
}

// smsCodeParseOption copies the action option into the given struct.
func smsCodeParseOption(option map[string]any, out any) error {
	tmp, err := json.Marshal(option)
	if err != nil {
		return errors.Wrap(err, "could not marshal the option")
	}
	if errUnmarshal := json.Unmarshal(tmp, out); errUnmarshal != nil {
		return errors.Wrap(errUnmarshal, "could not unmarshal the option")
	}

	return nil
}

// smsCodeNormalizePhone returns the E.164 form of the input. It does not convert national numbers:
// the input must start with + and the country code.
func smsCodeNormalizePhone(input string) (string, bool) {
	trimmed := strings.TrimSpace(input)
	if !smsCodePhoneInputRegex.MatchString(trimmed) {
		return "", false
	}

	phone, err := commonaddress.NormalizeTarget(commonaddress.TypeTel, trimmed)
	if err != nil {
		return "", false
	}
	if errValidate := commonaddress.ValidateTarget(commonaddress.TypeTel, phone); errValidate != nil {
		return "", false
	}

	return phone, true
}

// smsCodeGenerate returns a uniformly random code of the given number of digits, 4 to 8 (leading zeros are kept).
func smsCodeGenerate(length int) (string, error) {
	if length < verification.CodeLengthMin || length > verification.CodeLengthMax {
		return "", fmt.Errorf("the code length is out of range. length: %d", length)
	}

	limit := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(length)), nil)
	n, err := rand.Int(smsCodeRandReader, limit)
	if err != nil {
		return "", errors.Wrap(err, "could not read the random number")
	}

	return fmt.Sprintf("%0*d", length, n.Int64()), nil
}

// smsCodeBuildBody returns the text that is sent. The message is the option message after the general
// variable substitution, in which the code placeholder was kept (see substituteActionOption).
//   - a message with only white space: the code alone.
//   - a message with the placeholder: every placeholder is replaced by the code.
//   - any other message: the code is added to the end, after one space.
//
// The result is for the send only. It must not be written to the option, a variable or a log.
func smsCodeBuildBody(message string, code string) string {
	if strings.TrimSpace(message) == "" {
		return code
	}

	if strings.Contains(message, verification.CodePlaceholder) {
		return strings.ReplaceAll(message, verification.CodePlaceholder, code)
	}

	return strings.TrimRight(message, " \t\r\n") + " " + code
}

// smsCodeBodyLength returns the length of the text in UTF-16 code units, the unit of the SMS
// segmentation of non GSM-7 texts (a character outside the basic plane, an emoji, is 2).
func smsCodeBodyLength(body string) int {
	n := 0
	for _, r := range body {
		n += utf16.RuneLen(r)
	}

	return n
}

// substituteActionOption substitutes the variables of the option of the action. It is the same as
// SubstituteOption of the variable handler, except for the text keys of the sms actions: the code
// placeholder must survive the substitution, because the code exists only inside the handler.
//   - sms_code_issue: the message is substituted with a copy of the variables in which the placeholder variable is
//     the placeholder itself, so a variable of that name that was injected from outside is never used and the
//     stored variables do not change.
//   - sms_verification and phone_number_collect: the same for the message, and the variable of the text of the visitor
//     is empty in every field of the option, so a text that the visitor controls does not become the sms of the
//     customer or a stored value. The prompts are not substituted here: they stay templates in the stored option and
//     the handler substitutes them when it sends them. email_verification and visitor_verification do the same for the
//     subject.
func (h *activeflowHandler) substituteActionOption(ctx context.Context, act *action.Action, vars *variable.Variable) {
	switch act.Type {
	case action.TypeSMSVerification, action.TypePhoneNumberCollect, action.TypeEmailCollect:
		h.substituteVerificationOption(ctx, act, vars)
		return

	case action.TypeEmailVerification:
		h.substituteEmailVerificationOption(ctx, act, vars)
		return

	case action.TypeVisitorVerification:
		h.substituteVerificationOptionTexts(ctx, act, vars, smsCodeOptionMessage, verificationOptionSubject)
		return
	}

	msg, ok := act.Option[smsCodeOptionMessage].(string)
	if act.Type != action.TypeSMSCodeIssue || !ok {
		h.variableHandler.SubstituteOption(ctx, act.Option, vars)
		return
	}

	delete(act.Option, smsCodeOptionMessage)
	h.variableHandler.SubstituteOption(ctx, act.Option, vars)

	cp := &variable.Variable{ID: vars.ID, Variables: make(map[string]string, len(vars.Variables)+1)}
	for k, v := range vars.Variables {
		cp.Variables[k] = v
	}
	cp.Variables[verification.VariableCode] = verification.CodePlaceholder

	tmp := map[string]any{smsCodeOptionMessage: msg}
	h.variableHandler.SubstituteOption(ctx, tmp, cp)
	act.Option[smsCodeOptionMessage] = tmp[smsCodeOptionMessage]
}

// substituteVerificationOption substitutes the option of sms_verification and phone_number_collect. See
// substituteActionOption.
func (h *activeflowHandler) substituteVerificationOption(ctx context.Context, act *action.Action, vars *variable.Variable) {
	h.substituteVerificationOptionTexts(ctx, act, vars, smsCodeOptionMessage)
}

// substituteEmailVerificationOption substitutes the option of email_verification: like the one of sms_verification,
// with the subject as a second text that keeps the code placeholder. It also writes whether the email option is the
// address that the visitor typed, which can be told from the template only.
func (h *activeflowHandler) substituteEmailVerificationOption(ctx context.Context, act *action.Action, vars *variable.Variable) {
	if act.Option == nil {
		return
	}

	template, _ := act.Option[verificationOptionEmail].(string)
	act.Option[verificationOptionEmailFromCollect] = template == verificationTemplateCollectEmail

	h.substituteVerificationOptionTexts(ctx, act, vars, smsCodeOptionMessage, verificationOptionSubject)

	// the address is registered before the substituted action is logged.
	if address, ok := act.Option[verificationOptionEmail].(string); ok {
		logredact.RegisterEmail(address)
	}
}

// substituteVerificationOptionTexts substitutes the option. textKeys are the keys whose code placeholder survives.
func (h *activeflowHandler) substituteVerificationOptionTexts(ctx context.Context, act *action.Action, vars *variable.Variable, textKeys ...string) {
	held := map[string]any{}
	for _, key := range append([]string{verificationOptionPrompts}, textKeys...) {
		if val, ok := act.Option[key]; ok {
			held[key] = val
			delete(act.Option, key)
		}
	}

	// the text of the visitor is empty in every field of the option (the phone number, the source, the target), so it is
	// not stored. The phone number that phone_number_collect wrote is a variable of its own and is substituted.
	blank := &variable.Variable{ID: vars.ID, Variables: make(map[string]string, len(vars.Variables)+2)}
	for k, v := range vars.Variables {
		blank.Variables[k] = v
	}
	blank.Variables[verificationVariableText] = ""
	blank.Variables[verification.VariableCode] = ""

	h.variableHandler.SubstituteOption(ctx, act.Option, blank)

	blank.Variables[verification.VariableCode] = verification.CodePlaceholder
	for _, key := range textKeys {
		if msg, ok := held[key].(string); ok {
			tmp := map[string]any{key: msg}
			h.variableHandler.SubstituteOption(ctx, tmp, blank)
			held[key] = tmp[key]
		}
	}

	for key, val := range held {
		act.Option[key] = val
	}
}

// smsCodeSenderNote returns the note about how the sender number is shown at the destination.
func smsCodeSenderNote(phone string) string {
	if strings.HasPrefix(phone, "+82") {
		return smsCodeSenderNoteKR
	}

	return ""
}

// smsCodeMaskPhone keeps the plus sign, the first 2 digits and the last 2 digits.
func smsCodeMaskPhone(phone string) string {
	if len(phone) < 7 {
		return strings.Repeat("*", len(phone))
	}

	return phone[:3] + strings.Repeat("*", len(phone)-5) + phone[len(phone)-2:]
}

func smsCodeFormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}

	return t.UTC().Format(time.RFC3339)
}

// smsCodeMapSendError maps the error of the message send to the failure reason, and tells whether
// the counters are given back. Only the customer configuration errors of the source are given back:
// they create no message and do not depend on the destination.
func smsCodeMapSendError(err error) (verification.IssueReason, bool) {
	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) {
		switch ve.Reason {
		case "SOURCE_REQUIRED":
			return verification.ReasonSourceRequired, true
		case "SOURCE_NOT_OWNED":
			return verification.ReasonSourceNotOwned, true
		case "SOURCE_INVALID", "DEFAULT_SOURCE_INVALID":
			return verification.ReasonSourceInvalid, true
		case "SOURCE_LOOKUP_FAILED", "DESTINATION_LOOKUP_FAILED":
			return verification.ReasonInternal, false

		// the destination checks of message-manager. They depend on the destination, so the
		// counters are not given back (a refund would let a visitor probe the allowed countries).
		case "DESTINATION_NOT_WHITELISTED":
			return verification.ReasonDestNotAllowed, false
		case "DESTINATION_INVALID", "DESTINATION_TYPE_INVALID":
			return verification.ReasonInvalidNumber, false
		}

		switch ve.Status {
		case cerrors.StatusInternal, cerrors.StatusUnavailable:
			return verification.ReasonInternal, false
		}
		return verification.ReasonSendRejected, false
	}

	// message-manager answers an error that is not typed (the customer identity is not verified,
	// the balance is not enough) with 400.
	if errors.Is(err, requesthandler.ErrBadRequest) {
		return verification.ReasonSendRejected, false
	}

	return verification.ReasonInternal, false
}

// applyVerificationVariables sets the verification state variables of the conversation into the
// variable map of a new activeflow. The verify.* keys that came from the external injection or from
// the inheritance are removed first, so they can not forge a state.
// It is for the conversation reference only; other activeflows are not changed.
func (h *activeflowHandler) applyVerificationVariables(ctx context.Context, af *activeflow.Activeflow, variables map[string]string) {
	if af.ReferenceType != activeflow.ReferenceTypeConversation {
		return
	}

	for k := range variables {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(k)), verification.VariablePrefix) {
			delete(variables, k)
		}
	}

	st, err := h.db.VerificationStatusGet(ctx, af.ReferenceID, smsCodeNow().UTC())
	if err != nil {
		// the activeflow is created without the state. The variables are empty, which is never "verified".
		logrus.WithFields(logrus.Fields{
			"func":          "applyVerificationVariables",
			"activeflow_id": af.ID,
		}).Errorf("Could not get the verification state. err: %v", err)
		return
	}

	variables[verification.VariableState] = string(st.State)
	switch st.State {
	case verification.StatePending:
		variables[verification.VariableExpireAt] = smsCodeFormatTime(st.ExpireAt)

	case verification.StateVerified:
		variables[verification.VariableExpireAt] = smsCodeFormatTime(st.ExpireAt)
		variables[verification.VariablePhoneNumber] = st.PhoneNumber
		logredact.Register(st.PhoneNumber)
	}

	if st.Email == nil {
		return
	}
	variables[verification.VariableEmailState] = string(st.Email.State)
	switch st.Email.State {
	case verification.StatePending:
		variables[verification.VariableEmailExpireAt] = smsCodeFormatTime(st.Email.ExpireAt)

	case verification.StateVerified:
		variables[verification.VariableEmailExpireAt] = smsCodeFormatTime(st.Email.ExpireAt)
		variables[verification.VariableEmail] = st.Email.Email
		logredact.RegisterEmail(st.Email.Email)
	}
}
