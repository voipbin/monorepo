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
)

// The code that the actions verification_check, phone_number_collect and sms_verification have in common. See
// docs/plans/VOIP-1811-three-actions-design.md.
//
// The three actions handle one step per visitor message: the webchat starts a new activeflow for every message
// (except while the conversation is assigned to an agent), and the state of the verification lives in redis. The text of the visitor is read from a variable and is never an
// option of an action, so it is not stored in the executed actions, the webhooks or the logs. Logging rule: nothing
// here logs a prompt, a full phone number or a code.

// verificationVariableText is the variable that holds the text of the visitor message.
const verificationVariableText = "voipbin.conversation_message.text"

// verificationVariableCollectPhone is the variable that phone_number_collect writes the phone number to.
const verificationVariableCollectPhone = "voipbin.collect.phone_number"

// verificationOptionPrompts is the key of the prompts in the options.
const verificationOptionPrompts = "prompts"

// outcomes of the metrics. They are fixed, there is no customer or visitor data in a label.
const (
	verificationOutcomeVerified      = "verified"
	verificationOutcomeCodeSent      = "code_sent"
	verificationOutcomeWrongCode     = "wrong_code"
	verificationOutcomeRetry         = "retry"
	verificationOutcomeAskPhone      = "ask_phone"
	verificationOutcomeInvalidNumber = "invalid_number"
	verificationOutcomeFailed        = "failed"
	verificationOutcomeError         = "error"
	verificationOutcomePending       = "pending"
	verificationOutcomeNone          = "none"
	verificationOutcomeCollected     = "collected"
	verificationOutcomeIgnored       = "ignored"
)

var (
	promSMSVerificationTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "sms_verification_total",
			Help:      "Total number of the steps that sms_verification handled. The outcome label is one of the fixed values.",
		},
		[]string{"outcome"},
	)

	promVerificationCheckTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "verification_check_total",
			Help:      "Total number of the runs of verification_check. The outcome label is verified, pending, failed, none or error. The outcome failed is a conversation whose failure is kept; it goes to the same target as pending.",
		},
		[]string{"outcome"},
	)

	promPhoneNumberCollectTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "phone_number_collect_total",
			Help:      "Total number of the runs of phone_number_collect. The outcome label is collected, invalid_number, ask_phone, ignored or error.",
		},
		[]string{"outcome"},
	)
)

func init() {
	prometheus.MustRegister(
		promSMSVerificationTotal,
		promVerificationCheckTotal,
		promPhoneNumberCollectTotal,
	)
}

// verificationShape is what the text of the visitor looks like.
type verificationShape int

const (
	verificationShapeOther        verificationShape = iota // a question or anything else
	verificationShapePhone                                 // a phone number with + and the country code
	verificationShapeInvalidPhone                          // looks like a phone number but can not be used
)

var (
	verificationRegexCodeChars  = regexp.MustCompile(`^[0-9][0-9 \-]*$`)
	verificationRegexNumberLike = regexp.MustCompile(`^[0-9 ()\-.]+$`)
	verificationRegexPlusLike   = regexp.MustCompile(`^\+[0-9 ()\-.]+$`)
	verificationRegexDigit      = regexp.MustCompile(`[0-9]`)
)

// verificationClassifyPhone decides whether the text is a phone number. It returns the normalized number for
// verificationShapePhone. A phone number is a text that starts with + and passes the normalization. A text that looks
// like one but can not be used is verificationShapeInvalidPhone: it starts with + followed only by digits and
// separators, or it has no + and is only digits and separators with at least 9 digits (7 when there are separators).
func verificationClassifyPhone(text string) (verificationShape, string) {
	t := strings.TrimSpace(text)
	if t == "" {
		return verificationShapeOther, ""
	}

	if strings.HasPrefix(t, "+") {
		if phone, ok := smsCodeNormalizePhone(t); ok {
			return verificationShapePhone, phone
		}
		if verificationRegexPlusLike.MatchString(t) {
			return verificationShapeInvalidPhone, ""
		}
		return verificationShapeOther, ""
	}

	if verificationRegexNumberLike.MatchString(t) {
		digits := len(verificationRegexDigit.FindAllString(t, -1))
		if digits >= 9 || (digits >= 7 && strings.Trim(t, "0123456789") != "") {
			return verificationShapeInvalidPhone, ""
		}
	}

	return verificationShapeOther, ""
}

// verificationCodeShape returns the code without separators when the text is a code: 4 to 8 digits, spaces and
// hyphens allowed.
func verificationCodeShape(text string) (string, bool) {
	t := strings.TrimSpace(text)
	if !verificationRegexCodeChars.MatchString(t) {
		return "", false
	}

	compact := strings.NewReplacer(" ", "", "-", "").Replace(t)
	if !smsCodeCodeRegex.MatchString(compact) {
		return "", false
	}

	return compact, true
}

// verificationSensitive tells whether the text of the visitor is a code or a phone number (or looks like one), the
// texts that the next actions must not see.
func verificationSensitive(text string) bool {
	if _, ok := verificationCodeShape(text); ok {
		return true
	}

	shape, _ := verificationClassifyPhone(text)
	return shape != verificationShapeOther
}

