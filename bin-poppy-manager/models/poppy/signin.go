package poppy

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Scope is one permission a personal agent can ask the user for (specification 4.7).
type Scope struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Risk        ScopeRisk  `json:"risk"`
	ScopeHints  ScopeHints `json:"scope_hints"`
}

// SignInChange is a change of the sign-in settings. A nil field keeps the stored value; an empty
// source number or scope list clears it.
type SignInChange struct {
	Enabled        *bool
	SourceNumber   *string
	Scopes         *[]Scope
	DailySendLimit *int
}

// IsEmpty tells whether the change changes nothing.
func (c SignInChange) IsEmpty() bool {
	return c.Enabled == nil && c.SourceNumber == nil && c.Scopes == nil && c.DailySendLimit == nil
}

// ScopeHints are the two hints of the specification. PersonalData is a pointer so that a missing
// value is told from false.
type ScopeHints struct {
	Changes      ScopeChanges `json:"changes"`
	PersonalData *bool        `json:"personal_data"`
}

// ScopeRisk is the risk level of a scope.
type ScopeRisk string

// list of risk levels. A high risk scope can not be saved.
const (
	ScopeRiskLow  ScopeRisk = "low"
	ScopeRiskHigh ScopeRisk = "high"
)

// ScopeChanges tells what a scope can change.
type ScopeChanges string

// list of change hints
const (
	ScopeChangesNone         ScopeChanges = "none"
	ScopeChangesReversible   ScopeChanges = "reversible"
	ScopeChangesIrreversible ScopeChanges = "irreversible"
)

// sign-in limits
const (
	MaxSignInScopes          = 50
	MaxScopeNameLength       = 128
	MaxScopeDescriptionRunes = 256
	MaxSignInSourceNumber    = 16
	MinSignInDailySendLimit  = 1
	MaxSignInDailySendLimit  = 1000
	DefaultSignInDailyLimit  = 300
	scopePrefixPoppy         = "poppy:"
	scopePrefixPlatform      = "voipbin:"
)

// errors of the sign-in settings
var (
	ErrScopesInvalid = errors.New("invalid scopes")
	ErrScopeHighRisk = errors.New("a high risk scope is not allowed")
	ErrPhoneNumber   = errors.New("invalid phone number")
)

// a scope token of RFC 6749 section 3.3
var regScopeToken = regexp.MustCompile(`^[\x21\x23-\x5B\x5D-\x7E]+$`)

// a phone number of E.164
var regPhoneNumber = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)

// IsPhoneNumber tells whether the value is an E.164 phone number.
func IsPhoneNumber(v string) bool {
	return regPhoneNumber.MatchString(v)
}

// NormalizeScopes validates the scopes of a configuration and returns them trimmed, never nil.
func NormalizeScopes(scopes []Scope) ([]Scope, error) {
	if len(scopes) > MaxSignInScopes {
		return nil, ErrScopesInvalid
	}

	res := make([]Scope, 0, len(scopes))
	seen := map[string]bool{}
	for _, s := range scopes {
		if len(s.Name) > MaxScopeNameLength || !regScopeToken.MatchString(s.Name) || seen[s.Name] ||
			strings.HasPrefix(s.Name, scopePrefixPoppy) || strings.HasPrefix(s.Name, scopePrefixPlatform) {
			return nil, ErrScopesInvalid
		}
		seen[s.Name] = true

		s.Description = strings.TrimSpace(s.Description)
		if s.Description == "" || utf8.RuneCountInString(s.Description) > MaxScopeDescriptionRunes {
			return nil, ErrScopesInvalid
		}

		switch s.Risk {
		case ScopeRiskLow:
		case ScopeRiskHigh:
			return nil, ErrScopeHighRisk
		default:
			return nil, ErrScopesInvalid
		}

		switch s.ScopeHints.Changes {
		case ScopeChangesNone, ScopeChangesReversible, ScopeChangesIrreversible:
		default:
			return nil, ErrScopesInvalid
		}
		if s.ScopeHints.PersonalData == nil {
			return nil, ErrScopesInvalid
		}

		res = append(res, s)
	}

	return res, nil
}

// Normalize fills the values a stored or cached configuration may not have: an empty scope list and
// the default daily send limit. Every read goes through it.
func (h *Poppy) Normalize() {
	if h.Domains == nil {
		h.Domains = []string{}
	}
	if h.BlockedClientIDs == nil {
		h.BlockedClientIDs = []string{}
	}
	if h.SignInScopes == nil {
		h.SignInScopes = []Scope{}
	}
	if h.SignInDailySendLimit == 0 {
		h.SignInDailySendLimit = DefaultSignInDailyLimit
	}
}

// OffersSignIn tells whether an agent can start a sign-in: sign-in is on and there is a number to
// send the codes from. There is always a permission to ask for, because of the platform scopes.
func (h *Poppy) OffersSignIn() bool {
	return h.SignInEnabled && h.SignInSourceNumber != ""
}

// ScopeHistory is the platform scope that lets the company agent see the previous conversations of the
// signed in user with the same configuration.
const ScopeHistory = "voipbin:history"

// PlatformScopes returns the scopes the platform defines. Every configuration with sign-in offers them
// after its own scopes. Their names are reserved: a customer scope can not use the prefix "voipbin:".
func PlatformScopes() []Scope {
	personalData := true

	return []Scope{
		{
			Name:        ScopeHistory,
			Description: "Read your previous conversations with this company.",
			Risk:        ScopeRiskLow,
			ScopeHints:  ScopeHints{Changes: ScopeChangesNone, PersonalData: &personalData},
		},
	}
}

// OfferedScopes returns the scopes a personal agent can ask for and be granted: the scopes of the
// configuration followed by the scopes of the platform.
func (h *Poppy) OfferedScopes() []Scope {
	res := make([]Scope, 0, len(h.SignInScopes)+1)
	res = append(res, h.SignInScopes...)

	return append(res, PlatformScopes()...)
}

// ScopeNames returns the names of the offered scopes.
func (h *Poppy) ScopeNames() []string {
	offered := h.OfferedScopes()
	res := make([]string, 0, len(offered))
	for _, s := range offered {
		res = append(res, s.Name)
	}

	return res
}
