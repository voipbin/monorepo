package poppy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	"github.com/gofrs/uuid"
)

// Header names of the protocol.
const (
	HeaderSession    = "Poppy-Session"
	HeaderVersion    = "Poppy-Version"
	HeaderAuthorize  = "Authorization"
	HeaderLastEvent  = "Last-Event-ID"
	ConversationsURI = "/conversations"
)

// Token types and algorithms of the Session header.
const (
	TypeSession    = "poppy-session+jwt"
	TypeDelegation = "poppy-delegation+jwt"

	AlgSession         = "ES256"
	AlgDelegationES256 = "ES256"
	AlgDelegationPS384 = "PS384"
)

// Limits and windows of the Session check.
const (
	// SessionHeaderMax is the largest Poppy-Session header value in bytes.
	SessionHeaderMax = 16 << 10

	// IATPast and IATFuture are the acceptance window of the iat claim of a Session JWT.
	IATPast   = 60 * time.Second
	IATFuture = 30 * time.Second

	// DelegationMax is the longest lifetime of a delegation.
	DelegationMax = 24 * time.Hour

	// IDMaxLength is the longest identifier (client id, session id, user id, request id) in characters or bytes.
	IDMaxLength = 256

	// ClientIDMaxLength is the longest client id (the agent metadata URL) in bytes.
	ClientIDMaxLength = 1024

	// BodyMaxBytes is the largest request body.
	BodyMaxBytes = 128 << 10

	// CursorMaxBytes is the largest cursor.
	CursorMaxBytes = 256
)

// Error codes of the protocol.
const (
	CodeInvalidSession        = "invalid_session"
	CodeSessionEnded          = "session_ended"
	CodeVersionUnsupported    = "version_unsupported"
	CodeVersionMismatch       = "version_mismatch"
	CodeExtensionRequired     = "extension_required"
	CodeInvalidRequest        = "invalid_request"
	CodeInvalidCursor         = "invalid_cursor"
	CodeCursorExpired         = "cursor_expired"
	CodeConversationNotFound  = "conversation_not_found"
	CodeConversationClosed    = "conversation_closed"
	CodeDirectConversationOpn = "direct_conversation_open"
	CodeRequestIDConflict     = "request_id_conflict"
	CodeInvalidToken          = "invalid_token"
	CodeInsufficientScope     = "insufficient_scope"
)

// AgentNotVerified is the one description of a request whose agent could not be verified: a failed lookup,
// a blocked client and an owner that is not accepted all use it, so that an answer tells nothing more.
const AgentNotVerified = "agent identity could not be verified"

var codeStatus = map[string]int{
	CodeInvalidSession:        http.StatusBadRequest,
	CodeSessionEnded:          http.StatusBadRequest,
	CodeVersionUnsupported:    http.StatusBadRequest,
	CodeVersionMismatch:       http.StatusConflict,
	CodeExtensionRequired:     http.StatusForbidden,
	CodeInvalidRequest:        http.StatusBadRequest,
	CodeInvalidCursor:         http.StatusBadRequest,
	CodeCursorExpired:         http.StatusGone,
	CodeConversationNotFound:  http.StatusNotFound,
	CodeConversationClosed:    http.StatusConflict,
	CodeDirectConversationOpn: http.StatusConflict,
	CodeRequestIDConflict:     http.StatusConflict,
	CodeInvalidToken:          http.StatusUnauthorized,
	CodeInsufficientScope:     http.StatusForbidden,
}

// ErrBusy is returned when this service has no free slot for the lookup of an agent. It is a condition of
// this service, so it is answered with 503 and never with invalid_session.
var ErrBusy = errors.New("no free lookup slot")

// ErrStreamLimit is returned when a limit of open event streams is reached. The read is answered as JSON.
var ErrStreamLimit = errors.New("the limit of open streams is reached")

// ErrStreamStopping is returned when the process stops and opens no new event stream.
var ErrStreamStopping = errors.New("the process is stopping")

// Error is an answer of the conversation endpoint that follows the error format of the protocol.
type Error struct {
	Status         int
	Code           string
	Description    string
	ConversationID string
	Challenge      string
}

// Error implements the error interface.
func (e *Error) Error() string {
	if e.Description == "" {
		return e.Code
	}

	return e.Code + ": " + e.Description
}

