package domaincheckhandler

import (
	"strings"
	"testing"
)

func Test_documentsEqual(t *testing.T) {
	const expected = `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1}`

	tests := []struct {
		name   string
		body   string
		expect bool
	}{
		{"same text", expected, true},
		{"white space and key order differ", "\n  {\"n\": 1, \"authorization_servers\": [ \"https://api.example.net/poppies/a-b\" ],\n \"resource\": \"https://example.com\"}\n\n", true},
		{"a unicode escape of the same text", `{"resource":"https:\/\/example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1}`, true},
		{"extra field", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1,"access":"signed_in"}`, false},
		{"missing field", `{"resource":"https://example.com","n":1}`, false},
		{"different value", `{"resource":"https://example.org","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1}`, false},
		{"different issuer", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-c"],"n":1}`, false},
		{"white space inside a string", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b "],"n":1}`, false},
		{"issuer list has a second server", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b","https://other.example.net"],"n":1}`, false},
		{"different number text", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1.0}`, false},
		{"repeated key", `{"resource":"https://example.org","resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1}`, false},
		{"repeated key in a nested object", `{"resource":"https://example.com","authorization_servers":["https://api.example.net/poppies/a-b"],"n":1,"o":{"a":1,"a":1}}`, false},
		{"byte order mark", "\ufeff" + expected, false},
		{"data after the object", expected + `{}`, false},
		{"garbage after the object", expected + `x`, false},
		{"array body", `[` + expected + `]`, false},
		{"string body", `"text"`, false},
		{"null body", `null`, false},
		{"empty body", ``, false},
		{"not json", `<html>not found</html>`, false},
		{"truncated", expected[:len(expected)-3], false},
		{"too deep", strings.Repeat(`{"a":`, 40) + `1` + strings.Repeat(`}`, 40), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := documentsEqual([]byte(tt.body), []byte(expected)); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

func Test_documentsEqual_depthLimit(t *testing.T) {
	// a document nested deeper than the limit never matches, not even itself
	deep := strings.Repeat(`{"a":`, 40) + `1` + strings.Repeat(`}`, 40)
	if documentsEqual([]byte(deep), []byte(deep)) {
		t.Errorf("Wrong match. a document deeper than the limit must not match")
	}

	shallow := strings.Repeat(`{"a":`, 10) + `1` + strings.Repeat(`}`, 10)
	if !documentsEqual([]byte(shallow), []byte(shallow)) {
		t.Errorf("Wrong match. a document within the limit must match itself")
	}
}

func Test_documentsEqual_expectedNotParsable(t *testing.T) {
	if documentsEqual([]byte(`{}`), []byte(`not json`)) {
		t.Errorf("Wrong match. an expected document that does not parse must never match")
	}
}

func Test_documentsEqual_nestedDocument(t *testing.T) {
	const expected = `{"agent":{"protocols":[{"type":"poppy","endpoint":"https://api.example.net/poppies/a-b/conversations"}]},"auth":{"disabled":true}}`

	same := `{"auth":{"disabled":true},"agent":{"protocols":[{"endpoint":"https://api.example.net/poppies/a-b/conversations","type":"poppy"}]}}`
	if !documentsEqual([]byte(same), []byte(expected)) {
		t.Errorf("Wrong match. expect: equal")
	}

	extra := `{"auth":{"disabled":true},"agent":{"protocols":[{"endpoint":"https://api.example.net/poppies/a-b/conversations","type":"poppy","access":"signed_in"}]}}`
	if documentsEqual([]byte(extra), []byte(expected)) {
		t.Errorf("Wrong match. an extra field inside a list item must not match")
	}

	otherType := `{"auth":{"disabled":true},"agent":{"protocols":[{"endpoint":"https://api.example.net/poppies/a-b/conversations","type":"mcp"}]}}`
	if documentsEqual([]byte(otherType), []byte(expected)) {
		t.Errorf("Wrong match. a different value inside a list item must not match")
	}
}
