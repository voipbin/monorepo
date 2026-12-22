package domaincheckhandler

import (
	"fmt"
	"strings"
	"testing"

	"monorepo/bin-webchat-manager/models/poppy"
)

func Test_documentsEqual_signInMembers(t *testing.T) {
	const off = `{"auth":{"disabled":true,"issuer":"https://api.example.net/poppies/shop"},"agent":{}}`
	const on = `{"auth":{"disabled":false,"issuer":"https://api.example.net/poppies/shop","scopes":{"a":"A"},"scope_hints":{"a":{"changes":"none","personal_data":false}}},"agent":{}}`
	const resource = `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/shop"]}`

	tests := []struct {
		name     string
		body     string
		expected string
		equal    bool
	}{
		{"published off, generated on", off, on, true},
		{"published on, generated off", on, off, true},
		{"another issuer", `{"auth":{"disabled":false,"issuer":"https://evil.example/poppies/shop"},"agent":{}}`, on, false},
		{"another member of auth", `{"auth":{"disabled":true,"issuer":"https://api.example.net/poppies/shop","extra":1},"agent":{}}`, off, false},
		{"no auth", `{"agent":{}}`, off, false},
		{"auth is not an object", `{"auth":true,"agent":{}}`, off, false},
		{"another agent", `{"auth":{"disabled":true,"issuer":"https://api.example.net/poppies/shop"},"agent":{"x":1}}`, on, false},
		{"the other document is compared in full", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/shop"],"auth":{}}`, resource, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := documentsEqual([]byte(tt.body), []byte(tt.expected)); res != tt.equal {
				t.Errorf("Wrong match. expect: %t, got: %t", tt.equal, res)
			}
		})
	}
}

// the largest sign-in settings still give a document the check reads completely
func Test_maxDocumentBytes_fitsTheLargestSignIn(t *testing.T) {
	personal := true
	p := &poppy.Poppy{Name: "Shop", SignInEnabled: true, SignInSourceNumber: "+12025550100"}
	for i := range poppy.MaxSignInScopes {
		name := fmt.Sprintf("%02d", i)
		p.SignInScopes = append(p.SignInScopes, poppy.Scope{
			Name:        name + strings.Repeat("s", poppy.MaxScopeNameLength-len(name)),
			Description: strings.Repeat("\U0001F600", poppy.MaxScopeDescriptionRunes),
			ScopeHints:  poppy.ScopeHints{Changes: poppy.ScopeChangesIrreversible, PersonalData: &personal},
		})
	}

	res, err := poppy.BuildPoppyJSON(p, "example.com", "https://api.example.net/poppies/shop")
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(res) > maxDocumentBytes {
		t.Errorf("Wrong match. document: %d bytes, limit: %d", len(res), maxDocumentBytes)
	}
}
