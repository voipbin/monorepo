// Package poppy defines the Personal Agent Protocol (Poppy) conversation state, events and
// the request and response shapes the poppyhandler works with.
package poppy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/gofrs/uuid"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
)

// Handoff is the handoff state of a conversation.
type Handoff string

// list of Handoff
const (
	HandoffNone    Handoff = "none"
	HandoffPending Handoff = "pending"
)

// Responder is who currently answers the conversation.
type Responder string

// list of Responder
const (
	ResponderAgent Responder = "agent"
	ResponderHuman Responder = "human"
)

// EventType is the type of a conversation event.
type EventType string

// list of EventType
const (
	EventTypeMessage       EventType = "message"
	EventTypeState         EventType = "state"
	EventTypeAuthorization EventType = "authorization"
	EventTypeUserRequested EventType = "user_requested"
	EventTypeDirectOpened  EventType = "direct_opened"
	EventTypeDirectClosed  EventType = "direct_closed"
)

// Role is the role of a message author.
const (
	RoleUser    = "user"
	RoleCompany = "company"
)

// author types
const (
	AuthorTypeAgent = "agent"
	AuthorTypeHuman = "human"
)

// limits and defaults
const (
	// WorkingTimeout is the safety limit after which a conversation is no longer reported as working.
	WorkingTimeout = 5 * time.Minute

	EventListSizeDefault = 100
	EventListSizeMax     = 100

	RequestIDMaxBytes   = 256
	RequestHashMaxBytes = 128
	ClientIDMaxBytes    = 1024
	UserIDMaxBytes      = 256
	TextMaxBytes        = 60000
	MessageMaxBytes     = 65536

	// HandoffTimeout is the time a person has to join after a handoff request.
	HandoffTimeout = 5 * time.Minute

	// HandoffExpireBatch is the number of expired requests handled in one run.
	HandoffExpireBatch = 100

	// HandoffUnavailableText is the explanation sent when a handoff is requested and no person can join.
	HandoffUnavailableText = "No person is available to join this conversation right now."
)

var reRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// Reason strings of the typed errors.
const (
	ReasonConversationNotFound = "POPPY_CONVERSATION_NOT_FOUND"
	ReasonConversationClosed   = "POPPY_CONVERSATION_CLOSED"
	ReasonDirectConversationOp = "POPPY_DIRECT_CONVERSATION_OPEN"
	ReasonRequestIDConflict    = "POPPY_REQUEST_ID_CONFLICT"
	ReasonInvalidCursor        = "POPPY_INVALID_CURSOR"
	ReasonInvalidRequest       = "POPPY_INVALID_REQUEST"
	ReasonCreatePathOnly       = "POPPY_CREATE_PATH_ONLY"
	ReasonOwnerChangeNotAllow  = "POPPY_OWNER_CHANGE_UNSUPPORTED"
	ReasonTextRequired         = "POPPY_TEXT_REQUIRED"
	ReasonSignInRequired       = "POPPY_SIGN_IN_REQUIRED"
)

// AuthorizationErrorInsufficientScope is the error of an authorization event: the company agent needs the
// user to sign in with the named scopes.
const AuthorizationErrorInsufficientScope = "insufficient_scope"

// PhoneNumberMaxBytes is the length limit of the phone number of an account.
const PhoneNumberMaxBytes = 16

// limits of the history of an account
const (
	HistoryMax      = 20
	HistoryMaxBytes = 8192
)

// SignIn is the verified sign-in of a request. It is set only by the service that verified the access token
// of the request.
type SignIn struct {
	// exactly one of PhoneNumber and Email is set. Email is the canonical (lower case) address.
	PhoneNumber string   `json:"phone_number"`
	Email       string   `json:"email,omitempty"`
	Scopes      []string `json:"scopes"`
}

// AccountEmailMarker is the stored phone number of an email account. A version that does not know email
// accounts reads such a conversation as one of an account that matches nobody: it is not E.164.
const AccountEmailMarker = "email"

// Account is the stored form of the account of a conversation. The zero value is "no account".
type Account struct {
	PhoneNumber string // the number of a phone account, AccountEmailMarker of an email account
	Email       string // the address of an email account
}

// IsNone tells whether there is no account.
func (a Account) IsNone() bool {
	return a == Account{}
}

