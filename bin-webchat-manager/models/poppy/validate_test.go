package poppy

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func Test_ValidateSlug(t *testing.T) {
	tests := []struct {
		name string
		slug string

		expectErr error
	}{
		{name: "normal", slug: "acme-support"},
		{name: "digits", slug: "a1b2c3"},
		{name: "min length 3", slug: "abc"},
		{name: "max length 63", slug: strings.Repeat("a", 63)},
		{name: "double hyphen inside", slug: "a--b"},
		{name: "too short", slug: "ab", expectErr: ErrSlugInvalid},
		{name: "too long 64", slug: strings.Repeat("a", 64), expectErr: ErrSlugInvalid},
		{name: "empty", slug: "", expectErr: ErrSlugInvalid},
		{name: "uppercase", slug: "Acme", expectErr: ErrSlugInvalid},
		{name: "leading hyphen", slug: "-acme", expectErr: ErrSlugInvalid},
		{name: "trailing hyphen", slug: "acme-", expectErr: ErrSlugInvalid},
		{name: "underscore", slug: "ac_me", expectErr: ErrSlugInvalid},
		{name: "dot", slug: "ac.me", expectErr: ErrSlugInvalid},
		{name: "trailing newline", slug: "acme\n", expectErr: ErrSlugInvalid},
		{name: "trailing space", slug: "acme ", expectErr: ErrSlugInvalid},
		{name: "non ascii", slug: "acmé", expectErr: ErrSlugInvalid},
		{name: "reserved api", slug: "api", expectErr: ErrSlugReserved},
		{name: "reserved well-known", slug: "well-known", expectErr: ErrSlugReserved},
		{name: "reserved conversations", slug: "conversations", expectErr: ErrSlugReserved},
		{name: "reserved poppies", slug: "poppies", expectErr: ErrSlugReserved},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSlug(tt.slug)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_IsSlugFormatValid_reservedPass(t *testing.T) {
	if !IsSlugFormatValid("api") {
		t.Errorf("Wrong match. expect: true, got: false")
	}
	if IsSlugFormatValid("Api") {
		t.Errorf("Wrong match. expect: false, got: true")
	}
}

func Test_NormalizeDomains(t *testing.T) {
	label63 := strings.Repeat("a", 63)

	tests := []struct {
		name    string
		domains []string

		expectRes []string
		expectErr bool
	}{
		{name: "nil", domains: nil, expectRes: []string{}},
		{name: "empty", domains: []string{}, expectRes: []string{}},
		{name: "normal", domains: []string{"example.com", "support.example.co.kr"}, expectRes: []string{"example.com", "support.example.co.kr"}},
		{name: "uppercase is lowercased", domains: []string{"Example.COM"}, expectRes: []string{"example.com"}},
		{name: "punycode", domains: []string{"xn--p1ai.xn--p1ai"}, expectRes: []string{"xn--p1ai.xn--p1ai"}},
		{name: "label 63", domains: []string{label63 + ".com"}, expectRes: []string{label63 + ".com"}},
		{name: "label 64", domains: []string{label63 + "a.com"}, expectErr: true},
		{name: "one label", domains: []string{"localhost"}, expectErr: true},
		{name: "scheme", domains: []string{"https://example.com"}, expectErr: true},
		{name: "port", domains: []string{"example.com:443"}, expectErr: true},
		{name: "path", domains: []string{"example.com/poppy"}, expectErr: true},
		{name: "user info", domains: []string{"user@example.com"}, expectErr: true},
		{name: "trailing dot", domains: []string{"example.com."}, expectErr: true},
		{name: "leading dot", domains: []string{".example.com"}, expectErr: true},
		{name: "empty label", domains: []string{"a..com"}, expectErr: true},
		{name: "leading hyphen label", domains: []string{"-a.example.com"}, expectErr: true},
		{name: "trailing hyphen label", domains: []string{"a-.example.com"}, expectErr: true},
		{name: "ipv4", domains: []string{"192.0.2.1"}, expectErr: true},
		{name: "numeric last label", domains: []string{"example.123"}, expectErr: true},
		{name: "kelvin sign folds to k", domains: []string{"examp\u212ae.com"}, expectErr: true},
		{name: "ipv4 with letter suffix", domains: []string{"1.2.3.4a"}, expectErr: true},
		{name: "underscore", domains: []string{"a_b.example.com"}, expectErr: true},
		{name: "non ascii", domains: []string{"exämple.com"}, expectErr: true},
		{name: "space", domains: []string{" example.com"}, expectErr: true},
		{name: "empty entry", domains: []string{""}, expectErr: true},
		{name: "duplicate", domains: []string{"example.com", "EXAMPLE.com"}, expectErr: true},
		{name: "too long total", domains: []string{strings.Repeat(label63+".", 4) + "com"}, expectErr: true},
		{name: "ten entries", domains: []string{"a1.com", "a2.com", "a3.com", "a4.com", "a5.com", "a6.com", "a7.com", "a8.com", "a9.com", "b0.com"}, expectRes: []string{"a1.com", "a2.com", "a3.com", "a4.com", "a5.com", "a6.com", "a7.com", "a8.com", "a9.com", "b0.com"}},
		{name: "eleven entries", domains: []string{"a1.com", "a2.com", "a3.com", "a4.com", "a5.com", "a6.com", "a7.com", "a8.com", "a9.com", "b0.com", "b1.com"}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := NormalizeDomains(tt.domains)
			if tt.expectErr {
				if !errors.Is(err, ErrDomainsInvalid) {
					t.Errorf("Wrong match. expect: %v, got: %v", ErrDomainsInvalid, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res == nil || !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_DomainsEqual(t *testing.T) {
	tests := []struct {
		name string
		a    []string
		b    []string

		expectRes bool
	}{
		{name: "same", a: []string{"a.com", "b.com"}, b: []string{"a.com", "b.com"}, expectRes: true},
		{name: "reordered", a: []string{"a.com", "b.com"}, b: []string{"b.com", "a.com"}, expectRes: true},
		{name: "nil and empty", a: nil, b: []string{}, expectRes: true},
		{name: "different length", a: []string{"a.com"}, b: []string{"a.com", "b.com"}},
		{name: "different value", a: []string{"a.com"}, b: []string{"b.com"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := DomainsEqual(tt.a, tt.b); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_NormalizeText(t *testing.T) {
	tests := []struct {
		name     string
		text     string
		maxRunes int
		required bool

		expectRes string
		expectErr bool
	}{
		{name: "trimmed", text: "  hello  ", maxRunes: 10, required: true, expectRes: "hello"},
		{name: "empty not required", text: "   ", maxRunes: 10, expectRes: ""},
		{name: "empty required", text: "   ", maxRunes: 10, required: true, expectErr: true},
		{name: "boundary runes ok", text: strings.Repeat("가", 255), maxRunes: 255, required: true, expectRes: strings.Repeat("가", 255)},
		{name: "boundary runes over", text: strings.Repeat("가", 256), maxRunes: 255, required: true, expectErr: true},
		{name: "4-byte rune", text: "hi \U0001F600", maxRunes: 255, required: true, expectErr: true},
		{name: "invalid utf8", text: "a\xffb", maxRunes: 255, required: true, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := NormalizeText(tt.text, tt.maxRunes, tt.required)
			if tt.expectErr {
				if !errors.Is(err, ErrTextInvalid) {
					t.Errorf("Wrong match. expect: %v, got: %v", ErrTextInvalid, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectRes, res)
			}
		})
	}
}

func Test_NormalizeBlockedClientIDs(t *testing.T) {
	hundred := make([]string, 100)
	for i := range hundred {
		hundred[i] = strings.Repeat("a", 3) + string(rune('A'+i/26)) + string(rune('a'+i%26))
	}

	tests := []struct {
		name string
		ids  []string

		expectRes []string
		expectErr bool
	}{
		{name: "nil", ids: nil, expectRes: []string{}},
		{name: "normal", ids: []string{" client-a ", "client-b"}, expectRes: []string{"client-a", "client-b"}},
		{name: "empty entry", ids: []string{"  "}, expectErr: true},
		{name: "duplicate after trim", ids: []string{"a", " a"}, expectErr: true},
		{name: "512 runes", ids: []string{strings.Repeat("가", 512)}, expectRes: []string{strings.Repeat("가", 512)}},
		{name: "513 runes", ids: []string{strings.Repeat("가", 513)}, expectErr: true},
		{name: "4-byte rune", ids: []string{"id-\U0001F600"}, expectErr: true},
		{name: "100 entries", ids: hundred, expectRes: hundred},
		{name: "101 entries", ids: append(append([]string{}, hundred...), "extra"), expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := NormalizeBlockedClientIDs(tt.ids)
			if tt.expectErr {
				if !errors.Is(err, ErrBlockedClientIDsInvalid) {
					t.Errorf("Wrong match. expect: %v, got: %v", ErrBlockedClientIDsInvalid, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res == nil || !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_PoppyJSON_listsNeverNull(t *testing.T) {
	p := &Poppy{Domains: []string{}, BlockedClientIDs: []string{}}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, k := range []string{"domains", "blocked_client_ids"} {
		if _, ok := m[k].([]any); !ok {
			t.Errorf("Wrong match. expect: %s list, got: %v", k, m[k])
		}
	}
}
