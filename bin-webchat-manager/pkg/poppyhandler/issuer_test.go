package poppyhandler

import "testing"

func Test_parseIssuerBase(t *testing.T) {
	tests := []struct {
		name   string
		raw    string
		expect string
	}{
		{"default api address", "https://api.voipbin.net", "https://api.voipbin.net"},
		{"trailing slash", "https://api.example.net/", "https://api.example.net"},
		{"explicit port 443", "https://api.example.net:443", "https://api.example.net"},
		{"upper case host", "https://API.Example.NET", "https://api.example.net"},
		{"surrounding spaces", " https://api.example.net ", "https://api.example.net"},

		{"empty", "", ""},
		{"http", "http://api.example.net", ""},
		{"other port", "https://api.example.net:8443", ""},
		{"port 80", "https://api.example.net:80", ""},
		{"path", "https://api.example.net/api", ""},
		{"query", "https://api.example.net/?a=b", ""},
		{"empty query mark", "https://api.example.net?", ""},
		{"fragment", "https://api.example.net/#x", ""},
		{"user information", "https://user@api.example.net", ""},
		{"ipv4 literal", "https://203.0.113.7", ""},
		{"ipv6 literal", "https://[2001:db8::1]", ""},
		{"no scheme", "api.example.net", ""},
		{"no host", "https://", ""},
		{"opaque", "https:api.example.net", ""},
		{"not a url", "://", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseIssuerBase(tt.raw); got != tt.expect {
				t.Errorf("Wrong match. raw: %q, expect: %q, got: %q", tt.raw, tt.expect, got)
			}
		})
	}
}