// verificationGetText reads the text of the visitor message. Not being able to read it is an error: the step is not
// known.
func (h *activeflowHandler) verificationGetText(ctx context.Context, af *activeflow.Activeflow) (string, error) {
	vars, err := h.variableHandler.Get(ctx, af.ID)
	if err != nil {
		return "", errors.Wrap(err, "could not get the variables")
	}

	return vars.Variables[verificationVariableText], nil
}

// verificationScrubText empties the variable of the text of the visitor when the text is a code or a phone number (or
// looks like one). A text that is a question stays, for the actions that follow. An error means that the text could
// not be removed: the gate must not be opened.
func (h *activeflowHandler) verificationScrubText(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, text string) error {
	if !verificationSensitive(text) {
		return nil
	}

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, map[string]string{verificationVariableText: ""}); errSet != nil {
		log.Errorf("Could not remove the text of the visitor. err: %v", errSet)
		return errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	return nil
}

// verificationCloseRound ends the run of the activeflow for this message.
func (h *activeflowHandler) verificationCloseRound(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow) error {
	if errPush := h.PushStack(ctx, af, uuid.Nil, []action.Action{action.ActionFinish}); errPush != nil {
		log.Errorf("Could not end the run. err: %v", errPush)
		return errors.Wrap(errPush, "could not end the run")
	}

	return nil
}

// verificationGoToTarget moves the run to the action with the given id. It returns false without an error when there
// is no such target or it can not be found (the caller decides what to do then). An error means that the move could
// not be set, so the gate could not be closed. beforeMove is called after the target is found and before the move; its
// error stops the move.
func (h *activeflowHandler) verificationGoToTarget(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, targetID uuid.UUID, beforeMove func() error) (bool, error) {
	if targetID == uuid.Nil {
		return false, nil
	}

	targetStackID, target, errGet := h.stackmapHandler.GetAction(af.StackMap, af.CurrentStackID, targetID, false)
	if errGet != nil {
		log.Errorf("Could not find the target. err: %v", errGet)
		return false, nil
	}

	if beforeMove != nil {
		if errBefore := beforeMove(); errBefore != nil {
			return false, errBefore
		}
	}

	af.ForwardStackID = targetStackID
	af.ForwardActionID = target.ID
	if errSet := h.updateStackProgress(ctx, af); errSet != nil {
		log.Errorf("Could not move to the target. err: %v", errSet)
		return false, errors.Wrap(errSet, "could not move to the target")
	}

	return true, nil
}

// verificationPromptTemplateFrom returns the template of a prompt and whether it is sent. A nil prompt is the default
// text of the key, an empty string is not sent.
func verificationPromptTemplateFrom(defaults map[string]string, prompt *string, key string) (string, bool) {
	if prompt == nil {
		return defaults[key], true
	}

	return *prompt, *prompt != ""
}

// verificationPrompt sends the prompt to the visitor. The template is substituted now, with the variables of the
// activeflow in which the code and the text of the visitor are empty. A text that is longer than the limit after the
// substitution is replaced by the default text of the key. A failure is only logged.
func (h *activeflowHandler) verificationPrompt(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, prompt *string, key string) {
	h.verificationPromptFrom(ctx, log, af, verification.DefaultPrompts, prompt, key)
}

// verificationPromptFrom is verificationPrompt with the default texts to use.
func (h *activeflowHandler) verificationPromptFrom(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, defaults map[string]string, prompt *string, key string) {
	tmpl, send := verificationPromptTemplateFrom(defaults, prompt, key)
	if !send {
		return
	}

	text := tmpl
	if strings.Contains(tmpl, "${") {
		vars, errGet := h.variableHandler.Get(ctx, af.ID)
		if errGet != nil {
			log.Errorf("Could not get the variables for the prompt. The default text is sent. err: %v", errGet)
			text = defaults[key]
		} else {
			cp := &variable.Variable{ID: vars.ID, Variables: make(map[string]string, len(vars.Variables)+2)}
			for k, v := range vars.Variables {
				cp.Variables[k] = v
			}
			cp.Variables[verification.VariableCode] = ""
			cp.Variables[verificationVariableText] = ""

			tmp := map[string]any{"text": tmpl}
			h.variableHandler.SubstituteOption(ctx, tmp, cp)
			text, _ = tmp["text"].(string)
		}
	}

	if strings.TrimSpace(text) == "" {
		return
	}
	if verificationLength(text) > verification.PromptMaxLength {
		text = defaults[key]
	}

	if _, errSend := h.reqHandler.ConversationV1MessageSend(ctx, af.ReferenceID, text, nil); errSend != nil {
		log.Errorf("Could not send the prompt. key: %s, err: %v", key, errSend)
	}
}

// verificationLength returns the length in UTF-16 code units.
func verificationLength(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}

	return n
}

// verificationOptionCopy returns a copy of the option in which an empty string target is left out (a field that an
// editor left empty is no target).
func verificationOptionCopy(option map[string]any, targets ...string) map[string]any {
	out := make(map[string]any, len(option))
	for k, v := range option {
		out[k] = v
	}
	for _, key := range targets {
		if s, ok := out[key].(string); ok && s == "" {
			delete(out, key)
		}
	}

	return out
}
