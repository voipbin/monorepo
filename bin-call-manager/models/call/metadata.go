package call

// MetadataKey defines typed keys for Call.Metadata map entries.
type MetadataKey = string

const (
	// MetadataKeyRTPDebug triggers RTP packet capture via rtpengine-proxy for debugging.
	// Set at CREATION TIME:
	//   - outgoing_call.go: set when cu.Metadata.RTPDebug is true (customer preference)
	//   - start.go: set when cs.Metadata.RTPDebug is true (incoming calls, customer preference)
	//   - providercallhandler (bin-route-manager): always forced to true for provider calls
	// status.go and startCallTypeFlow read this key from call metadata directly (no customer fetch needed).
	MetadataKeyRTPDebug MetadataKey = "rtp_debug"

	// MetadataKeyRouteProviderIDs lists provider UUIDs (as a []string) that the call
	// must be routed through in failover order. Used by internal admin-test flows.
	// Set CREATION-TIME only by server-side trusted code. When present, call-manager
	// forwards the IDs to route-manager's DialrouteList, which returns synthetic
	// dialroutes bypassing normal customer/default merging.
	MetadataKeyRouteProviderIDs MetadataKey = "route_provider_ids"

	// MetadataKeySkipSourceValidation, when set to true, instructs call-manager's
	// getValidatedSourceForOutgoingCall to return the caller-supplied source address
	// verbatim — skipping the customer-ownership lookup and the OutboundConfig-based
	// default-source fallback. Used by internal admin-test flows that must preserve a
	// source number the provider's carrier has pre-authorized (which is typically NOT
	// a number owned by any voipbin customer).
	// Set CREATION-TIME only by server-side trusted code. Do not expose in any
	// customer-facing API body.
	MetadataKeySkipSourceValidation MetadataKey = "skip_source_validation"

	// MetadataKeyCodecs sets the outbound codec preference for this call.
	// Value is a comma-separated string, e.g. "PCMU,PCMA,G729".
	// When present, call-manager adds a VBOUT-CODECS SIP header to the outgoing INVITE.
	// Overrides the customer-level OutboundConfig.Codecs when set per-call.
	// Creation-time only.
	MetadataKeyCodecs MetadataKey = "codecs"

	// MetadataKeyProviderDiagnosis marks a call that was created by a provider diagnosis (the real call scenario),
	// so a list can tell it from a customer call. Set at creation time only by server-side trusted code
	// (bin-route-manager diagnosis runner). The mark makes the call free of VoIPBin charges: call-manager skips the
	// balance validation and billing-manager creates no billing record. No customer-facing path may set it.
	MetadataKeyProviderDiagnosis MetadataKey = "provider_diagnosis"

	// MetadataKeyPushRingSessionID is the id of the push ring session of a call that joined the session through a push
	// join ticket (the call of the mobile app that answered the push). The value is the session id string, the same value
	// the push notification carries as `cancel_key`, so the app identifies its own call by an exact match. The key is an
	// identifier only; it grants nothing. Set at creation time only by server-side trusted code (call-manager's push
	// ticket join). A call without the key is not a push ticket join call.
	MetadataKeyPushRingSessionID MetadataKey = "push_ring_session_id"
)

// ValidMetadataKeys is the registry of every permitted metadata key.
// Every key that may appear in Call.Metadata MUST be declared here.
// The call-manager listen handler rejects requests with unknown keys.
//
// To add a new key:
//  1. Declare a MetadataKey constant above.
//  2. Add it to this registry.
//  3. Document whether it is creation-time only or post-creation-mutated.
var ValidMetadataKeys = map[MetadataKey]bool{
	MetadataKeyRTPDebug:             true,
	MetadataKeyRouteProviderIDs:     true,
	MetadataKeySkipSourceValidation: true,
	MetadataKeyCodecs:               true,
	MetadataKeyProviderDiagnosis:    true,
	MetadataKeyPushRingSessionID:    true,
}

// IsProviderDiagnosis returns true if the call was created by a provider diagnosis (an admin operation test).
// Only the boolean value true counts; any other value or a missing key is a normal call.
func (c *Call) IsProviderDiagnosis() bool {
	if c == nil {
		return false
	}
	return IsProviderDiagnosisMetadata(c.Metadata)
}

// IsProviderDiagnosisMetadata returns true if the given call metadata carries the provider diagnosis mark.
func IsProviderDiagnosisMetadata(metadata map[string]interface{}) bool {
	v, ok := metadata[MetadataKeyProviderDiagnosis].(bool)
	return ok && v
}
