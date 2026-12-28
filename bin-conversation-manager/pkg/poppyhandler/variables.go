package poppyhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"monorepo/bin-conversation-manager/models/poppy"
)

// flow variables that carry the sign-in state of the message that started a flow. The prefix
// "voipbin.poppy." can only be written through the reserved write path.
const (
	variablePoppySignedIn    = "voipbin.poppy.signed_in"
	variablePoppyScope       = "voipbin.poppy.scope"
	variablePoppyPhoneNumber = "voipbin.poppy.phone_number"
	variablePoppyEmail       = "voipbin.poppy.email"
	variablePoppyMethod      = "voipbin.poppy.sign_in_method"
	variablePoppyHistory     = "voipbin.poppy.history"
)

// signInVariables returns the sign-in variables of a message of the request. Every variable is always
// set, so a signed out message carries empty values.
func (h *poppyHandler) signInVariables(ctx context.Context, owner *poppy.Owner, conversationID uuid.UUID) map[string]string {
	res := map[string]string{
		variablePoppySignedIn:    strconv.FormatBool(owner.SignIn != nil),
		variablePoppyScope:       accountScope(owner),
		variablePoppyPhoneNumber: owner.PhoneNumber(),
		variablePoppyEmail:       owner.Email(),
		variablePoppyMethod:      signInMethod(owner),
		variablePoppyHistory:     "",
	}

	if owner.SignIn == nil || !slices.Contains(owner.SignIn.Scopes, pmpoppy.ScopeHistory) {
		return res
	}

	messages, err := h.db.PoppyHistoryList(ctx, owner.CustomerID, owner.PoppyID, owner.Account(), conversationID, poppy.HistoryMax)
	if err != nil {
		// the flow runs with an empty history. The error is of the storage and holds no message text.
		logrus.WithField("conversation_id", conversationID).Errorf("Could not get the history. err: %v", err)
		return res
	}
	res[variablePoppyHistory] = encodeHistory(messages, poppy.HistoryMaxBytes)

	return res
}

// signInMethod returns how the request is signed in, or an empty string for a signed out request.
func signInMethod(owner *poppy.Owner) string {
	if owner.SignIn == nil {
		return ""
	}
	method, _ := pmpoppy.MethodOfAccount(owner.SignIn.PhoneNumber, owner.SignIn.Email)
	return string(method)
}

// encodeHistory returns the messages, given newest first, as a JSON array ordered oldest first that fits
// in maxBytes: the oldest messages are dropped first, and the text of a single message that does not fit
// is cut. It returns an empty string when there is no message.
func encodeHistory(newestFirst []*poppy.HistoryMessage, maxBytes int) string {
	if len(newestFirst) == 0 {
		return ""
	}

	messages := make([]poppy.HistoryMessage, 0, len(newestFirst))
	for _, m := range slices.Backward(newestFirst) {
		messages = append(messages, *m)
	}

	for {
		res := marshalHistory(messages)
		if len(res) <= maxBytes {
			return res
		}
		if len(messages) > 1 {
			messages = messages[1:]
			continue
		}

		text := messages[0].Text
		if text == "" {
			return ""
		}
		// every cut byte of the text shortens the encoding by one byte or more.
		cut := max(len(text)-(len(res)-maxBytes), 0)
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		messages[0].Text = text[:cut]
	}
}

func marshalHistory(messages []poppy.HistoryMessage) string {
	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	// a slice of plain string fields always encodes.
	_ = enc.Encode(messages)

	return strings.TrimSuffix(buf.String(), "\n")
}
