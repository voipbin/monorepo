package conference

import (
	"fmt"
	"reflect"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"

	uuid "github.com/gofrs/uuid"
)

// Conference type
type Conference struct {
	commonidentity.Identity

	ConfbridgeID uuid.UUID `json:"confbridge_id,omitempty" db:"confbridge_id,uuid"` // confbridge id(call-manager)
	Type         Type      `json:"type,omitempty" db:"type"`

	Status Status `json:"status,omitempty" db:"status"`

	Name    string         `json:"name,omitempty" db:"name"`
	Detail  string         `json:"detail,omitempty" db:"detail"`
	Data    map[string]any `json:"data,omitempty" db:"data,json"`
	Timeout int            `json:"timeout,omitempty" db:"timeout"` // timeout. second

	PreFlowID  uuid.UUID `json:"pre_flow_id,omitempty" db:"pre_flow_id,uuid"`   // pre flow id
	PostFlowID uuid.UUID `json:"post_flow_id,omitempty" db:"post_flow_id,uuid"` // post flow id

	ConferencecallIDs []uuid.UUID `json:"conferencecall_ids,omitempty" db:"conferencecall_ids,json"` // list of conferencecall ids of the conference

	RecordingID  uuid.UUID   `json:"recording_id,omitempty" db:"recording_id,uuid"`
	RecordingIDs []uuid.UUID `json:"recording_ids,omitempty" db:"recording_ids,json"`

	TranscribeID  uuid.UUID   `json:"transcribe_id,omitempty" db:"transcribe_id,uuid"`
	TranscribeIDs []uuid.UUID `json:"transcribe_ids,omitempty" db:"transcribe_ids,json"`

	DirectID   uuid.UUID `json:"direct_id" db:"direct_id,uuid"`
	DirectHash string    `json:"direct_hash" db:"direct_hash"`

	// TMTimeout is the time at which the timeout removes the conference. Nil
	// without a timeout, and for conferences created before it was stored.
	TMTimeout *time.Time `json:"tm_timeout,omitempty" db:"tm_timeout"`

	TMEnd *time.Time `json:"tm_end" db:"tm_end"` // represent the timestamp for conference ended.

	TMCreate *time.Time `json:"tm_create" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete" db:"tm_delete"`
}

// Matches return true if the given items are the same
func (a *Conference) Matches(x any) bool {
	comp := x.(*Conference)
	c := *a

	c.TMCreate = comp.TMCreate

	return reflect.DeepEqual(c, *comp)
}

func (a *Conference) String() string {
	return fmt.Sprintf("%v", *a)
}

// Type conference types
type Type string

// List of conference(bridge) types
const (
	TypeNone       Type = ""
	TypeConference Type = "conference" // conference for more than 3 calls join
	TypeConnect    Type = "connect"    // connect type kicks out the participant if the 1 call has left in the conference.
	TypeQueue      Type = "queue"      // not used by queue-manager, which creates its own confbridge.
)

// Status type
type Status string

// List of Status types
const (
	StatusStarting    Status = "starting"
	StatusProgressing Status = "progressing"
	StatusTerminating Status = "terminating"
	StatusTerminated  Status = "terminated"
)

// IsValidConferenceType returns false if the given conference type is not valid
func IsValidConferenceType(confType Type) bool {
	switch confType {
	case TypeNone, TypeConference, TypeConnect:
		return true

	default:
		return false
	}
}