// HistoryMessage is a message of a previous conversation of an account.
type HistoryMessage struct {
	Role      string `json:"role"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// State is the poppy state of a conversation. One row per poppy conversation.
type State struct {
	ConversationID uuid.UUID
	CustomerID     uuid.UUID
	PoppyID        uuid.UUID
	ClientID       string
	UserID         string

	ParentConversationID uuid.UUID // uuid.Nil for a regular conversation, the parent id for a Direct conversation
	OpenDirectID         uuid.UUID // uuid.Nil when there is no open Direct conversation

	Handoff         Handoff
	Responder       Responder
	Closed          bool
	PendingRequests int
	TMPending       *time.Time
	EventSeq        int64

	// AccountPhoneNumber is the account the conversation uses, empty when it uses none. A conversation and
	// its Direct conversations always use the same account.
	AccountPhoneNumber string
	// AccountEmail is the address of an email account. AccountPhoneNumber is then AccountEmailMarker.
	AccountEmail string
	// AccountScope holds the scopes of the sign-in that bound the account, space separated.
	AccountScope string

	TMCreate *time.Time
	TMUpdate *time.Time
}

// IsDirect returns true if the state belongs to a Direct conversation.
func (s *State) IsDirect() bool {
	return s.ParentConversationID != uuid.Nil
}

// Working returns true if a request was accepted but not answered yet.
func (s *State) Working(now time.Time) bool {
	if s.Closed || s.PendingRequests <= 0 || s.TMPending == nil {
		return false
	}
	return now.Sub(*s.TMPending) <= WorkingTimeout
}

// Owner identifies the party a conversation belongs to.
type Owner struct {
	CustomerID uuid.UUID `json:"customer_id"`
	PoppyID    uuid.UUID `json:"poppy_id"`
	ClientID   string    `json:"client_id"`
	UserID     string    `json:"user_id"`
	SignIn     *SignIn   `json:"sign_in,omitempty"` // nil for a signed out request
}

// Account returns the account of the request in its stored form. A signed out request has none.
func (o *Owner) Account() Account {
	switch {
	case o.SignIn == nil:
		return Account{}
	case o.SignIn.Email != "":
		return Account{PhoneNumber: AccountEmailMarker, Email: o.SignIn.Email}
	default:
		return Account{PhoneNumber: o.SignIn.PhoneNumber}
	}
}

// PhoneNumber returns the phone number of a phone sign-in, else an empty string.
func (o *Owner) PhoneNumber() string {
	if o.SignIn == nil {
		return ""
	}
	return o.SignIn.PhoneNumber
}

// Email returns the address of an email sign-in, else an empty string.
func (o *Owner) Email() string {
	if o.SignIn == nil {
		return ""
	}
	return o.SignIn.Email
}

// Account returns the account of the conversation in its stored form.
func (s *State) Account() Account {
	return Account{PhoneNumber: s.AccountPhoneNumber, Email: s.AccountEmail}
}

// Validate validates the owner.
func (o *Owner) Validate() error {
	if o.CustomerID == uuid.Nil || o.PoppyID == uuid.Nil {
		return fmt.Errorf("customer_id and poppy_id are required")
	}
	if o.ClientID == "" || len(o.ClientID) > ClientIDMaxBytes {
		return fmt.Errorf("client_id must be 1 to %d bytes", ClientIDMaxBytes)
	}
	if o.UserID == "" || len(o.UserID) > UserIDMaxBytes {
		return fmt.Errorf("user_id must be 1 to %d bytes", UserIDMaxBytes)
	}
	if o.SignIn != nil {
		return o.SignIn.validateAccount()
	}
	return nil
}

// validateAccount requires exactly one account: a phone number or a canonical email address.
func (s *SignIn) validateAccount() error {
	switch {
	case (s.PhoneNumber == "") == (s.Email == ""):
		return fmt.Errorf("a sign-in needs a phone number or an email address, and not both")
	case s.Email != "":
		if !pmpoppy.IsSignInEmail(s.Email) {
			return fmt.Errorf("the email address of a sign-in is not valid")
		}
	case len(s.PhoneNumber) > PhoneNumberMaxBytes || s.PhoneNumber == AccountEmailMarker:
		return fmt.Errorf("the phone number of a sign-in must be 1 to %d bytes", PhoneNumberMaxBytes)
	}
	return nil
}

// Hash returns the stable hash of the owner used as the request id scope.
func (o *Owner) Hash() string {
	h := sha256.New()
	for _, v := range []string{o.PoppyID.String(), o.ClientID, o.UserID} {
		_, _ = h.Write([]byte(strconv.Itoa(len(v)) + ":" + v))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Matches returns true if the state belongs to the owner. The comparison is a byte comparison.
func (o *Owner) Matches(s *State) bool {
	return s.CustomerID == o.CustomerID && s.PoppyID == o.PoppyID && s.ClientID == o.ClientID && s.UserID == o.UserID
}

// ValidateRequest validates the request id and the request hash.
func ValidateRequest(requestID, requestHash string) error {
	if !reRequestID.MatchString(requestID) {
		return fmt.Errorf("request id must match %s", reRequestID.String())
	}
	if len(requestHash) > RequestHashMaxBytes {
		return fmt.Errorf("request hash must be at most %d bytes", RequestHashMaxBytes)
	}
	return nil
}

// Author is the author of a message.
type Author struct {
	Type  string `json:"type,omitempty"`
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Image string `json:"image,omitempty"`
}

// Message is a message of a conversation. The json tags are the wire shape.
type Message struct {
	ID          string          `json:"id,omitempty"`
	Role        string          `json:"role,omitempty"`
	Author      *Author         `json:"author,omitempty"`
	AsOfRequest string          `json:"as_of_request,omitempty"`
	AsOfCursor  string          `json:"as_of_cursor,omitempty"`
	Text        string          `json:"text,omitempty"`
	Data        json.RawMessage `json:"data,omitempty"`
	Context     json.RawMessage `json:"context,omitempty"`
	Extensions  json.RawMessage `json:"extensions,omitempty"`
}

// dropNull treats a json null the same as an absent field.
func dropNull(raw json.RawMessage) json.RawMessage {
	if string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	return raw
}

func isJSONObject(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var m map[string]json.RawMessage
	return json.Unmarshal(raw, &m) == nil && m != nil
}

// Validate validates a message sent by the user. It also normalizes the fields the server owns.
func (m *Message) Validate(requestID string) error {
	m.Data = dropNull(m.Data)
	m.Context = dropNull(m.Context)
	m.Extensions = dropNull(m.Extensions)

	if len(m.Text) == 0 && len(m.Data) == 0 && len(m.Context) == 0 && len(m.Extensions) == 0 {
		return fmt.Errorf("a message needs text, data, context or extensions")
	}
	if len(m.Text) > TextMaxBytes {
		return fmt.Errorf("text must be at most %d bytes", TextMaxBytes)
	}
	if !isJSONObject(m.Data) || !isJSONObject(m.Context) || !isJSONObject(m.Extensions) {
		return fmt.Errorf("data, context and extensions must be json objects")
	}
	if m.Author != nil && m.Author.Type != AuthorTypeAgent && m.Author.Type != AuthorTypeHuman {
		m.Author.Type = AuthorTypeAgent
	}

	// the server owns the id and the role of a message
	m.ID = requestID
	m.Role = RoleUser

	b, err := json.Marshal(m)
	if err != nil {
		return fmt.Errorf("could not marshal the message. err: %w", err)
	}
	if len(b) > MessageMaxBytes {
		return fmt.Errorf("message must be at most %d bytes", MessageMaxBytes)
	}
	return nil
}

// TriggersFlow returns true if the message makes the company answer. A message that carries only a
// context is recorded as an event and does not trigger the flow.
func (m *Message) TriggersFlow() bool {
	return len(m.Text) > 0 || len(m.Data) > 0 || len(m.Extensions) > 0
}

// Event is an event of a conversation. The json tags are the wire shape.
type Event struct {
	ID        string    `json:"id"`
	Type      EventType `json:"type"`
	CreatedAt string    `json:"created_at"`

	Message *Message `json:"message,omitempty"`

	Handoff   Handoff   `json:"handoff,omitempty"`
	Responder Responder `json:"responder,omitempty"`
	Closed    *bool     `json:"closed,omitempty"`

	Error          string `json:"error,omitempty"`
	Scope          string `json:"scope,omitempty"`
	Reason         string `json:"reason,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
}

