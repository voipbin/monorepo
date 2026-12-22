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
	alg, kid, ok := assertionHeader(tok.Header)
	if !ok {
		return nil, invalidClient()
	}
	claims, ok := tok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, invalidClient()
	}
	clientID, ok := assertionSubject(claims, in)
	if !ok {
		return nil, invalidClient()
	}
	expires, ok := assertionWindow(claims, now)
	if !ok {
		return nil, invalidClient()
	}
	jti, _ := claims["jti"].(string)
	if jti == "" || len(jti) > poppy.IDMaxLength {
		return nil, invalidClient()
	}

	return &assertionParts{clientID: clientID, alg: alg, kid: kid, jti: jti, expires: expires}, nil
}

// assertionHeader returns the algorithm and the key id (empty when there is none) of an accepted header.
func assertionHeader(header map[string]any) (string, string, bool) {
	alg, _ := header["alg"].(string)
	if alg != poppy.AlgDelegationES256 && alg != poppy.AlgDelegationPS384 {
		return "", "", false
	}
	for _, name := range refusedHeaderMembers {
		if _, ok := header[name]; ok {
			return "", "", false
		}
	}
	if typ, _ := header["typ"].(string); typ == poppy.TypeSession || typ == poppy.TypeDelegation {
		return "", "", false
	}
	raw, present := header["kid"]
	if !present {
		return alg, "", true
	}
	kid, ok := raw.(string)
	if !ok || kid == "" || len(kid) > poppy.IDMaxLength {
		return "", "", false
	}

	return alg, kid, true
}

// assertionSubject returns the client id that iss and sub name, when aud is the issuer.
func assertionSubject(claims jwt.MapClaims, in *AssertionInput) (string, bool) {
	iss, _ := claims["iss"].(string)
	sub, _ := claims["sub"].(string)
	if _, err := validateClientID(iss); err != nil || sub != iss || (in.ClientID != "" && in.ClientID != iss) {
		return "", false
	}
	// a single string, compared character for character
	aud, isString := claims["aud"].(string)

	return iss, isString && in.Issuer != "" && aud == in.Issuer
}

// assertionWindow checks iat, exp and nbf and returns exp.
func assertionWindow(claims jwt.MapClaims, now time.Time) (time.Time, bool) {
	iat, okIAT := numericDate(claims["iat"])
	exp, okEXP := numericDate(claims["exp"])
	if !okIAT || !okEXP || iat.After(now.Add(poppy.ClockSkew)) || exp.Before(now.Add(-poppy.ClockSkew)) {
		return time.Time{}, false
	}
	if life := exp.Sub(iat); life <= 0 || life > poppy.AssertionMaxLifetime {
		return time.Time{}, false
	}
	if raw, present := claims["nbf"]; present {
		if nbf, ok := numericDate(raw); !ok || nbf.After(now.Add(poppy.ClockSkew)) {
			return time.Time{}, false
		}
	}

	return exp, true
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