// NewError returns the error of the code with the status of the protocol.
func NewError(code string) *Error {
	status, ok := codeStatus[code]
	if !ok {
		status = http.StatusBadRequest
	}

	return &Error{Status: status, Code: code}
}

// NewErrorf returns the error of the code with a description.
func NewErrorf(code string, format string, args ...any) *Error {
	res := NewError(code)
	res.Description = fmt.Sprintf(format, args...)

	return res
}

// Challenge builds the value of the WWW-Authenticate header of a Bearer challenge.
// Only the parts that are given are written.
func Challenge(realm, code, scope string) string {
	parts := []string{}
	if realm != "" {
		parts = append(parts, `realm="`+escapeQuoted(realm)+`"`)
	}
	if code != "" {
		parts = append(parts, `error="`+escapeQuoted(code)+`"`)
	}
	if scope != "" {
		parts = append(parts, `scope="`+escapeQuoted(scope)+`"`)
	}

	if len(parts) == 0 {
		return "Bearer"
	}

	return "Bearer " + strings.Join(parts, ", ")
}

func escapeQuoted(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	return strings.ReplaceAll(v, `"`, `\"`)
}

var reID = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// IsID returns true if the value is an identifier of the protocol: 1 to 256 characters of the URL safe alphabet.
func IsID(v string) bool {
	return len(v) >= 1 && len(v) <= IDMaxLength && reID.MatchString(v)
}

// SessionInput is what the access check needs from the request.
type SessionInput struct {
	Session            string // the single Poppy-Session header value
	SessionCount       int    // number of Poppy-Session header lines
	Version            string // the single Poppy-Version header value
	VersionCount       int
	Authorization      string // the Authorization header value
	AuthorizationCount int    // number of Authorization header lines
	Method             string
	Path               string // route path below the conversation endpoint, "" for the create route
}

// Access is the result of the access check of a request.
type Access struct {
	CustomerID    uuid.UUID
	PoppyID       uuid.UUID
	SessionFlowID uuid.UUID
	MessageFlowID uuid.UUID

	Issuer string
	HTU    string

	ClientID  string
	UserID    string
	SessionID string
	AgentID   string

	// DelegationExpiry is the exp of the delegation of the Session.
	DelegationExpiry time.Time

	// the sign-in of the request, verified from its access token. SignIn is nil for a signed out request.
	SignIn      *cvpoppy.SignIn
	GrantID     uuid.UUID
	TokenExpiry time.Time

	Slug string
	// ScopeNames are the scopes the configuration offers.
	ScopeNames []string
}

// AgentKey is a public key of the key set of an agent.
type AgentKey struct {
	KID string `json:"kid"`
	Kty string `json:"kty"`
	Alg string `json:"alg,omitempty"`
	Use string `json:"use,omitempty"`
	Crv string `json:"crv,omitempty"`
	X   string `json:"x,omitempty"`
	Y   string `json:"y,omitempty"`
	N   string `json:"n,omitempty"`
	E   string `json:"e,omitempty"`
}

// AgentRecord is the cached identity of an agent.
// FetchedAt is the unix time of the last successful fetch and RefreshedAt the unix time of the last attempt.
type AgentRecord struct {
	FetchedAt   int64      `json:"fetched_at"`
	RefreshedAt int64      `json:"refreshed_at"`
	Failed      bool       `json:"failed,omitempty"`
	Keys        []AgentKey `json:"keys,omitempty"`
}

// RequestHash returns the hash of a request for the repeat check of the request id:
// the method, the path (without host and query) and the body in canonical form, so that
// the order of the keys and insignificant white space do not change it.
func RequestHash(method, path string, body []byte) (string, error) {
	canon, err := canonicalJSON(body)
	if err != nil {
		return "", err
	}

	h := sha256.New()
	_, _ = h.Write([]byte(method + " " + path + "\n"))
	_, _ = h.Write(canon)

	return hex.EncodeToString(h.Sum(nil)), nil
}

func canonicalJSON(body []byte) ([]byte, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}

	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("could not decode the body: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the body has more than one value")
	}

	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("could not encode the body: %w", err)
	}

	return bytes.TrimRight(out.Bytes(), "\n"), nil
}
