package pushring

import (
	"time"

	"github.com/gofrs/uuid"

	commonaddress "monorepo/bin-common-handler/models/address"
)

// GroupState is the state of a group ring.
type GroupState string

// list of the group ring states.
const (
	GroupStateOpen    GroupState = "open"    // the devices ring.
	GroupStateClaimed GroupState = "claimed" // an app answer is being turned into a call of the groupcall.
	GroupStateClosed  GroupState = "closed"  // over. The keys stay until the cache ttl.
)

// GroupRedundantExpireDelay is added to the window for the second expire request of a group ring.
const GroupRedundantExpireDelay = 30 * time.Second

// GroupClaimStaleAfter is how long after the window end a claim is taken as interrupted.
const GroupClaimStaleAfter = 20 * time.Second

// GroupRing is the push ring of one groupcall that has a single agent or extension destination. It lives in the cache
// only. The groupcall is not ended and does not advance while its ring is not closed.
type GroupRing struct {
	ID          uuid.UUID `json:"id"`
	CustomerID  uuid.UUID `json:"customer_id"`
	GroupcallID uuid.UUID `json:"groupcall_id"`
	AgentID     uuid.UUID `json:"agent_id"`

	FlowID       uuid.UUID `json:"flow_id"`
	MasterCallID uuid.UUID `json:"master_call_id"`

	Source      commonaddress.Address `json:"source"`
	Destination commonaddress.Address `json:"destination"`
	Anonymous   string                `json:"anonymous,omitempty"`
	Variables   map[string]string     `json:"variables,omitempty"`

	ExpiresAt time.Time `json:"expires_at"`

	// Tickets maps the ticket hash to the device id.
	Tickets map[string]uuid.UUID `json:"tickets"`

	// the fields below change during the life of the ring and are kept apart from the data above.
	State         GroupState `json:"-"`
	Refused       bool       `json:"-"` // a SIP contact answered busy or rejected the call.
	ClaimDeviceID uuid.UUID  `json:"-"`
	ClaimCallID   uuid.UUID  `json:"-"`
}

// GroupCandidate is an agent which can be rung by push.
type GroupCandidate struct {
	AgentID uuid.UUID
	Devices []uuid.UUID
}
