// Package verification holds the constants and value types of the webchat SMS verification code
// actions (sms_code_issue, sms_code_verify). The state itself lives in redis; see
// docs/plans/VOIP-1807-webchat-sms-verification-design.md.
package verification

import (
	"time"

	"github.com/gofrs/uuid"
)

// State is the verification state of a conversation.
type State string

// list of states
const (
	StateNone     State = "none"     // nothing issued, expired, locked or lost
	StatePending  State = "pending"  // a code was issued and waits for the check
	StateVerified State = "verified" // the code was checked
)

// IssueResult is the value of the verify.issue_result variable.
type IssueResult string

// list of issue results
const (
	IssueResultSent   IssueResult = "sent"
	IssueResultFailed IssueResult = "failed"
)

// IssueReason is the value of the verify.issue_reason variable.
type IssueReason string

// list of issue failure reasons
const (
	ReasonInvalidNumber   IssueReason = "invalid_number"
	ReasonRateLimited     IssueReason = "rate_limited"
	ReasonDailyCap        IssueReason = "daily_cap"
	ReasonAlreadyVerified IssueReason = "already_verified"
	ReasonNotSupported    IssueReason = "not_supported"
	ReasonSourceRequired  IssueReason = "source_required"
	ReasonSourceNotOwned  IssueReason = "source_not_owned"
	ReasonSourceInvalid   IssueReason = "source_invalid"
	ReasonDestNotAllowed  IssueReason = "destination_not_allowed"
	ReasonSendRejected    IssueReason = "send_rejected"
	ReasonMessageTooLong  IssueReason = "message_too_long"
	ReasonInvalidCodeLen  IssueReason = "invalid_code_length"
	ReasonInternal        IssueReason = "internal"

	// ReasonRetriesExhausted is a reason of sms_verification only: the visitor used every send of the action.
	ReasonRetriesExhausted IssueReason = "retries_exhausted"
)

// VerifyResult is the value of the verify.result variable.
type VerifyResult string

// list of verify results
const (
	ResultSuccess         VerifyResult = "success"
	ResultMismatch        VerifyResult = "mismatch"
	ResultLocked          VerifyResult = "locked"
	ResultExpired         VerifyResult = "expired"
	ResultAlreadyVerified VerifyResult = "already_verified"
	ResultNone            VerifyResult = "none"
	ResultInvalidFormat   VerifyResult = "invalid_format"
	ResultNotSupported    VerifyResult = "not_supported"
	ResultError           VerifyResult = "error"
)

// ReserveResult is the first element of the reserve script result.
type ReserveResult string

// list of reserve results
const (
	ReserveOK              ReserveResult = "ok"
	ReserveAlreadyVerified ReserveResult = "already_verified"
	ReserveRateLimited     ReserveResult = "rate_limited"
	ReserveDailyCap        ReserveResult = "daily_cap"
)

// list of variable names
const (
	VariableState             = "verify.state"
	VariableExpireAt          = "verify.expire_at"
	VariablePhoneNumber       = "verify.phone_number"
	VariableResult            = "verify.result"
	VariableRemainingAttempts = "verify.remaining_attempts"
	VariableIssueResult       = "verify.issue_result"
	VariableIssueReason       = "verify.issue_reason"
	VariableSenderNote        = "verify.sender_note"

	// VariablePrefix is the namespace of the variables above.
	VariablePrefix = "verify."
)

// CodePlaceholder is the token of the message option of sms_code_issue that is replaced by the issued code. It is
// not a variable: the code is never stored as one.
const CodePlaceholder = "${" + VariableCode + "}"

// VariableCode is the name inside the placeholder. No variable of this name is ever set.
const VariableCode = VariablePrefix + "code"

// The length of the issued code (the option code_length of sms_code_issue). 0 or no value means CodeLengthDefault.
const (
	CodeLengthDefault = 6
	CodeLengthMin     = 4
	CodeLengthMax     = 8
)

// MessageMaxLength is the limit of the sent message of sms_code_issue, counted in UTF-16 code units.
const MessageMaxLength = 300

