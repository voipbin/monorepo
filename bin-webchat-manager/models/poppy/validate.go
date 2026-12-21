package poppy

import (
	"errors"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// validation errors
var (
	ErrSlugInvalid             = errors.New("slug is invalid")
	ErrSlugReserved            = errors.New("slug is reserved")
	ErrTextInvalid             = errors.New("text is invalid")
	ErrDomainsInvalid          = errors.New("domains are invalid")
	ErrBlockedClientIDsInvalid = errors.New("blocked client ids are invalid")
)

var (
	// 3..63 characters of lowercase letters, digits and hyphen, no leading or trailing hyphen.
	regSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

	// one domain label, 1..63 characters.
	regDomainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// reservedSlugs are words that would collide with sub-paths or well-known
// names of the public routes. The list applies to new slugs only.
var reservedSlugs = map[string]struct{}{
	"api": {}, "admin": {}, "www": {}, "support": {}, "voipbin": {},
	"poppy": {}, "poppies": {}, "well-known": {}, "oauth": {}, "auth": {},
	"authorize": {}, "token": {}, "device": {}, "jwks": {},
	"conversations": {}, "messages": {}, "events": {}, "handoff": {},
	"close": {}, "register": {},
}

// IsSlugFormatValid returns true if the slug has the allowed format.
// It does not check the reserved words, so a later extension of the
// reserved list never hides an existing slug.
func IsSlugFormatValid(slug string) bool {
	return regSlug.MatchString(slug)
}

// ValidateSlug checks the format and the reserved words of a new slug.
func ValidateSlug(slug string) error {
	if !IsSlugFormatValid(slug) {
		return ErrSlugInvalid
	}
	if _, ok := reservedSlugs[slug]; ok {
		return ErrSlugReserved
	}

	return nil
}

// hasWideRune returns true if s holds a character above U+FFFF.
func hasWideRune(s string) bool {
	for _, r := range s {
		if r > 0xFFFF {
			return true
		}
	}

	return false
}

// NormalizeText trims the text and checks its length in runes and that it has no
// 4-byte character. When required is true an empty result is rejected.
func NormalizeText(s string, maxRunes int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", ErrTextInvalid
	}
	if utf8.RuneCountInString(s) > maxRunes || hasWideRune(s) || !utf8.ValidString(s) {
		return "", ErrTextInvalid
	}

	return s, nil
}

// NormalizeDomains lowercases and validates the domain list and returns a
// non-nil list.
func NormalizeDomains(domains []string) ([]string, error) {
	res := make([]string, 0, len(domains))
	if len(domains) > MaxDomains {
		return nil, ErrDomainsInvalid
	}

	seen := map[string]struct{}{}
	for _, d := range domains {
		// Only ASCII is accepted: lowercasing first would fold some non-ASCII
		// characters (for example U+212A) into ASCII letters.
		if hasNonASCII(d) {
			return nil, ErrDomainsInvalid
		}
		d = strings.ToLower(d)
		if !isHostName(d) {
			return nil, ErrDomainsInvalid
		}
		if _, ok := seen[d]; ok {
			return nil, ErrDomainsInvalid
		}
		seen[d] = struct{}{}
		res = append(res, d)
	}

	return res, nil
}

// isHostName returns true for a lowercase host name with at least two labels
// whose last label starts with a letter.
func isHostName(d string) bool {
	if d == "" || len(d) > 253 {
		return false
	}

	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !regDomainLabel.MatchString(l) {
			return false
		}
	}

	// a top-level label starts with a letter (this rejects dotted IPv4 literals and numeric labels)
	last := labels[len(labels)-1]
	return last[0] >= 'a' && last[0] <= 'z'
}

func hasNonASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}

	return false
}

// DomainsEqual returns true if both lists hold the same normalized domains,
// regardless of the order.
func DomainsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}

	x := append([]string{}, a...)
	y := append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}

	return true
}

// NormalizeBlockedClientIDs trims and validates the blocked client id list and
// returns a non-nil list.
func NormalizeBlockedClientIDs(ids []string) ([]string, error) {
	if len(ids) > MaxBlockedClientIDs {
		return nil, ErrBlockedClientIDsInvalid
	}

	res := make([]string, 0, len(ids))
	seen := map[string]struct{}{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || utf8.RuneCountInString(id) > MaxBlockedClientIDRunes || hasWideRune(id) || !utf8.ValidString(id) {
			return nil, ErrBlockedClientIDsInvalid
		}
		if _, ok := seen[id]; ok {
			return nil, ErrBlockedClientIDsInvalid
		}
		seen[id] = struct{}{}
		res = append(res, id)
	}

	return res, nil
}
