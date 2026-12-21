package poppy

import (
	"encoding/json"
	"testing"
)

func Test_AuthorizationServerMetadata_json(t *testing.T) {
	tests := []struct {
		name string
		md   AuthorizationServerMetadata

		expect string
	}{
		{
			name: "all members",
			md: AuthorizationServerMetadata{
				Issuer:                 "https://api.example.net/poppies/acme-support",
				TokenEndpoint:          "https://api.example.net/poppies/acme-support/token",
				RevocationEndpoint:     "https://api.example.net/poppies/acme-support/revoke",
				GrantTypesSupported:    []string{GrantTypeRefreshToken},
				ResponseTypesSupported: []string{},
				ProtectedResources:     []string{"https://example.com", "https://shop.example.com"},
			},
			expect: `{"issuer":"https://api.example.net/poppies/acme-support","token_endpoint":"https://api.example.net/poppies/acme-support/token","revocation_endpoint":"https://api.example.net/poppies/acme-support/revoke","grant_types_supported":["refresh_token"],"response_types_supported":[],"protected_resources":["https://example.com","https://shop.example.com"]}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.md)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if string(got) != tt.expect {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expect, got)
			}
		})
	}
}
