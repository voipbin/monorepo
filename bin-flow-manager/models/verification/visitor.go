package verification

// The visitor_verification action: one action for the verification by SMS or email. It uses the stores, limits and
// variables of sms_verification and email_verification.

// list of the prompt keys that only visitor_verification has. They are the ask and the invalid text of both methods.
const (
	PromptKeyAskContact     = "ask_contact"
	PromptKeyInvalidContact = "invalid_contact"
)

// The defaults of visitor_verification that are not the ones of sms_verification.
const (
	VisitorMaxRetriesDefault  = 1   // sends again after the first send, when the option is left out
	VisitorCodeTimeoutDefault = 600 // seconds
)

// VisitorVerificationPromptKeys are the keys of the prompts option of visitor_verification.
var VisitorVerificationPromptKeys = []string{
	PromptKeyAskContact,
	PromptKeyInvalidContact,
	PromptKeyCodeSent,
	PromptKeyWrongCode,
	PromptKeyWaiting,
	PromptKeyNoResend,
	PromptKeyRetry,
	PromptKeyVerified,
	PromptKeyFailed,
}

// VisitorVerifiedPrompts holds the default text of the verified prompt of visitor_verification. The run ends after it,
// so it asks the visitor to go on. Every other prompt has the default text of the method.
var VisitorVerifiedPrompts = map[string]string{
	PromptKeyVerified: "Thank you. You are verified. How can we help you?",
}
