package activeflowhandler

import (
	"context"
	"regexp"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/sirupsen/logrus"

	cvmessage "monorepo/bin-conversation-manager/models/message"

	"monorepo/bin-flow-manager/models/activeflow"
	"monorepo/bin-flow-manager/models/verification"
)

// The code that the email verification actions have in common. See
// docs/plans/VOIP-1853-email-verification-design.md.
//
// Logging rule: nothing here logs a prompt, an email address, the message of the visitor or a code.

const (
	// verificationVariableCollectEmail is the variable that email_collect writes the address to.
	verificationVariableCollectEmail = "voipbin.collect.email"

	// verificationVariableMessageID is the variable that holds the id of the visitor message.
	verificationVariableMessageID = "voipbin.conversation_message.id"

	// verificationOptionSubject and verificationOptionEmail are keys of the option of email_verification.
	verificationOptionSubject = "subject"
	verificationOptionEmail   = "email"

	// verificationOptionEmailFromCollect is an internal key of the option of email_verification. It is written by the
	// substitution of the option, whatever the stored option holds: it is true when the email option is the address
	// that the visitor typed.
	verificationOptionEmailFromCollect = "email_from_collect"

	verificationTemplateCollectEmail = "${" + verificationVariableCollectEmail + "}"
)

// outcomes of the metrics that only the email actions have
const (
	verificationOutcomeAskEmail     = "ask_email"
	verificationOutcomeInvalidEmail = "invalid_email"
	verificationOutcomeWaiting      = "waiting"
	verificationOutcomeNoResend     = "no_resend"
)

var (
	promEmailVerificationTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "email_verification_total",
			Help:      "Total number of the steps that email_verification handled. The outcome label is one of the fixed values.",
		},
		[]string{"outcome"},
	)

	promEmailCollectTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "email_collect_total",
			Help:      "Total number of the runs of email_collect. The outcome label is collected, invalid_email, ask_email, ignored or error.",
		},
		[]string{"outcome"},
	)
)

func init() {
	prometheus.MustRegister(
		promEmailVerificationTotal,
		promEmailCollectTotal,
	)
}

// emailVisitorText returns the text of the visitor message as it was received: an address is taken from the message
// itself. The message must be an incoming message of this conversation.
func (h *activeflowHandler) emailVisitorText(ctx context.Context, af *activeflow.Activeflow) (string, error) {
	vars, err := h.variableHandler.Get(ctx, af.ID)
	if err != nil {
		return "", errors.Wrap(err, "could not get the variables")
	}

	id := uuid.FromStringOrNil(vars.Variables[verificationVariableMessageID])
	if id == uuid.Nil {
		return "", errors.New("the run has no visitor message")
	}

	filters := map[cvmessage.Field]any{
		cvmessage.FieldID:             id,
		cvmessage.FieldConversationID: af.ReferenceID,
		cvmessage.FieldDirection:      cvmessage.DirectionIncoming,
		cvmessage.FieldDeleted:        false,
	}
	messages, err := h.reqHandler.ConversationV1MessageList(ctx, "", 1, filters)
	if err != nil {
		return "", errors.Wrap(err, "could not get the visitor message")
	}
	if len(messages) != 1 || messages[0].ID != id || messages[0].ConversationID != af.ReferenceID || messages[0].Direction != cvmessage.DirectionIncoming {
		return "", errors.Errorf("the visitor message was not found. message_id: %s", id)
	}

	return messages[0].Text, nil
}

// emailVerificationScrubText empties the variable of the text of the visitor when it holds a code, a phone number or
// an email address. An error means that the text could not be removed: the gate must not be opened.
func (h *activeflowHandler) emailVerificationScrubText(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, text string) error {
	if !verificationSensitive(text) && !verification.EmailInText(text) {
		return nil
	}

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, map[string]string{verificationVariableText: ""}); errSet != nil {
		log.Errorf("Could not remove the text of the visitor. err: %v", errSet)
		return errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	return nil
}

// emailRegexDigitRun matches a text that holds four or more digits, which can be a code written inside a sentence.
var emailRegexDigitRun = regexp.MustCompile(`[0-9](?:[ \-]?[0-9]){3,}`)

// emailVerificationScrubOpen empties the text of the visitor at an exit where the visitor is not verified. Besides
// the texts of emailVerificationScrubText it removes a text that holds a code inside other words.
func (h *activeflowHandler) emailVerificationScrubOpen(ctx context.Context, log *logrus.Entry, af *activeflow.Activeflow, text string) error {
	if !emailRegexDigitRun.MatchString(text) {
		return h.emailVerificationScrubText(ctx, log, af, text)
	}

	if errSet := h.variableHandler.SetVariable(ctx, af.ID, map[string]string{verificationVariableText: ""}); errSet != nil {
		log.Errorf("Could not remove the text of the visitor. err: %v", errSet)
		return errors.Wrap(errSet, "could not remove the text of the visitor")
	}

	return nil
}

// emailMayHold tells whether the text can hold an email address.
func emailMayHold(text string) bool {
	return strings.Contains(text, "@")
}
