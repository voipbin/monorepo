package diagnosis

import (
	"time"

	"github.com/gofrs/uuid"
)

// Status is the state of a whole diagnosis run.
type Status string

// list of statuses
const (
	StatusRunning   Status = "running"
	StatusCompleted Status = "completed"
	StatusFailed    Status = "failed"
)

// StepStatus is the verdict of one step.
type StepStatus string

// list of step statuses
const (
	StepStatusRunning StepStatus = "running"
	StepStatusPass    StepStatus = "pass"
	StepStatusWarn    StepStatus = "warn"
	StepStatusFail    StepStatus = "fail"
	StepStatusSkipped StepStatus = "skipped"
)

// Scenario selects a group of steps of a diagnosis.
type Scenario string

// list of scenarios (0 to 4 of the product spec, then history)
const (
	ScenarioStatic      Scenario = "static"       // 0: field checks and the preview of the dial spec
	ScenarioSignal      Scenario = "signal"       // 1: DNS and OPTIONS from the Kamailio external socket
	ScenarioInbound     Scenario = "inbound"      // 2: inbound path
	ScenarioInviteProbe Scenario = "invite_probe" // 3: INVITE probe (can be billed)
	ScenarioRealCall    Scenario = "real_call"    // 4: real call (no VoIPBin billing, carrier cost possible)
	ScenarioHistory     Scenario = "history"      // 5: counts of the calls that ended on the provider (read only, not a default)
)

// DefaultScenarios are the scenarios that cost nothing. history costs nothing either, but its query on the call
// table is not measured yet, so it is not a default (see docs/plans/2026-12-08-VOIP-1763-provider-diagnostics-checks-design.md).
var DefaultScenarios = []Scenario{ScenarioStatic, ScenarioSignal, ScenarioInbound}

// IsValid returns true if the scenario is known.
func (s Scenario) IsValid() bool {
	switch s {
	case ScenarioStatic, ScenarioSignal, ScenarioInbound, ScenarioInviteProbe, ScenarioRealCall, ScenarioHistory:
		return true
	}
	return false
}

// Step ids.
const (
	StepStaticFields       = "static.fields"
	StepStaticPreview      = "static.preview"
	StepStaticTech         = "static.tech"
	StepStaticHealth       = "static.health"
	StepSignalDNS          = "signal.dns"
	StepSignalOptions      = "signal.options"
	StepInboundAllowlist   = "inbound.allowlist"
	StepInboundNumber      = "inbound.number"
	StepInboundObserve     = "inbound.observe"
	StepHistoryCalls       = "history.calls"
	StepInviteProbeResult  = "invite_probe.result"
	StepRealCallConnect    = "real_call.connect"
	StepRealCallDTMF       = "real_call.dtmf"
	StepRealCallMedia      = "real_call.media"
	StepRunner             = "runner"
	maxEvidenceStringChars = 200
)

// Step is one entry of the report.
type Step struct {
	ID       string         `json:"id"`
	Scenario Scenario       `json:"scenario"`
	Status   StepStatus     `json:"status"`
	Summary  string         `json:"summary"`            // one English line
	Evidence map[string]any `json:"evidence,omitempty"` // codes, delays, addresses, the final request URI
	HintCode string         `json:"hint_code,omitempty"`
	TMStart  *time.Time     `json:"tm_start,omitempty"`
}

// Diagnosis is the report of one run.
type Diagnosis struct {
	ID         uuid.UUID `json:"id"`
	ProviderID uuid.UUID `json:"provider_id"`
	CustomerID uuid.UUID `json:"customer_id"` // the requester. Not exposed (see WebhookMessage).

	Status    Status     `json:"status"`
	Scenarios []Scenario `json:"scenarios"`

	// request echo. The numbers are shown to the superadmin who typed them; they never go to the helper.
	Destination     string    `json:"destination,omitempty"`
	Source          string    `json:"source,omitempty"`
	InboundNumberID uuid.UUID `json:"inbound_number_id,omitempty"`
	ObserveInbound  bool      `json:"observe_inbound,omitempty"`

	Steps []Step `json:"steps"`

	TMCreate *time.Time `json:"tm_create"`
	TMUpdate *time.Time `json:"tm_update"`
}

// WebhookMessage is the external view: the requester's customer id is removed.
type WebhookMessage struct {
	ID         uuid.UUID `json:"id"`
	ProviderID uuid.UUID `json:"provider_id"`

	Status    Status     `json:"status"`
	Scenarios []Scenario `json:"scenarios"`

	Destination     string    `json:"destination,omitempty"`
	Source          string    `json:"source,omitempty"`
	InboundNumberID uuid.UUID `json:"inbound_number_id,omitempty"`
	ObserveInbound  bool      `json:"observe_inbound,omitempty"`

	Steps []Step `json:"steps"`

	TMCreate *time.Time `json:"tm_create"`
	TMUpdate *time.Time `json:"tm_update"`
}

// ConvertWebhookMessage converts to the external view.
func (d *Diagnosis) ConvertWebhookMessage() *WebhookMessage {
	return &WebhookMessage{
		ID:              d.ID,
		ProviderID:      d.ProviderID,
		Status:          d.Status,
		Scenarios:       d.Scenarios,
		Destination:     d.Destination,
		Source:          d.Source,
		InboundNumberID: d.InboundNumberID,
		ObserveInbound:  d.ObserveInbound,
		Steps:           d.Steps,
		TMCreate:        d.TMCreate,
		TMUpdate:        d.TMUpdate,
	}
}

// Truncate cuts an evidence string to the maximum length.
func Truncate(s string) string {
	r := []rune(s)
	if len(r) <= maxEvidenceStringChars {
		return s
	}
	return string(r[:maxEvidenceStringChars])
}
