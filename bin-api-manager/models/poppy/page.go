package poppy

import (
	"time"

	"github.com/gofrs/uuid"
)

// Endpoint suffixes of the sign-in routes of an issuer.
const (
	AuthorizationEndpointSuffix       = "/authorize"
	DeviceAuthorizationEndpointSuffix = "/device_authorization"
	VerificationURISuffix             = "/device"
)

// Limits of the values of a sign-in request. They are the ones the sign-in storage accepts.
const (
	SignInClientIDMaxLength    = 512
	SignInRedirectURIMaxLength = 2048
	SignInStateMaxLength       = 1024
)

// Screen names one page of the sign-in flows.
type Screen string

// list of screens
const (
	ScreenChoose         Screen = "choose" // both sign-in methods are offered
	ScreenPhone          Screen = "phone"
	ScreenEmail          Screen = "email"
	ScreenCode           Screen = "code"
	ScreenCodeExpired    Screen = "code_expired"
	ScreenTooManyTries   Screen = "too_many_tries"
	ScreenApprove        Screen = "approve"
	ScreenDone           Screen = "done"
	ScreenDeclined       Screen = "declined"
	ScreenUserCode       Screen = "user_code"
	ScreenReview         Screen = "review"
	ScreenRequestExpired Screen = "request_expired"
	ScreenRequestChanged Screen = "request_changed"
	ScreenInvalidRequest Screen = "invalid_request"
	ScreenBadLink        Screen = "bad_link"
	ScreenSignInOff      Screen = "sign_in_off"
	ScreenAgentBlocked   Screen = "agent_blocked"
	ScreenDailyLimit     Screen = "daily_limit"
	ScreenCantSend       Screen = "cant_send"
	ScreenAlreadyUsed    Screen = "already_used"
	ScreenTryAgain       Screen = "try_again"
	ScreenWait           Screen = "wait"
)

// PageMethodEither is the method of a page on which the user has not chosen between both methods yet.
const PageMethodEither = "either"

// PageError is a problem with a field of the page.
type PageError string

// list of field errors
const (
	PageErrorNone               PageError = ""
	PageErrorInvalidPhone       PageError = "invalid_phone"
	PageErrorNumberNotSupported PageError = "number_not_supported"
	PageErrorInvalidEmail       PageError = "invalid_email"
	PageErrorEmailNotSupported  PageError = "email_not_supported"
	PageErrorTooManyRequests    PageError = "too_many_requests"
	PageErrorWrongCode          PageError = "wrong_code"
	PageErrorUnknownUserCode    PageError = "unknown_user_code"
)

// PageNote is a message of the page that is not about a field.
type PageNote string

// list of notes
const (
	PageNoteNone        PageNote = ""
	PageNoteResent      PageNote = "resent"
	PageNoteResendWait  PageNote = "resend_wait"
	PageNoteDailyLimit  PageNote = "daily_limit"
	PageNoteNoMoreCodes PageNote = "no_more_codes"
	PageNoteTryAgain    PageNote = "try_again"
)

// Page is what one screen of a sign-in shows. The server renders it.
type Page struct {
	Screen Screen
	// Device is true on the pages of Device Sign-In.
	Device bool

	FlowID string
	CSRF   string

	OrganizationName   string
	OrganizationDomain string
	AgentName          string
	AgentDomain        string

	// Phone is the number of the user on the code and consent pages, PhoneValue the typed value of
	// the phone field.
	Phone      string
	PhoneValue string
	// Method is how the flow signs in: "phone" or "email".
	Method string
	// Email is the address of the user on the code and consent pages, EmailValue the typed value of
	// the email field.
	Email      string
	EmailValue string
	// Switch is true when both methods are offered.
	Switch   bool
	UserCode string
	Scopes   []PageScope
	// Unanswered is true after an approval that did not answer: the page does not say that nothing
	// is approved.
	Unanswered bool

	Error     PageError
	Note      PageNote
	TriesLeft int
	Wait      time.Duration

	// ReturnURL returns the user to the agent. AutoReturn goes there without a click.
	ReturnURL  string
	AutoReturn bool
}

// PageScope is a permission as the user reads it.
type PageScope struct {
	Description  string
	Irreversible bool
	Changes      bool
	PersonalData bool
}

