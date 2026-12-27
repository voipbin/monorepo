package verification

import (
	"strings"
	"testing"
)

func Test_NormalizeEmail(t *testing.T) {
	long := strings.Repeat("a", 64)
	tests := []struct {
		input string
		want  string
	}{
		{"a@example.com", "a@example.com"},
		{"  First.Last+tag@Sub.Example.co  ", "First.Last+tag@Sub.Example.co"},
		{long + "@example.com", long + "@example.com"},
		{long + "a@example.com", ""},
		{"a@" + strings.Repeat("b", 250) + ".com", ""},
		{"", ""},
		{"a", ""},
		{"a@b", ""},
		{"a@[127.0.0.1]", ""},
		{"@example.com", ""},
		{"a b@example.com", ""},
		{"Name <a@example.com>", ""},
		{"<a@example.com>", ""},
		{"a@example.com (x)", ""},
		{"a@example.com,b@example.com", ""},
		{"a@example.com\nb@example.com", ""},
		{"\"a\"@example.com", ""},
		{"${x}@example.com", ""},
		{"a$@example.com", ""},
		{"\u00e9@example.com", ""},
		{"a@ex_ample.com", ""},
	}

	for _, tt := range tests {
		got, ok := NormalizeEmail(tt.input)
		if got != tt.want || ok != (tt.want != "") {
			t.Errorf("Wrong match. input: %q, expect: %q, got: %q, %v", tt.input, tt.want, got, ok)
		}
	}
}

func Test_EmailInText(t *testing.T) {
	for _, text := range []string{"a@example.com", "mail me at a@example.com please", "Name <a@example.com>", "a@x.com, b@y.com"} {
		if !EmailInText(text) {
			t.Errorf("Wrong match. expect: true, text: %q", text)
		}
	}
	for _, text := range []string{"", "hello", "@ home", "a@b"} {
		if EmailInText(text) {
			t.Errorf("Wrong match. expect: false, text: %q", text)
		}
	}
}

func Test_EmailLimitKey(t *testing.T) {
	tests := map[string]string{
		"A@Example.com":         "a@example.com",
		"a+one+two@example.com": "a@example.com",
		"+a@example.com":        "+a@example.com",
		"nothing":               "nothing",
	}
	for input, want := range tests {
		if got := EmailLimitKey(input); got != want {
			t.Errorf("Wrong match. expect: %q, got: %q", want, got)
		}
	}
}
