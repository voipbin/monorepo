package emailhandler

import (
	"regexp"
	"strings"

	"monorepo/bin-email-manager/models/email"
)

// The texts that a provider answers are not under our control: they can repeat the addresses and, for a rejected
// message, parts of it. They are scrubbed before they are logged.

const scrubbed = "[redacted]"

var (
	regexScrubAddress = regexp.MustCompile(`[^\s<>()\[\],;:"'\\]+@[^\s<>()\[\],;:"'\\]+`)
	// a verification code has 4 to 8 digits; every longer run of digits is removed too.
	regexScrubDigits = regexp.MustCompile(`[0-9]{4,}`)
)

// scrubAddresses removes the email addresses from the text.
func scrubAddresses(text string, e *email.Email) string {
	if e != nil {
		for _, d := range e.Destinations {
			if d.Target != "" {
				text = strings.ReplaceAll(text, d.Target, scrubbed)
			}
		}
	}

	return regexScrubAddress.ReplaceAllString(text, scrubbed)
}

// scrubContent removes the subject, the content and every run of digits from the text. It is for a redacted send,
// whose text holds a code.
func scrubContent(text string, e *email.Email) string {
	for _, v := range []string{e.Content, e.Subject} {
		if v != "" {
			text = strings.ReplaceAll(text, v, scrubbed)
		}
	}

	return regexScrubDigits.ReplaceAllString(text, scrubbed)
}
