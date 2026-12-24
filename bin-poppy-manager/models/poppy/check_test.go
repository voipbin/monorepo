package poppy

import (
	"encoding/json"
	"testing"
)

// Test_checkWireShape pins the JSON of the types that the RPCs of the domain check return.
func Test_checkWireShape(t *testing.T) {
	tests := []struct {
		name   string
		value  any
		expect string
	}{
		{
			name:   "documents",
			value:  &Documents{Domain: "example.com", PoppyJSON: "a", OAuthProtectedResource: "b"},
			expect: `{"domain":"example.com","poppy_json":"a","oauth_protected_resource":"b"}`,
		},
		{
			name: "domain check result",
			value: &DomainCheckResult{Domains: []DomainCheck{{
				Domain:                      "example.com",
				Verified:                    false,
				PoppyJSONCheck:              DocumentCheck{Verified: true, Reason: CheckReasonOK},
				OAuthProtectedResourceCheck: DocumentCheck{Verified: false, Reason: CheckReasonNotFound},
			}}},
			expect: `{"poppy":null,"domains":[{"domain":"example.com","verified":false,"poppy_json_check":{"verified":true,"reason":"ok"},"oauth_protected_resource_check":{"verified":false,"reason":"not_found"}}]}`,
		},
		{
			name:   "public state that is not served",
			value:  &PublicState{Reason: PublicStateReasonVerificationStale},
			expect: `{"serving":false,"reason":"verification_stale","poppy":null,"issuer":"","conversation_endpoint":""}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.value)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if string(got) != tt.expect {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expect, got)
			}
		})
	}
}