// SignInCaller is the browser of a sign-in page.
type SignInCaller struct {
	// BrowserID is the value of the browser cookie.
	BrowserID string
	// Address is the client address the limits count.
	Address string
}

// AuthorizeRequest is an authorization request of Direct Sign-In, as read from the query.
type AuthorizeRequest struct {
	ResponseType        string
	ClientID            string
	RedirectURI         string
	Scope               string
	State               string
	CodeChallenge       string
	CodeChallengeMethod string
	Resources           []string
	// Repeated is true when a parameter other than resource is given more than once.
	Repeated bool
}

// Actions of the sign-in forms.
const (
	ActionLookup   = "lookup"
	ActionContinue = "continue"
	ActionSend     = "send"
	ActionUsePhone = "use_phone"
	ActionUseEmail = "use_email"
	ActionVerify   = "verify"
	ActionResend   = "resend"
	ActionChange   = "change"
	ActionApprove  = "approve"
	ActionDecline  = "decline"
)

// PageInput is one submitted form of a sign-in page.
type PageInput struct {
	Action   string
	FlowID   string
	CSRF     string
	Phone    string
	Email    string
	Code     string
	UserCode string
}

// DeviceAuthorizationRequest is a request of the device authorization endpoint.
type DeviceAuthorizationRequest struct {
	ClientID            string
	ClientAssertionType string
	ClientAssertion     string
	Scope               string
	Resources           []string
}

// DeviceAuthorizationResponse is the answer of the device authorization endpoint (RFC 8628 3.2).
type DeviceAuthorizationResponse struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
}

// ClientDocument is what a sign-in needs of the client metadata document of an agent.
type ClientDocument struct {
	Name         string   `json:"name"`
	RedirectURIs []string `json:"redirect_uris"`
	// Failed marks the record of a lookup that failed by the agent's side.
	Failed bool `json:"failed,omitempty"`
}

// FlowStep is the step of a sign-in flow.
type FlowStep string

// list of steps
const (
	FlowStepReview FlowStep = "review"
	// the steps of a flow that offers both methods and of an email sign-in. A version that does not
	// know them accepts no form of such a flow.
	FlowStepChoose        FlowStep = "choose"
	FlowStepEmail         FlowStep = "email"
	FlowStepEmailCode     FlowStep = "email_code"
	FlowStepEmailVerified FlowStep = "email_verified"
	FlowStepPhone         FlowStep = "phone"
	FlowStepCode          FlowStep = "code"
	FlowStepVerified      FlowStep = "verified"
	FlowStepApproving     FlowStep = "approving"
	FlowStepDone          FlowStep = "done"
	FlowStepDeclined      FlowStep = "declined"
	FlowStepEnded         FlowStep = "ended"
)

// Flow is the server side state of one sign-in in one browser tab.
type Flow struct {
	Version     int       `json:"version"`
	Device      bool      `json:"device"`
	PoppyID     uuid.UUID `json:"poppy_id"`
	BrowserHash string    `json:"browser_hash"`
	Step        FlowStep  `json:"step"`

	ClientID      string   `json:"client_id"`
	ClientName    string   `json:"client_name"`
	Scopes        []string `json:"scopes"`
	RedirectURI   string   `json:"redirect_uri,omitempty"`
	State         string   `json:"state,omitempty"`
	CodeChallenge string   `json:"code_challenge,omitempty"`
	UserCode      string   `json:"user_code,omitempty"`

	Phone      string    `json:"phone,omitempty"`
	Email      string    `json:"email,omitempty"` // never stored in Phone
	CodeHash   string    `json:"code_hash,omitempty"`
	CodeExpire time.Time `json:"code_expire"`
	Tries      int       `json:"tries"`
	CodesSent  int       `json:"codes_sent"`
	SendSeq    int       `json:"send_seq"`

	SendingUntil      time.Time `json:"sending_until"`
	ApprovingUntil    time.Time `json:"approving_until"`
	ApproveUnanswered bool      `json:"approve_unanswered,omitempty"`

	ResultURL string `json:"result_url,omitempty"`
	// Ended is the screen of a flow that can not continue.
	Ended Screen `json:"ended,omitempty"`
}

// Limit is one counter of an operation: at most Max increments in a window that starts with the
// first one.
type Limit struct {
	Key    string
	Max    int
	Window time.Duration
}
