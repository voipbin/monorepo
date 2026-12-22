package poppysession

import (
	"fmt"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
)

// VerifyAccessToken verifies an access token of the issuer against its key set. It does not know
// whether the grant was revoked since the token was issued: the caller reads the grant of GrantID.
func VerifyAccessToken(token string, keys []poppy.JWK, issuer string, now time.Time) (*poppy.AccessTokenClaims, error) {
	claims, err := verifyAccessTokenSignature(token, keys)
	if err != nil {
		return nil, err
	}

	iss, _ := claims["iss"].(string)
	aud, _ := claims["aud"].(string)
	if issuer == "" || iss != issuer || aud != issuer {
		return nil, fmt.Errorf("the access token is of another issuer or audience")
	}
	exp, okEXP := numericDate(claims["exp"])
	iat, okIAT := numericDate(claims["iat"])
	if !okEXP || !okIAT || !exp.After(now) || iat.After(now.Add(poppy.ClockSkew)) {
		return nil, fmt.Errorf("the access token is expired or not valid yet")
	}
	sub, _ := claims["sub"].(string)
	grantID, err := uuid.FromString(sub)
	if err != nil || grantID == uuid.Nil {
		return nil, fmt.Errorf("the access token has no grant")
	}
	clientID, _ := claims["client_id"].(string)
	scope, _ := claims["scope"].(string)
	scopes := strings.Fields(scope)
	if clientID == "" || len(scopes) == 0 {
		return nil, fmt.Errorf("the access token has no client or no scope")
	}

	return &poppy.AccessTokenClaims{
		Issuer:    issuer,
		GrantID:   grantID,
		ClientID:  clientID,
		Scopes:    scopes,
		IssuedAt:  iat,
		ExpiresAt: exp,
	}, nil
}

// verifyAccessTokenSignature checks the header and the signature of an access token and returns its claims.
func verifyAccessTokenSignature(token string, keys []poppy.JWK) (jwt.MapClaims, error) {
	if token == "" || len(token) > poppy.SessionHeaderMax {
		return nil, fmt.Errorf("no access token")
	}
	unverified, err := parseUnverified(token)
	if err != nil {
		return nil, fmt.Errorf("the access token is malformed")
	}
	if typ, _ := unverified.Header["typ"].(string); typ != poppy.AccessTokenType {
		return nil, fmt.Errorf("the access token has the wrong typ")
	}
	for _, name := range refusedHeaderMembers {
		if _, ok := unverified.Header[name]; ok {
			return nil, fmt.Errorf("the access token has a header member that is not allowed")
		}
	}
	kid, _ := unverified.Header["kid"].(string)
	key, err := accessTokenKey(keys, kid)
	if err != nil {
		return nil, err
	}

	parser := jwt.NewParser(jwt.WithValidMethods([]string{poppy.AccessTokenAlg}), jwt.WithoutClaimsValidation(), jwt.WithStrictDecoding())
	verified, err := parser.Parse(token, func(*jwt.Token) (any, error) { return key, nil })
	if err != nil {
		return nil, fmt.Errorf("the signature of the access token is not valid")
	}
	claims, ok := verified.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fmt.Errorf("the claims of the access token are malformed")
	}

	return claims, nil
}

// accessTokenKey returns the key of the key set with the key id.
func accessTokenKey(keys []poppy.JWK, kid string) (any, error) {
	for _, k := range keys {
		if kid == "" || k.KID != kid || k.Kty != "RSA" {
			continue
		}
		key, err := rsaKey(k.N, k.E)
		if err != nil {
			return nil, fmt.Errorf("the key of the access token is not valid: %w", err)
		}

		return key, nil
	}

	return nil, fmt.Errorf("the key of the access token is not in the key set")
}
