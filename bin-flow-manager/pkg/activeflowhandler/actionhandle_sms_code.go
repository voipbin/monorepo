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

// smsCodeSenderNoteKR is the note for destinations in +82, where the sender number is shown with
// an international prefix.
const smsCodeSenderNoteKR = "The sender number may appear with an international prefix such as 006."

var (
	// smsCodePhoneInputRegex is the raw format of the phone number input. It is checked before
	// the normalization, which drops every character that is not a digit, so free text that
	// contains digits can not become a number.
	smsCodePhoneInputRegex = regexp.MustCompile(`^\+[0-9][0-9 \-]{5,30}$`)

	smsCodeCodeRegex  = regexp.MustCompile(`^[0-9]{6}$`)
	smsCodeBrandRegex = regexp.MustCompile(`^[A-Za-z0-9 .,&'\-]{1,30}$`)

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

	var opt action.OptionSMSCodeIssue
	if errOpt := smsCodeParseOption(af.CurrentAction.Option, &opt); errOpt != nil {
		log.Errorf("Could not parse the sms_code_issue option. err: %v", errOpt)
		return fail(verification.ReasonInternal)
	}
	// the shared debug logs print the substituted options and the variables. The values of this
	// action are registered so the log hook removes them (see pkg/logredact). The visitor text is
	// registered only after it is a phone number; any other text is not a secret of this action.

	// the verification is for webchat conversations only.
	if af.ReferenceType != activeflow.ReferenceTypeConversation {
		return fail(verification.ReasonNotSupported)
	}
	cv, errGet := h.reqHandler.ConversationV1ConversationGet(ctx, af.ReferenceID)
	if errGet != nil {
		log.Errorf("Could not get the conversation. err: %v", errGet)
		return fail(verification.ReasonInternal)
	}
	if cv.CustomerID != af.CustomerID || cv.Type != cvconversation.TypeWebchat {
		return fail(verification.ReasonNotSupported)
	}
	widgetID := uuid.FromStringOrNil(cv.Self.Target)
	if widgetID == uuid.Nil {
		log.Errorf("Could not parse the widget id of the conversation. conversation_id: %s", cv.ID)
		return fail(verification.ReasonInternal)
	}

	// the phone number
	phone, ok := smsCodeNormalizePhone(opt.PhoneNumber)
	if !ok {
		return fail(verification.ReasonInvalidNumber)
	}
	logredact.Register(phone, opt.PhoneNumber)
	log = log.WithField("phone", smsCodeMaskPhone(phone))

	code, errCode := smsCodeGenerate()
	if errCode != nil {
		log.Errorf("Could not generate the code. err: %v", errCode)
		return fail(verification.ReasonInternal)
	}
	logredact.Register(code)

	params := &verification.ReserveParams{
		ConversationID: af.ReferenceID,
		CustomerID:     af.CustomerID,
		WidgetID:       widgetID,
		Phone:          phone,
		Code:           code,
		IssueID:        uuid.Must(uuid.NewV4()).String(),
		Now:            smsCodeNow().UTC(),
	}

	// from here on the store may be changed, so a failure writes the state of the store.
	failStored := func(reason verification.IssueReason) (verification.IssueReason, map[string]string) {
		res, vars := fail(reason)
		h.smsCodeAddStoredState(ctx, log, af.ReferenceID, vars)
		return res, vars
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

	case verification.ReserveRateLimited:
		log.Infof("The verification issue is rate limited. limit: %s", reserved.Detail)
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

	// send the sms. The body is fixed: the code and the validated brand are the only variable parts.
	var source *commonaddress.Address
	if opt.Source != nil && opt.Source.Target != "" {
		tmp := *opt.Source
		if tmp.Type == commonaddress.TypeNone {
			tmp.Type = commonaddress.TypeTel
		}
		source = &tmp
	}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: phone}}
	body := smsCodeBuildBody(opt.Brand, code)

	if _, errSend := h.reqHandler.MessageV1MessageSend(ctx, uuid.Nil, af.CustomerID, source, destinations, body); errSend != nil {
		reason, refund := smsCodeMapSendError(errSend)
		log.Infof("Could not send the verification sms. reason: %s, err: %v", reason, errSend)

		// the sms may have been sent when the result of the request is not known; the pending
		// state is cancelled anyway, the visitor asks again.
		if _, errCancel := h.db.VerificationCancel(ctx, params, refund); errCancel != nil {
			log.Errorf("Could not cancel the verification. err: %v", errCancel)
		}
		return failStored(reason)
	}

	return "", map[string]string{
		verification.VariableState:       string(verification.StatePending),
		verification.VariableExpireAt:    params.Now.Add(verification.CodeTTL).Format(time.RFC3339),
		verification.VariableIssueResult: string(verification.IssueResultSent),
		verification.VariableIssueReason: "",
		verification.VariableSenderNote:  smsCodeSenderNote(phone),
	}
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

	// the code is never sent to the store when it is not 6 digits.
	code := strings.TrimSpace(opt.Code)
	formatOK := smsCodeCodeRegex.MatchString(code)
	if !formatOK {
		code = ""
	} else {
		logredact.Register(code)
	}

	res, errVerify := h.db.VerificationVerify(ctx, af.ReferenceID, code, formatOK, smsCodeNow().UTC())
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

// smsCodeGenerate returns a uniformly random 6 digit code (leading zeros are kept).
func smsCodeGenerate() (string, error) {
	n, err := rand.Int(smsCodeRandReader, big.NewInt(1000000))
	if err != nil {
		return "", errors.Wrap(err, "could not read the random number")
	}

	return fmt.Sprintf("%06d", n.Int64()), nil
}

// smsCodeBuildBody returns the fixed message. The visitor input is never part of it.
func smsCodeBuildBody(brand string, code string) string {
	prefix := ""
	if smsCodeBrandRegex.MatchString(brand) {
		prefix = "[" + brand + "] "
	}

	return fmt.Sprintf(
		"%sYour verification code is %s. It expires in %d minutes. If you did not request it, ignore this message.",
		prefix,
		code,
		int(verification.CodeTTL.Minutes()),
	)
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
}