// The limits of the options of sms_verification.
const (
	MaxAttemptsMin     = 1
	MaxRetriesDefault  = 2 // sends again after the first send, when the option is left out
	MaxRetriesMax      = 4 // the first send and 4 more are the 5 sends of ConversationMax
	PromptMaxLength    = MessageMaxLength
	PromptKeyAskPhone  = "ask_phone"
	PromptKeyCodeSent  = "code_sent"
	PromptKeyInvalid   = "invalid_number"
	PromptKeyWrongCode = "wrong_code"
	PromptKeyRetry     = "retry"
	PromptKeyFailed    = "failed"
	PromptKeyVerified  = "verified"
)

// PromptKeys are the keys of the prompts option of sms_verification.
var PromptKeys = []string{
	PromptKeyAskPhone,
	PromptKeyCodeSent,
	PromptKeyInvalid,
	PromptKeyWrongCode,
	PromptKeyRetry,
	PromptKeyFailed,
	PromptKeyVerified,
}

// DefaultPrompts are the texts that are sent when a key of the prompts option is left out.
var DefaultPrompts = map[string]string{
	PromptKeyAskPhone:  "Please enter your phone number with the country code, for example +15550100123.",
	PromptKeyCodeSent:  "We sent a verification code by SMS. Please enter it here. If you did not receive it, send your phone number again.",
	PromptKeyInvalid:   "That phone number is not valid. Please enter it with + and the country code, for example +15550100123.",
	PromptKeyWrongCode: "That is not a valid code. Please check the SMS we sent and enter the code again.",
	PromptKeyRetry:     "We could not complete this step. Please wait a moment, then send your phone number again to get a new code.",
	PromptKeyFailed:    "We could not verify your phone number. Please try again later.",
	PromptKeyVerified:  "Thank you. Your phone number is verified.",
}

// limits. They are constants on purpose: no configuration and no flag.
const (
	CodeTTL         = 5 * time.Minute  // life of an issued code
	StateGrace      = 60 * time.Second // the pending state outlives the code so that a late check is "expired"
	MaxAttempts     = 3                // wrong codes before the code is invalid
	VerifiedTTL     = 30 * time.Minute // life of the verified state
	Cooldown        = 30 * time.Second // minimum interval between two issues of a conversation
	ConversationTTL = 24 * time.Hour   // life of the issue counter of a conversation

	ConversationMax = 5   // issues per conversation
	Number10mMax    = 3   // issues per customer and number in a 10 minutes window
	Number24hMax    = 10  // issues per customer and number in a 24 hours window
	WidgetDailyMax  = 300 // issues per widget and UTC day

	Number10mWindow = 10 * time.Minute
	Number24hWindow = 24 * time.Hour
	WidgetWindow    = 24 * time.Hour
)

// ReserveParams is the input of the reserve and cancel operations. Cancel must receive the same
// value as the reserve that it undoes, including Now, so the counter keys are the same.
type ReserveParams struct {
	ConversationID uuid.UUID
	CustomerID     uuid.UUID
	WidgetID       uuid.UUID
	Phone          string // E.164
	Code           string
	IssueID        string
	Now            time.Time

	// MaxAttempts is the wrong codes that the issued code accepts, and ConversationLimit is the issues that a
	// conversation may have. 0 is MaxAttempts and ConversationMax of this package. A larger value is cut to them.
	MaxAttempts       int
	ConversationLimit int
}

// Reserved is the result of the reserve operation.
type Reserved struct {
	Result ReserveResult
	Detail string // which limit, or "first" / "again" for the daily cap
}

// Verified is the result of the verify operation.
type Verified struct {
	Result            VerifyResult
	PhoneNumber       string
	ExpireAt          time.Time
	RemainingAttempts int
}

// Status is the stored state of a conversation.
type Status struct {
	State       State
	PhoneNumber string // only for the verified state
	ExpireAt    time.Time
}

// Progress is the stored state of a conversation with the data that sms_verification needs. It is a snapshot
// that is not atomic with the writers.
type Progress struct {
	State              State
	PendingPhone       string // the number of the pending code
	PhoneNumber        string // the verified number
	ExpireAt           time.Time
	ConversationIssues int // the codes that were issued in the life of the counter of the conversation
}
