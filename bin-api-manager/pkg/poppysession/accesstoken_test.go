package poppysession

import (
	"crypto/rsa"
	"strings"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
)

func Test_VerifyAccessToken(t *testing.T) {
	key := testRSAKey(t)
	other := newECKey(t)
	grantID := uuid.FromStringOrNil("5cd6a3b4-9e0a-4f55-9a57-6d0b5a1f3a10")
	set := rsaJWK("kid-1", &key.PublicKey)
	keys := []poppy.JWK{{Kty: "RSA", KID: "kid-1", N: set["n"].(string), E: set["e"].(string)}}

	type opts struct {
		method jwt.SigningMethod
		key    any
		header func(h map[string]any)
		claims func(c jwt.MapClaims)
	}
	build := func(o opts) string {
		claims := jwt.MapClaims{
			"iss": testAudience, "aud": testAudience, "sub": grantID.String(), "client_id": testClientID,
			"scope": "orders.read orders.cancel", "iat": testNow.Unix(), "exp": testNow.Add(time.Hour).Unix(),
		}
		if o.claims != nil {
			o.claims(claims)
		}
		method, signKey := jwt.SigningMethod(jwt.SigningMethodRS256), any((*rsa.PrivateKey)(key))
		if o.method != nil {
			method, signKey = o.method, o.key
		}
		tok := jwt.NewWithClaims(method, claims)
		tok.Header["typ"] = "at+jwt"
		tok.Header["kid"] = "kid-1"
		if o.header != nil {
			o.header(tok.Header)
		}
		res, err := tok.SignedString(signKey)
		if err != nil {
			t.Fatalf("could not sign: %v", err)
		}

		return res
	}

	res, err := VerifyAccessToken(build(opts{}), keys, testAudience, testNow)
	if err != nil {
		t.Fatalf("could not verify. err: %v", err)
	}
	if res.GrantID != grantID || res.ClientID != testClientID || len(res.Scopes) != 2 || !res.ExpiresAt.Equal(testNow.Add(time.Hour)) {
		t.Errorf("Wrong claims. got: %+v", res)
	}

	claim := func(k string, v any) opts { return opts{claims: func(c jwt.MapClaims) { c[k] = v }} }
	header := func(k string, v any) opts { return opts{header: func(h map[string]any) { h[k] = v }} }
	for name, token := range map[string]string{
		"empty":           "",
		"malformed":       "a.b",
		"too large":       strings.Repeat("a", poppy.SessionHeaderMax+1),
		"typ":             build(header("typ", "JWT")),
		"jwk header":      build(header("jwk", map[string]any{})),
		"unknown kid":     build(header("kid", "kid-2")),
		"no kid":          build(opts{header: func(h map[string]any) { delete(h, "kid") }}),
		"other algorithm": build(opts{method: jwt.SigningMethodES256, key: other}),
		"PS256":           build(opts{method: jwt.SigningMethodPS256, key: key}),
		"signature":       build(opts{})[:len(build(opts{}))-6] + "AAAAAA",
		"issuer":          build(claim("iss", "https://api.example.net/poppies/other")),
		"audience":        build(claim("aud", "https://api.example.net/poppies/other")),
		"expired":         build(claim("exp", testNow.Unix())),
		"no exp":          build(opts{claims: func(c jwt.MapClaims) { delete(c, "exp") }}),
		"no iat":          build(opts{claims: func(c jwt.MapClaims) { delete(c, "iat") }}),
		"future iat":      build(claim("iat", testNow.Add(time.Minute).Unix())),
		"no grant":        build(claim("sub", "+155****0100")),
		"no client":       build(claim("client_id", "")),
		"no scope":        build(claim("scope", " ")),
	} {
		t.Run(name, func(t *testing.T) {
			if res, err := VerifyAccessToken(token, keys, testAudience, testNow); err == nil || res != nil {
				t.Errorf("The token was accepted.")
			}
		})
	}
	if _, err := VerifyAccessToken(build(opts{}), nil, testAudience, testNow); err == nil {
		t.Errorf("A token was accepted without keys.")
	}
	bad := []poppy.JWK{{Kty: "RSA", KID: "kid-1", N: "AQ", E: "AQAB"}}
	if _, err := VerifyAccessToken(build(opts{}), bad, testAudience, testNow); err == nil {
		t.Errorf("A token was accepted with an invalid key.")
	}
}
