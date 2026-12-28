package poppy

import (
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-flow-manager/models/verification"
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
	Enabled        *bool // the master switch over both methods
	PhoneEnabled   *bool
	EmailEnabled   *bool
	SourceNumber   *string
	Scopes         *[]Scope
	DailySendLimit *int
}

// IsEmpty tells whether the change changes nothing.
func (c SignInChange) IsEmpty() bool {
	return c.Enabled == nil && c.PhoneEnabled == nil && c.EmailEnabled == nil && c.SourceNumber == nil && c.Scopes == nil && c.DailySendLimit == nil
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

	ErrSignInMethodConflict = errors.New("the sign-in switches contradict each other")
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

// SignInMethod is how a user proves who they are.
type SignInMethod string

// list of sign-in methods
const (
	SignInMethodPhone SignInMethod = "phone" // a code by text message
	SignInMethodEmail SignInMethod = "email" // a code by email
)

// PhoneSignIn tells whether a phone sign-in can start: the method is on and there is a number to
// send the codes from.
func (h *Poppy) PhoneSignIn() bool {
	return h.SignInEnabled && h.SignInSourceNumber != ""
}

// EmailSignIn tells whether an email sign-in can start.
func (h *Poppy) EmailSignIn() bool {
	return h.SignInEmailEnabled
}

// OffersSignIn tells whether an agent can start a sign-in with at least one method. There is always
// a permission to ask for, because of the platform scopes.
func (h *Poppy) OffersSignIn() bool {
	return h.PhoneSignIn() || h.EmailSignIn()
}

// SignInOn tells whether a method is turned on.
func (h *Poppy) SignInOn() bool {
	return h.SignInEnabled || h.SignInEmailEnabled
}

// MethodEnabled tells whether the method is turned on. An unknown method is off.
func (h *Poppy) MethodEnabled(m SignInMethod) bool {
	switch m {
	case SignInMethodPhone:
		return h.SignInEnabled
	case SignInMethodEmail:
		return h.SignInEmailEnabled
	default:
		return false
	}
}

// MethodOfAccount returns the method of a proven account. Exactly one of the phone number and the
// email address must be set; an absent address never means "phone".
func MethodOfAccount(phoneNumber string, email string) (SignInMethod, bool) {
	switch {
	case phoneNumber != "" && email == "":
		return SignInMethodPhone, true
	case email != "" && phoneNumber == "":
		return SignInMethodEmail, true
	default:
		return "", false
	}
}

// IsSignInEmail tells whether the value is the canonical form of an email address that can be a
// sign-in account: one plain address of at most 254 bytes, in lower case and without spaces around it.
func IsSignInEmail(v string) bool {
	res, ok := NormalizeSignInEmail(v)

	return ok && res == v
}

// NormalizeSignInEmail returns the canonical form of an email address. Addresses that differ only in
// case are one account. A "+" part is kept: it may belong to another person.
func NormalizeSignInEmail(v string) (string, bool) {
	address, ok := verification.NormalizeEmail(v)
	if !ok {
		return "", false
	}
	res, err := commonaddress.NormalizeTarget(commonaddress.TypeEmail, address)
	if err != nil || res == "" {
		return "", false
	}

	return res, true
}

// ResolveSignIn returns which methods are on after the change. create is true for a new
// configuration, where nothing is stored yet.
//
// An update first treats a switch that equals the stored state as not given, so a client that sends
// back the whole object with one change behaves as before there were two methods.
func ResolveSignIn(storedPhone bool, storedEmail bool, c SignInChange, create bool) (bool, bool, error) {
	master, phone, email := c.Enabled, c.PhoneEnabled, c.EmailEnabled

	if !create {
		unchanged := func(v *bool, stored bool) *bool {
			if v != nil && *v == stored {
				return nil
			}

			return v
		}
		master = unchanged(master, storedPhone || storedEmail)
		phone = unchanged(phone, storedPhone)
		email = unchanged(email, storedEmail)
	}

	isTrue := func(v *bool) bool { return v != nil && *v }
	orStored := func(v *bool, stored bool) bool {
		if v != nil {
			return *v
		}

		return stored
	}

	if master != nil && !*master {
		if isTrue(phone) || isTrue(email) {
			return false, false, ErrSignInMethodConflict
		}

		return false, false, nil
	}

	resPhone, resEmail := orStored(phone, storedPhone), orStored(email, storedEmail)
	if master != nil {
		// the master switch alone turns phone on, as it did when phone was the only method
		if phone == nil && email == nil {
			return true, resEmail, nil
		}
		if create && !resPhone && !resEmail {
			return false, false, ErrSignInMethodConflict
		}
	}

	return resPhone, resEmail, nil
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
