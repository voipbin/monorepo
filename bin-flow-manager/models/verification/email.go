package verification

import (
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
)

// The webchat email verification (email_collect, email_verification). The state is kept apart from the state of the
// SMS verification. See docs/plans/VOIP-1853-email-verification-design.md.

// Method is the way a visitor is verified.
type Method string

// list of methods. An empty method is MethodSMS.
const (
	MethodSMS   Method = "sms"
	MethodEmail Method = "email"
)

// ReasonInvalidEmail is the issue reason of email_verification for an address that can not be used.
const ReasonInvalidEmail IssueReason = "invalid_email"

// list of variable names of the email verification
const (
	VariableEmail         = "verify.email"
	VariableEmailState    = "verify.email_state"
	VariableEmailExpireAt = "verify.email_expire_at"
)

// The limits of the options of email_verification.
const (
	MaxRetriesEmailDefault  = 1   // sends again after the first send, when the option is left out
	CodeTimeoutEmailDefault = 600 // seconds; an email can be late
	SubjectMaxLength        = 200
	EmailBodyMaxLength      = 5000
	EmailOptionMaxLength    = 256
	EmailAddressMaxLength   = 254
	emailLocalMaxLength     = 64
)

// The texts of the email that are used when the option is left out.
const (
	DefaultEmailSubject = "Your verification code"
	DefaultEmailMessage = "Your verification code is " + CodePlaceholder + "."
)

// list of the prompt keys that only the email actions have
const (
	PromptKeyAskEmail     = "ask_email"
	PromptKeyInvalidEmail = "invalid_email"
	PromptKeyWaiting      = "waiting"
	PromptKeyNoResend     = "no_resend"
)

// EmailCollectPromptKeys are the keys of the prompts option of email_collect.
var EmailCollectPromptKeys = []string{
	PromptKeyAskEmail,
	PromptKeyInvalidEmail,
}

// EmailVerificationPromptKeys are the keys of the prompts option of email_verification.
var EmailVerificationPromptKeys = []string{
	PromptKeyCodeSent,
	PromptKeyWrongCode,
	PromptKeyWaiting,
	PromptKeyNoResend,
	PromptKeyRetry,
	PromptKeyVerified,
	PromptKeyFailed,
}

// DefaultEmailPrompts are the texts that are sent when a key of a prompts option of the email actions is left out.
var DefaultEmailPrompts = map[string]string{
	PromptKeyAskEmail:     "Please enter your email address, for example name@example.com.",
	PromptKeyInvalidEmail: "That email address is not valid. Please enter one address, for example name@example.com.",
	PromptKeyCodeSent:     "We sent a verification code to your email. Please enter it here. It can take a few minutes, so check your spam folder too. To get a new code, send your email address again.",
	PromptKeyWrongCode:    "That is not a valid code. Please enter the code from the latest email we sent.",
	PromptKeyWaiting:      "Please enter the code from the email we sent. If it has not arrived, check your spam folder or send your email address again.",
	PromptKeyNoResend:     "We cannot send another code now. Please check your spam folder and enter the code from the latest email.",
	PromptKeyRetry:        "We could not complete this step. Please wait a moment, then send your email address again to get a new code.",
	PromptKeyVerified:     "Thank you. Your email address is verified.",
	PromptKeyFailed:       "We could not verify your email address. Please try again later.",
}

// EmailPattern matches a text that looks like an email address inside a longer text. It is used to keep addresses
// out of the logs and out of the text of the visitor, not to validate an address.
const EmailPattern = `[^\s<>()\[\],;:"@]+@[^\s<>()\[\],;:"@]+\.[^\s<>()\[\],;:"@]+`

var (
	emailInTextRegex = regexp.MustCompile(EmailPattern)
	emailDomainRegex = regexp.MustCompile(`^[A-Za-z0-9\-]+(\.[A-Za-z0-9\-]+)+$`)
)

// EmailInText tells whether the text holds something that looks like an email address.
func EmailInText(text string) bool {
	return emailInTextRegex.MatchString(text)
}

// NormalizeEmail returns the address when the whole input, without the surrounding spaces, is exactly one plain
// address: no display name, no angle brackets, no comment and no list. "$", "{" and "}" are refused, so an address
// can not hold a variable reference.
func NormalizeEmail(input string) (string, bool) {
	s := strings.TrimSpace(input)
	if s == "" || len(s) > EmailAddressMaxLength || strings.ContainsAny(s, "${}") {
		return "", false
	}
	for _, r := range s {
		if r > unicode.MaxASCII || r <= ' ' {
			return "", false
		}
	}

	parsed, err := mail.ParseAddress(s)
	if err != nil || parsed.Name != "" || parsed.Address != s {
		return "", false
	}

	at := strings.LastIndex(s, "@")
	if at <= 0 || at > emailLocalMaxLength || !emailDomainRegex.MatchString(s[at+1:]) {
		return "", false
	}

	return s, true
}

// EmailLimitKey returns the form of the address that the send limits count: lower case, without the "+" part of the
// local part.
func EmailLimitKey(address string) string {
	s := strings.ToLower(address)
	at := strings.LastIndex(s, "@")
	if at < 0 {
		return s
	}

	local := s[:at]
	if plus := strings.Index(local, "+"); plus > 0 {
		local = local[:plus]
	}

	return local + s[at:]
}

// EmailStatus is the stored state of the email verification of a conversation.
type EmailStatus struct {
	State    State
	Email    string // only for the verified state
	ExpireAt time.Time
}

// EmailProgress is the Progress of the email verification.
type EmailProgress struct {
	State              State
	PendingEmail       string // the address of the pending code
	Email              string // the verified address
	ExpireAt           time.Time
	ConversationIssues int
	Expired            bool // the state is pending and the code expired

	// FromVisitor is true when the address of the pending code is one that the visitor typed, not one that the flow
	// decided. Only such an address can be replaced by the visitor.
	FromVisitor bool
}

// EmailVerified is the result of a check of the email verification.
type EmailVerified struct {
	Result            VerifyResult
	Email             string
	ExpireAt          time.Time
	RemainingAttempts int
}
