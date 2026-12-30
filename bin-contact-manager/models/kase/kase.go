package kase

import (
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

// Case is a thin, per-channel session header that groups related
// Interactions into a start/end unit agents can pick up, work, and close --
// without touching the existing Interaction projection pipeline.
//
// Package named "kase" (not "case", a Go reserved word) following this
// monorepo's convention for keyword collisions.
//
// See docs/plans/2026-07-07-contact-case-management-design.md §3.1.
type Case struct {
	ID         uuid.UUID `json:"id"          db:"id,uuid"`
	CustomerID uuid.UUID `json:"customer_id" db:"customer_id,uuid"`

	// Peer is the remote party this Case is scoped to, stored as JSON.
	// Peer.Target is normalized via commonaddress.NormalizeTarget --
	// bit-identical to contact_addresses.target and
	// interaction.Peer.Target. NOT NULL: every Case has a peer by
	// construction (Create requires it).
	Peer commonaddress.Address `json:"peer" db:"peer,json"`

	// Local is the customer's own endpoint (number/channel/account) the
	// interaction arrived on or was placed from, first captured here by
	// this design (previously discarded -- see docs/plans/
	// 2026-07-22-case-interaction-peer-local-address-json-design.md §1).
	// ALWAYS PRESENT in JSON output (no `omitempty` -- see the note
	// below); a zero Address (no local endpoint known) serializes as
	// `"local":{}`, never an absent key.
	Local commonaddress.Address `json:"local" db:"local,json"`

	// Name/Detail are optional, freeform case metadata settable only at
	// creation time via Create (design VOIP-1243 §3.4). Empty string is
	// persisted as the column's default/empty value, not NULL.
	Name   string `json:"name,omitempty"   db:"name"`
	Detail string `json:"detail,omitempty" db:"detail"`

	// ReferenceType reuses contact_interactions.reference_type's EXISTING
	// stored vocabulary ("call", "conversation_message", ...) -- NOT
	// conversation-manager's message.ReferenceType (a different, unrelated
	// enum). Case.ReferenceType must match Interaction.ReferenceType
	// exactly for the Interaction projection join to work.
	//
	// ReferenceID is the internal VoIPBin resource id ReferenceType points
	// at (the call id when ReferenceType="call", the conversation id when
	// ReferenceType="conversation_message", etc.) -- the same
	// ReferenceType+ReferenceID pairing already used by Interaction and
	// Activeflow. It is set only at creation time via Create, derived
	// automatically by the caller (the case_create Flow action / AI tool)
	// from the call/conversation already in scope -- NEVER a user- or
	// LLM-supplied value (design docs/plans/
	// 2026-07-24-case-reference-id-design.md, corrected after an initial
	// draft wrongly treated it as a customer-supplied external reference).
	// Empty string when no such internal resource id applies. Not unique:
	// multiple Cases may share the same ReferenceID (e.g. a new Case created
	// for the same conversation after the earlier one was closed).
	ReferenceType string `json:"reference_type"         db:"reference_type"`
	ReferenceID   string `json:"reference_id,omitempty" db:"reference_id"`

	// ContactID is a nullable denormalized cache; single source of truth
	// is this column itself, every write goes through
	// casehandler.UpdateContact (design VOIP-1253).
	ContactID *uuid.UUID `json:"contact_id" db:"contact_id,uuid"`

	// Owner (OwnerType + OwnerID) is reused as-is from the conversation
	// assignment precedent. NEVER cleared by closing a Case (design §7)
	// -- this is a load-bearing invariant for /continue's authorization
	// (design §5.3).
	commonidentity.Owner

	Status       Status     `json:"status"        db:"status"`
	OpenedAt     *time.Time `json:"opened_at"      db:"opened_at"`
	ClosedAt     *time.Time `json:"closed_at"      db:"closed_at"`
	ClosedReason string     `json:"closed_reason"  db:"closed_reason"`
	ClosedByType string     `json:"closed_by_type" db:"closed_by_type"`
	ClosedByID   *uuid.UUID `json:"closed_by_id"   db:"closed_by_id,uuid"`

	// Disposition is the outcome an agent records when closing the case
	// (one of the Disposition* values). Empty for open cases and for cases
	// closed without one; the column is nullable and read as an empty string.
	Disposition string `json:"disposition" db:"disposition"`

	// PreviousCaseID is the closed Case that this Case continues. Set only
	// when Continue creates the Case; nil for every other Case, including a
	// later Case for the same peer.
	PreviousCaseID *uuid.UUID `json:"previous_case_id" db:"previous_case_id,uuid"`

	// TagIDs mirrors bin-queue-manager's Queue.TagIDs storage exactly
	// (VOIP-1254): a plain JSON column, no junction table, no reverse
	// lookup. Case tag usage is low-frequency and agent-driven (not a
	// routing hot path), so this is strictly lighter than Queue's own
	// use of the same pattern for real-time agent-tag matching.
	TagIDs []uuid.UUID `json:"tag_ids,omitempty" db:"tag_ids,json"`

	TMCreate *time.Time `json:"tm_create" db:"tm_create"`
	TMUpdate *time.Time `json:"tm_update" db:"tm_update"`
}

// ReferenceTypeCall is the stored ReferenceType value for a Case created from a
// call. Case.ReferenceType is a plain string (it mirrors
// contact_interactions.reference_type's existing vocabulary, not a typed enum),
// so this is an untyped string constant rather than a typed enum member.
//
// Introduced by docs/plans/2026-09-03-insight-ai-realtime-listen-design.md
// §5.1 step 5, which needs to test "was this Case created from a call?" from
// bin-ai-manager without repeating a bare "call" literal across services.
const ReferenceTypeCall = "call"

// ReferenceTypeConversationMessage is the stored ReferenceType value for a Case
// created from a messaging conversation (SMS/MMS, LINE, WhatsApp, webchat,
// email). Case.ReferenceID is then the conversation id. Same untyped-string
// rationale as ReferenceTypeCall above.
//
// Introduced by docs/plans/2026-09-05-insight-ai-conversation-listen-design.md
// §5.1, which branches on it from bin-ai-manager; bin-flow-manager's case_create
// action is the producer.
const ReferenceTypeConversationMessage = "conversation_message"

// Status defines the Case lifecycle status.
type Status string

// Status constants.
const (
	StatusOpen   Status = "open"
	StatusClosed Status = "closed"
)

// ClosedReason constants. ClosedReasonMerged is reserved (schema-only,
// unused until the same-channel case-merge feature is designed -- see
// design doc §2 parked table).
const (
	ClosedReasonAgentClosed = "agent_closed"
	ClosedReasonMerged      = "merged"
)

// Disposition values an agent can record when closing a case.
const (
	DispositionResolved       = "resolved"
	DispositionUnresolved     = "unresolved"
	DispositionFollowUpNeeded = "follow_up_needed"
	DispositionSpam           = "spam"
	DispositionOther          = "other"
)

// IsValidDisposition reports whether v is one of the Disposition* values.
// The empty string (no disposition) is not valid here; callers treat it as
// "not provided" before validating.
func IsValidDisposition(v string) bool {
	switch v {
	case DispositionResolved, DispositionUnresolved, DispositionFollowUpNeeded, DispositionSpam, DispositionOther:
		return true
	}
	return false
}

// ClosedByType constants.
const (
	ClosedByTypeAgent = "agent"
)
