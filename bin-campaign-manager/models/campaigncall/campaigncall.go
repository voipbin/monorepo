package campaigncall

import (
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Campaigncall defines
type Campaigncall struct {
	commonidentity.Identity

	CampaignID uuid.UUID `json:"campaign_id" db:"campaign_id,uuid"`

	OutplanID       uuid.UUID `json:"outplan_id" db:"outplan_id,uuid"`
	OutdialID       uuid.UUID `json:"outdial_id" db:"outdial_id,uuid"`
	OutdialTargetID uuid.UUID `json:"outdial_target_id" db:"outdial_target_id,uuid"`
	QueueID         uuid.UUID `json:"queue_id" db:"queue_id,uuid"`

	ActiveflowID uuid.UUID `json:"activeflow_id" db:"activeflow_id,uuid"` // activeflow id
	FlowID       uuid.UUID `json:"flow_id" db:"flow_id,uuid"`             // flow id

	ReferenceType ReferenceType `json:"reference_type" db:"reference_type"`  // none or call
	ReferenceID   uuid.UUID     `json:"reference_id" db:"reference_id,uuid"` // reference id

	Status Status `json:"status" db:"status"`
	Result Result `json:"result" db:"result"`

	Source           *commonaddress.Address `json:"source" db:"source,json"`
	Destination      *commonaddress.Address `json:"destination" db:"destination,json"`
	DestinationIndex int                    `json:"destination_index" db:"destination_index"`
	TryCount         int                    `json:"try_count" db:"try_count"`

	TMCreate *time.Time `json:"tm_create" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update" db:"tm_update"`
	TMDelete *time.Time `json:"tm_delete" db:"tm_delete"`
}

// EventSubscriptionID returns the subscription address of the global topic exchange
// `bin-manager.event` (VOIP-1404/1405). It is the parent CampaignID, not the campaigncall's own
// ID: the campaigncall id is stable, but it is not the axis anybody subscribes on. A
// campaigncall id first becomes known to a subscriber inside its own `campaigncall_created`
// event, so binding to it in advance is impossible, while every real consumption pattern
// (following one campaign's dialing progress) is campaign-scoped. Single-item retrieval stays
// available over RPC. Design §2.1/§2.3.
//
// The receiver is a pointer because the event data reaches notifyhandler as a pointer. PublishEvent
// and PublishWebhookEvent require eventtopic.SubscriptionIdentifier, so a VALUE of this
// pointer-receiver type does not compile at the publish site.
func (h *Campaigncall) EventSubscriptionID() string {
	return h.CampaignID.String()
}

// ReferenceType defines
type ReferenceType string

// list of ReferenceTypes
const (
	ReferenceTypeNone ReferenceType = "none"
	ReferenceTypeCall ReferenceType = "call"
	ReferenceTypeFlow ReferenceType = "flow"
)

// Status defines
type Status string

// list of Status
const (
	StatusDialing     Status = "dialing"     // the campaigncall is dialing; a call campaigncall keeps this status after the answer, until the call ends
	StatusProgressing Status = "progressing" // only for a flow campaigncall, just before its activeflow is created; a call campaigncall stays dialing until the call ends
	StatusDone        Status = "done"        // the call or the activeflow of the campaigncall ended, or could not be started
)

// Result defines
type Result string

// list of results
const (
	ResultNone    Result = ""        // no result.
	ResultSuccess Result = "success" // success
	ResultFail    Result = "fail"    // fail
)
