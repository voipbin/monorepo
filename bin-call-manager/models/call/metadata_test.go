package call

import "testing"

func Test_ValidMetadataKeys_contains_all_declared_constants(t *testing.T) {
	// Every declared MetadataKey constant must be registered.
	required := []MetadataKey{
		MetadataKeyRTPDebug,
		MetadataKeyRouteProviderIDs,
		MetadataKeySkipSourceValidation,
		MetadataKeyCodecs, // add this
		MetadataKeyPushRingSessionID,
	}
	for _, k := range required {
		if !ValidMetadataKeys[k] {
			t.Errorf("MetadataKey %q is declared but missing from ValidMetadataKeys", k)
		}
	}
}

func Test_ValidMetadataKeys_rejects_unknown(t *testing.T) {
	if ValidMetadataKeys["route_providers_ids"] { // typo
		t.Error("ValidMetadataKeys should not accept typo key")
	}
	if ValidMetadataKeys[""] {
		t.Error("ValidMetadataKeys should not accept empty key")
	}
}

func Test_IsProviderDiagnosis(t *testing.T) {
	tests := []struct {
		name     string
		call     *Call
		metadata map[string]interface{}
		expect   bool
	}{
		{"true", &Call{Metadata: map[string]interface{}{MetadataKeyProviderDiagnosis: true}}, map[string]interface{}{MetadataKeyProviderDiagnosis: true}, true},
		{"false", &Call{Metadata: map[string]interface{}{MetadataKeyProviderDiagnosis: false}}, map[string]interface{}{MetadataKeyProviderDiagnosis: false}, false},
		{"string true is not a mark", &Call{Metadata: map[string]interface{}{MetadataKeyProviderDiagnosis: "true"}}, map[string]interface{}{MetadataKeyProviderDiagnosis: "true"}, false},
		{"other key only", &Call{Metadata: map[string]interface{}{MetadataKeyRTPDebug: true}}, map[string]interface{}{MetadataKeyRTPDebug: true}, false},
		{"nil metadata", &Call{}, nil, false},
		{"nil call", nil, nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.call.IsProviderDiagnosis(); got != tt.expect {
				t.Errorf("Wrong match. IsProviderDiagnosis expect: %v, got: %v", tt.expect, got)
			}
			if got := IsProviderDiagnosisMetadata(tt.metadata); got != tt.expect {
				t.Errorf("Wrong match. IsProviderDiagnosisMetadata expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}
