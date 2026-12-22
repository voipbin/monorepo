package poppysession

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/golang-jwt/jwt/v5"
)

// AssertionInput is the input of VerifyAssertion.
type AssertionInput struct {
	Assertion string   // the client_assertion value
	Issuer    string   // the expected aud
	ClientID  string   // the client_id of the form, empty when there is none
	Blocked   []string // the client ids that are refused before anything is fetched
}

// assertionParts is a client assertion that is parsed and whose claims are checked, unverified.
type assertionParts struct {
	clientID string
	alg      string
	kid      string
	jti      string
	expires  time.Time
}

func invalidClient() error {
	return poppy.NewOAuthError(poppy.OAuthInvalidClient)
}

// VerifyAssertion verifies a private_key_jwt client assertion (RFC 7523, specification 4.1) and
// returns its client id. A failed check is a *poppy.OAuthError with invalid_client. Every other
// error (poppy.ErrBusy, the cache, the request context) says nothing about the client.
func (v *verifier) VerifyAssertion(ctx context.Context, in *AssertionInput) (string, error) {
	a, err := parseAssertion(in, v.now())
	if err != nil {
		return "", err
	}
	if slices.Contains(in.Blocked, a.clientID) {
		return "", invalidClient()
	}

	// a key set that verifies the signature does; a cached set that does not is fetched again
	verifies := func(keys []poppy.AgentKey) bool {
		return verifyWithKeys(in.Assertion, a.alg, a.kid, keys)
	}
	keys, err := v.agentKeys(ctx, a.clientID, verifies)
	if errors.Is(err, errLookup) {
		return "", invalidClient()
	} else if err != nil {
		return "", err
	}
	if !verifies(keys) {
		return "", invalidClient()
	}

	// the lookup takes time: the assertion can have expired since it was parsed
	ttl := a.expires.Add(poppy.ClockSkew).Sub(v.now())
	if ttl <= 0 {
		return "", invalidClient()
	}
	ttl = max(ttl, time.Second)

	fresh, err := v.cache.PoppyAssertionUse(ctx, a.clientID, a.jti, ttl)
	if err != nil {
		return "", fmt.Errorf("could not record the jti: %w", err)
	}
	if !fresh {
		return "", invalidClient()
	}

	return a.clientID, nil
}

// parseAssertion checks everything of an assertion that needs nothing from the agent.
func parseAssertion(in *AssertionInput, now time.Time) (*assertionParts, error) {
	if in == nil || in.Assertion == "" || len(in.Assertion) > poppy.AssertionMaxBytes {
		return nil, invalidClient()
	}
	tok, err := parseUnverified(in.Assertion)
	if err != nil {
		return nil, invalidClient()
	}

	alg, _ := tok.Header["alg"].(string)
	if alg != poppy.AlgDelegationES256 && alg != poppy.AlgDelegationPS384 {
		return nil, invalidClient()
	}
	for _, name := range refusedHeaderMembers {
		if _, ok := tok.Header[name]; ok {
			return nil, invalidClient()
		}
	}
	if typ, _ := tok.Header["typ"].(string); typ == poppy.TypeSession || typ == poppy.TypeDelegation {
		return nil, invalidClient()
	}
	kid := ""
	if raw, present := tok.Header["kid"]; present {
		s, ok := raw.(string)
		if !ok || s == "" || len(s) > poppy.IDMaxLength {
			return nil, invalidClient()
		}
		kid = s
	}

	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, invalidClient()
	}
	iss, _ := claims["iss"].(string)
	sub, _ := claims["sub"].(string)
	if _, errClient := validateClientID(iss); errClient != nil || sub != iss || (in.ClientID != "" && in.ClientID != iss) {
		return nil, invalidClient()
	}
	// a single string, compared character for character
	if aud, isString := claims["aud"].(string); !isString || in.Issuer == "" || aud != in.Issuer {
		return nil, invalidClient()
	}

	iat, okIAT := numericDate(claims["iat"])
	exp, okEXP := numericDate(claims["exp"])
	if !okIAT || !okEXP ||
		iat.After(now.Add(poppy.ClockSkew)) || exp.Before(now.Add(-poppy.ClockSkew)) ||
		exp.Sub(iat) <= 0 || exp.Sub(iat) > poppy.AssertionMaxLifetime {
		return nil, invalidClient()
	}
	if raw, present := claims["nbf"]; present {
		if nbf, okNBF := numericDate(raw); !okNBF || nbf.After(now.Add(poppy.ClockSkew)) {
			return nil, invalidClient()
		}
	}

	jti, _ := claims["jti"].(string)
	if jti == "" || len(jti) > poppy.IDMaxLength {
		return nil, invalidClient()
	}

	return &assertionParts{clientID: iss, alg: alg, kid: kid, jti: jti, expires: exp}, nil
}

// verifyWithKeys tells whether a key of the set that fits the algorithm verifies the token. A kid
// limits the keys to the one it names.
func verifyWithKeys(token string, alg string, kid string, keys []poppy.AgentKey) bool {
	parser := jwt.NewParser(jwt.WithValidMethods([]string{alg}), jwt.WithoutClaimsValidation(), jwt.WithStrictDecoding())
	for _, k := range keys {
		if kid != "" && k.KID != kid {
			continue
		}
		key, err := delegationKey([]poppy.AgentKey{k}, k.KID, alg)
		if err != nil {
			continue
		}
		if _, errParse := parser.Parse(token, func(*jwt.Token) (any, error) { return key, nil }); errParse == nil {
			return true
		}
	}

	return false
}
