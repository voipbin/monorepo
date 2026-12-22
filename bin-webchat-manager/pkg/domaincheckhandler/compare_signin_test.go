package domaincheckhandler

import "testing"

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
