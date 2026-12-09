package streaming

import (
	"sync"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
)

type Streaming struct {
	commonidentity.Identity

	PodID string `json:"pod_id,omitempty"` // id of the pod where the streaming is running

	ActiveflowID  uuid.UUID     `json:"activeflow_id,omitempty"`  // ID of the activeflow associated with the streaming
	ReferenceType ReferenceType `json:"reference_type,omitempty"` // Type of the reference (e.g., call, confbridge)
	ReferenceID   uuid.UUID     `json:"reference_id,omitempty"`   // ID of the reference (e.g., call ID, confbridge ID)

	Language  string    `json:"language,omitempty"` // Language of the streaming
	Gender    Gender    `json:"gender,omitempty"`
	Provider  string    `json:"provider,omitempty"`  // e.g. "elevenlabs"
	VoiceID   string    `json:"voice_id,omitempty"`  // provider-specific voice ID
	Direction Direction `json:"direction,omitempty"` // Direction of the streaming

	MessageID uuid.UUID `json:"message_id,omitempty"` // ID of the message associated with the streaming. Change it with SetMessageID.

	// muMessage guards MessageID against SetMessageID, and the say failure mark. It is a leaf lock:
	// nothing else is locked while it is held.
	muMessage           sync.Mutex
	sayFailureMessageID uuid.UUID // the message whose failure was counted last
	sayFailureClaimed   bool      // true when sayFailureMessageID is set

	VendorLock   sync.Mutex `json:"-"` // Lock for synchronizing access to VendorConfig
	VendorName   VendorName `json:"-"` // Vendor of the service (e.g., gcp, aws)
	VendorConfig any        `json:"-"`

	ConnAst     *websocket.Conn `json:"-"` // Connection to the Asterisk for the streaming
	ConnAstDone chan struct{}   `json:"-"` // Closed when ConnAst disconnects (Asterisk gone)
	CreatedAt   time.Time       `json:"-"` // Timestamp of when the streaming was created (for metrics)
}

// // Direction represents the direction of the streaming in a call.
type Direction string

const (
	DirectionNone     Direction = ""     // direction is not set
	DirectionIncoming Direction = "in"   // inject the streaming direction to the from call to the service. So, the call can not hear the streaming. But the other side can hear the streaming.
	DirectionOutgoing Direction = "out"  // inject the streaming direction to the from service to the call. So, the call can hear the streaming. But the other side can not hear the streaming.
	DirectionBoth     Direction = "both" // inject the streaming direction to both sides of the call. So, both sides can hear the streaming.
)

type Gender string

// list of gender types
const (
	GenderMale    Gender = "male"
	GenderFemale  Gender = "female"
	GenderNeutral Gender = "neutral"
)

type ReferenceType string

const (
	ReferenceTypeNone       ReferenceType = ""           // reference type is not set
	ReferenceTypeCall       ReferenceType = "call"       // reference type is a call
	ReferenceTypeConfbridge ReferenceType = "confbridge" // reference type is a confbridge (conference bridge)
	ReferenceTypeCallJoin   ReferenceType = "call_join"  // reference type is the join leg of a call (internal use only)
)

type VendorName string

const (
	VendorNameNone       VendorName = ""           // vendor name is not set
	VendorNameElevenlabs VendorName = "elevenlabs" // elevenlabs vendor
	VendorNameGCP        VendorName = "gcp"        // gcp vendor
	VendorNameAWS        VendorName = "aws"        // aws vendor
	VendorNamePiper      VendorName = "piper"      // local vendor (a sidecar that runs Piper, en and es only); never the default
)

// SetMessageID sets the current message of the streaming.
func (s *Streaming) SetMessageID(id uuid.UUID) {
	s.muMessage.Lock()
	defer s.muMessage.Unlock()

	s.MessageID = id
}

// GetMessageID returns the current message of the streaming.
func (s *Streaming) GetMessageID() uuid.UUID {
	s.muMessage.Lock()
	defer s.muMessage.Unlock()

	return s.MessageID
}

// ClaimSayFailure tells whether the failure of the current message is to be counted: true the first
// time for a message, false for every later failure of the same message, so that one failed message
// is one count however many signals it produced. A uuid.Nil message has no identity (the speaking
// API sends every text with it), so each failure of it is a new one and the result is always true.
func (s *Streaming) ClaimSayFailure() bool {
	s.muMessage.Lock()
	defer s.muMessage.Unlock()

	if s.MessageID == uuid.Nil {
		return true
	}
	if s.sayFailureClaimed && s.sayFailureMessageID == s.MessageID {
		return false
	}

	s.sayFailureClaimed = true
	s.sayFailureMessageID = s.MessageID
	return true
}