// NewStateEvent returns a state event.
func NewStateEvent(handoff Handoff, responder Responder, closed bool) *Event {
	c := closed
	return &Event{Type: EventTypeState, Handoff: handoff, Responder: responder, Closed: &c}
}

// EventList is the response of the event read.
type EventList struct {
	ConversationID string    `json:"conversation_id"`
	Events         []*Event  `json:"events"`
	Cursor         string    `json:"cursor"`
	HasMore        bool      `json:"has_more"`
	Working        bool      `json:"working"`
	Handoff        Handoff   `json:"handoff"`
	Responder      Responder `json:"responder"`
	Closed         bool      `json:"closed"`
}

// Accepted is the response of an accepted request.
type Accepted struct {
	ConversationID string `json:"conversation_id"`
}

// PendingOp is the operation on the pending request counter.
type PendingOp int

// list of PendingOp
const (
	PendingNone PendingOp = iota
	PendingInc
	PendingDec
	PendingReset
)

// StateChange is a conditional update of a state row together with the events written with it.
type StateChange struct {
	ConversationID uuid.UUID

	// conditions. A nil pointer is not checked.
	RequireOpen        bool // closed = 0
	ExpectOpenDirectID *uuid.UUID
	ExpectHandoff      *Handoff
	ExpectResponder    *Responder
	// ExpectAccount matches the account of the conversation. The zero value matches no account.
	ExpectAccount *Account
	// ExpectHandoffBefore matches a handoff request made at or before the time.
	ExpectHandoffBefore *time.Time

	// new values. A nil pointer is not changed.
	SetHandoff      *Handoff
	SetResponder    *Responder
	SetHandoffTime  bool // records now as the time of the handoff request
	SetClosed       *bool
	SetOpenDirectID *uuid.UUID
	Pending         PendingOp

	// LockOnly allows a change without events: it only locks the state row and checks the conditions.
	LockOnly bool

	Events []*Event
}

// ConversationUpdate is the update of the conversation row written together with a state change.
type ConversationUpdate struct {
	ID     uuid.UUID
	Fields map[conversation.Field]any
}

// Request is the record of an accepted request.
type Request struct {
	OwnerHash      string
	RequestID      string
	RequestHash    string
	ConversationID uuid.UUID
}

// Write is one transactional write.
type Write struct {
	Request *Request

	Parent *StateChange // the parent of a Direct conversation, updated first

	NewConversation *conversation.Conversation
	NewState        *State

	Self    *StateChange
	Message *message.Message // the message row written with Self

	Child *StateChange // the open Direct conversation closed together with its parent

	ConversationUpdate *ConversationUpdate // written after the state changes
}
