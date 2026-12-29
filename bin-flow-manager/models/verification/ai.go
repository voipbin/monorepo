package verification

import (
	"strings"
	"time"
)

// The verification that an AI starts for the person it talks to. It uses the stores and the limits of the verification
// actions; see bin-ai-manager/docs/plans/2026-12-29-voip-1876-ai-verification-design.md.

const (
	// AIDigitIdle drops the pressed keys when the next key comes later than this. Until then the other party counts
	// as typing.
	AIDigitIdle = 30 * time.Second

	// AIInvalidContactMax is the number of typed numbers that can not be used after which a verification of a call
	// fails.
	AIInvalidContactMax = 3
)

// ReferenceType is the kind of the reference that a verification of an AI belongs to.
type ReferenceType string

// list of reference types
const (
	ReferenceTypeCall         ReferenceType = "call"         // the reference id is the call id
	ReferenceTypeConversation ReferenceType = "conversation" // the reference id is the conversation id
)

// AIStatus is the state that is told to the AI.
type AIStatus string

// list of AI statuses
const (
	AIStatusNone            AIStatus = ""
	AIStatusContactRequired AIStatus = "contact_required"
	AIStatusCodeRequired    AIStatus = "code_required"
	AIStatusVerified        AIStatus = "verified"
	AIStatusFailed          AIStatus = "failed"
	AIStatusNotSupported    AIStatus = "not_supported"
)

// AIPhase is the step of the session of a verification that an AI started.
type AIPhase string

// list of phases
const (
	AIPhaseContact AIPhase = "contact" // waits for the phone number or the email address
	AIPhaseCode    AIPhase = "code"    // waits for the code
	AIPhaseDone    AIPhase = "done"    // verified, or given up after too many wrong numbers; only the keys pressed before the completion are still taken
)

// AISession is the session of a verification that an AI started. It never holds a code.
type AISession struct {
	Method      Method
	Phase       AIPhase
	Target      string // masked
	Destination string // the phone number or the email address that the waiting code was sent to
	CodeLength  int
	IssuedAt    int64 // unix milliseconds of the last send
	// Pending is the method of a code that is still waiting while the session asks for another contact. It can
	// still be entered.
	Pending Method
	// InvalidCount counts the typed numbers that could not be used.
	InvalidCount int
	// LastKeyAt is the unix milliseconds of the handling of the last key of the current step, 0 when there is none.
	// It is only read.
	LastKeyAt int64
	// KeepTTL makes a write keep the remaining life of the session, and write nothing when it has expired. It is
	// set for a write that a key caused without a new code. It is not stored.
	KeepTTL bool
}

// AIResult is the outcome of a step of a verification that an AI started.
type AIResult struct {
	// Consumed is true when the input (a message or a key) belonged to the verification: it must not reach the AI.
	Consumed bool `json:"consumed"`

	Status            AIStatus `json:"status,omitempty"`
	Reason            string   `json:"reason,omitempty"`
	Method            Method   `json:"method,omitempty"`
	Target            string   `json:"target,omitempty"` // masked
	RemainingAttempts int      `json:"remaining_attempts,omitempty"`

	// Message is the text of a consumed webchat message without its numbers and addresses.
	Message string `json:"message,omitempty"`
}

// AIStatusResult tells whether the person of the reference is verified. PhoneNumber and Email are the verified
// values, in full.
type AIStatusResult struct {
	Verified    bool   `json:"verified"`
	PhoneNumber string `json:"phone_number,omitempty"`
	Email       string `json:"email,omitempty"`
}

// DigitResult is the result of the add of a pressed key.
type DigitResult string

// list of digit results
const (
	DigitResultNone  DigitResult = "none"  // no session takes the key
	DigitResultStale DigitResult = "stale" // the key belongs to an input that is already handled
	DigitResultAdded DigitResult = "added"
	DigitResultReady DigitResult = "ready" // the input can be claimed
)

// IsReservedKey tells whether the variable key belongs to the verification. Only flow-manager writes such a key.
func IsReservedKey(key string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(key)), VariablePrefix)
}
