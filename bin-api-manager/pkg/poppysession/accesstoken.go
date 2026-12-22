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
	if token == "" || len(token) > poppy.SessionHeaderMax || issuer == "" {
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

	var key any
	for _, k := range keys {
		if kid != "" && k.KID == kid && k.Kty == "RSA" {
			key, err = rsaKey(k.N, k.E)
			if err != nil {
				return nil, fmt.Errorf("the key of the access token is not valid: %w", err)
			}
		}
	}
	if key == nil {
		return nil, fmt.Errorf("the key of the access token is not in the key set")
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

	if iss, _ := claims["iss"].(string); iss != issuer {
		return nil, fmt.Errorf("the access token is of another issuer")
	}
	if aud, _ := claims["aud"].(string); aud != issuer {
		return nil, fmt.Errorf("the access token is for another audience")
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
