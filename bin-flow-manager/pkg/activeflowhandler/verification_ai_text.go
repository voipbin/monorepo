package activeflowhandler

import (
	"regexp"
	"strings"

	"monorepo/bin-flow-manager/models/verification"
)

// Reading a webchat message for a verification that an AI started. The contact and the code may stand inside a
// sentence.

const verificationAIRemoved = "[removed]"

// verificationAIRedactDigits is the number of digits of a group from which the group is removed from the text that
// the AI gets. It is the shortest code length.
const verificationAIRedactDigits = verification.CodeLengthMin

var (
	// verificationAIGroupRegex is a group of digits that may be split by up to three separators.
	verificationAIGroupRegex = regexp.MustCompile(`[0-9](?:[\s\p{Z}\x{200B}\-._,/()~\x{2013}]{0,3}[0-9])*`)
	verificationAIRunRegex   = regexp.MustCompile(`[0-9]+`)
	verificationAIPhoneRegex = regexp.MustCompile(`\+[0-9](?:[ \-]?[0-9]){5,30}`)
	verificationAIEmailRegex = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]*[A-Za-z0-9]`)
)

// verificationAINormalizeText reads full width digits and signs as ASCII.
func verificationAINormalizeText(text string) string {
	return strings.Map(func(r rune) rune {
		if r >= '\uFF01' && r <= '\uFF5E' {
			return r - 0xFEE0
		}
		return r
	}, text)
}

func verificationAICountDigits(s string) int {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n
}

// verificationAIContact returns the phone number (E.164) or the email address of the text, or an empty string.
func verificationAIContact(text string, method verification.Method) string {
	t := verificationAINormalizeText(text)

	if method == verification.MethodEmail {
		for _, candidate := range verificationAIEmailRegex.FindAllString(t, -1) {
			if address, ok := verification.NormalizeEmail(candidate); ok {
				return address
			}
		}
		return ""
	}

	for _, candidate := range verificationAIPhoneRegex.FindAllString(t, -1) {
		if phone, ok := smsCodeNormalizePhone(candidate); ok {
			return phone
		}
	}
	return ""
}

// verificationAICode finds a code of the length in the text. long is true when the text holds a group of at least
// that many digits: such a text must not reach the AI. code is empty when no group has exactly that many digits.
func verificationAICode(text string, length int) (code string, long bool) {
	t := verificationAINormalizeText(text)

	groups := verificationAIGroupRegex.FindAllString(t, -1)
	for _, g := range groups {
		if verificationAICountDigits(g) >= length {
			long = true
		}
	}
	if !long {
		return "", false
	}

	for _, run := range verificationAIRunRegex.FindAllString(t, -1) {
		if len(run) == length {
			return run, true
		}
	}
	for _, g := range groups {
		if verificationAICountDigits(g) == length {
			return strings.Join(verificationAIRunRegex.FindAllString(g, -1), ""), true
		}
	}
	// a code that is split into equal parts and followed by another number: "123 456 5 minutes left?".
	for _, g := range groups {
		parts := verificationAIRunRegex.FindAllString(g, -1)
		joined := ""
		for _, part := range parts {
			if len(part) != len(parts[0]) || len(joined) >= length {
				break
			}
			joined += part
		}
		if len(joined) == length {
			return joined, true
		}
	}

	return "", true
}

// verificationAIWithoutContact removes the email addresses and the phone numbers from the text.
func verificationAIWithoutContact(text string) string {
	t := verificationAINormalizeText(text)
	return verificationAIPhoneRegex.ReplaceAllString(verificationAIEmailRegex.ReplaceAllString(t, " "), " ")
}

// verificationAIRedact removes the email addresses, the phone numbers and the groups of digits from the text.
func verificationAIRedact(text string) string {
	t := verificationAINormalizeText(text)
	t = verificationAIEmailRegex.ReplaceAllString(t, verificationAIRemoved)
	t = verificationAIPhoneRegex.ReplaceAllString(t, verificationAIRemoved)

	return verificationAIGroupRegex.ReplaceAllStringFunc(t, func(g string) string {
		if verificationAICountDigits(g) < verificationAIRedactDigits {
			return g
		}
		return verificationAIRemoved
	})
}

// verificationAIMask masks a phone number or an email address.
func verificationAIMask(target string) string {
	if target == "" {
		return ""
	}
	at := strings.LastIndex(target, "@")
	if at < 0 {
		return smsCodeMaskPhone(target)
	}
	if at == 0 {
		return "***" + target[at:]
	}

	return target[:1] + "***" + target[at:]
}
