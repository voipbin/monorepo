package aicallhandler

import (
	"context"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	cvmessage "monorepo/bin-conversation-manager/models/message"

	"github.com/pkg/errors"

	"monorepo/bin-ai-manager/models/aicall"
)

// A web chat visitor is known only by a session id, so case_create needs an
// email address the visitor typed
// (docs/plans/2026-12-28-require-visitor-email-for-webchat-ai-case-design.md).
const (
	// caseCreateVisitorMessageLimit is the number of the newest visitor
	// messages that are searched for an address.
	caseCreateVisitorMessageLimit = 100

	msgCaseCreateNoVisitorEmail     = "No case was created: the visitor has not typed an email address in this web chat. A case can be created only after the visitor types their email address in a chat message."
	msgCaseCreateMessagesUnreadable = "No case was created: the messages of this web chat could not be read, so the visitor's email address could not be checked."
)

// emailInTextRegex finds address candidates in free text. It is ASCII only, so a
// candidate ends at punctuation, "=", angle brackets and Hangul.
var emailInTextRegex = regexp.MustCompile(`[A-Za-z0-9._%+'-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)+`)

// findEmailAddresses returns the valid email addresses of the text, normalized,
// in the order written.
func findEmailAddresses(text string) []string {
	res := []string{}
	for _, loc := range emailInTextRegex.FindAllStringIndex(text, -1) {
		if isPartOfLongerAddress(text[:loc[0]], text[loc[1]:]) {
			continue
		}

		candidate := strings.TrimRight(strings.TrimLeft(text[loc[0]:loc[1]], ".'"), "-")
		address, err := normalizeDraftEmailAddress(candidate)
		if err != nil {
			continue
		}
		res = append(res, address)
	}

	return res
}

// isPartOfLongerAddress tells whether the text around a candidate shows that the
// candidate is only a piece of an address the pattern cannot read, for example
// an internationalized one. Such a piece would be somebody else's address.
func isPartOfLongerAddress(before string, after string) bool {
	if r, _ := utf8.DecodeLastRuneInString(before); isNonASCIILatin(r) {
		return true
	}
	// a decomposed letter: the base letter followed by its combining marks
	if base := strings.TrimRightFunc(before, isCombiningMark); base != before {
		if r, _ := utf8.DecodeLastRuneInString(base); unicode.Is(unicode.Latin, r) {
			return true
		}
	}

	after = strings.TrimLeft(after, ".-")
	if rest, ok := strings.CutPrefix(after, "_"); ok {
		r, _ := utf8.DecodeRuneInString(rest)
		return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r))
	}

	r, _ := utf8.DecodeRuneInString(after)
	return isNonASCIILatin(r) || isCombiningMark(r)
}

// isCombiningMark excludes the variation selectors: they follow an emoji or a
// symbol and are not part of a letter.
func isCombiningMark(r rune) bool {
	return unicode.Is(unicode.Mn, r) && !unicode.Is(unicode.Variation_Selector, r)
}

func isNonASCIILatin(r rune) bool {
	return r >= utf8.RuneSelf && unicode.Is(unicode.Latin, r)
}

// getVisitorEmails returns the email addresses the visitor typed in the
// conversation of the AIcall, and the latest of them ("" when there is none).
// Only incoming messages count: the AI and the agents also write addresses.
func (h *aicallHandler) getVisitorEmails(ctx context.Context, c *aicall.AIcall) (map[string]bool, string, error) {
	filters := map[cvmessage.Field]any{
		cvmessage.FieldConversationID: c.ReferenceID,
		cvmessage.FieldCustomerID:     c.CustomerID,
		cvmessage.FieldDirection:      cvmessage.DirectionIncoming,
		cvmessage.FieldDeleted:        false,
	}

	msgs, err := h.reqHandler.ConversationV1MessageList(ctx, "", caseCreateVisitorMessageLimit, filters)
	if err != nil {
		return nil, "", errors.Wrapf(err, "could not list the visitor messages. conversation_id: %s", c.ReferenceID)
	}

	typed := map[string]bool{}
	latest := ""
	// newest first
	for _, m := range msgs {
		if m.Direction != cvmessage.DirectionIncoming {
			continue
		}

		addresses := findEmailAddresses(m.Text)
		for _, address := range addresses {
			typed[address] = true
		}
		if latest == "" && len(addresses) > 0 {
			latest = addresses[len(addresses)-1]
		}
	}

	return typed, latest, nil
}

// caseDetailWithEmail keeps the detail as it is when it already holds an address
// the visitor typed. Otherwise it puts the latest one in front.
func caseDetailWithEmail(detail string, typed map[string]bool, latest string) string {
	for _, address := range findEmailAddresses(detail) {
		if typed[address] {
			return detail
		}
	}

	res := "Email: " + latest
	if detail != "" {
		res += "\n" + detail
	}

	return res
}
