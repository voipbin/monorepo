package poppysession

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/url"
	"strings"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/golang-jwt/jwt/v5"
)

// refusedHeaderMembers are header members that name where a key is, or that a verifier must understand.
var refusedHeaderMembers = []string{"jku", "x5u", "jwk", "crit"}

// lookupDescription is the one description of every failed lookup of an agent, so that an answer does not
// tell what a chosen address did when this service fetched it.
const lookupDescription = poppy.AgentNotVerified

func invalid(format string, args ...any) *poppy.Error {
	return poppy.NewErrorf(poppy.CodeInvalidSession, format, args...)
}

// Verify verifies the Session JWT of a request. The steps, in order, each end the call on a failure:
//  1. the token shape, the header and the client id (iss) shape;
//  2. the claims that need nothing from the agent;
//  3. the delegation, unverified, and the binding of the Session key to it;
//  4. the lookup of the agent (key set);
//  5. the signatures, and the claims taken from the verified Session.
func (v *verifier) Verify(ctx context.Context, in *VerifyInput) (*Claims, error) {
	now := v.now()

	if in == nil || in.Token == "" || len(in.Token) > poppy.SessionHeaderMax {
		return nil, invalid("the Session header is missing or too large")
	}

	// steps 1 and 2
	sess, err := parseSession(in, now)
	if err != nil {
		return nil, err
	}

	// step 3
	dlg, err := parseDelegation(sess, now)
	if err != nil {
		return nil, err
	}

	if in.Precheck != nil {
		sub, _ := sess.claims["sub"].(string)
		if errPre := in.Precheck(sess.issuer, sub); errPre != nil {
			return nil, errPre
		}
	}

	// step 4
	keys, err := v.agentKeys(ctx, sess.issuer, func(keys []poppy.AgentKey) bool { return hasKID(keys, dlg.kid) })
	if err != nil {
		if errors.Is(err, errLookup) {
			return nil, invalid("%s", lookupDescription)
		}
		return nil, err
	}

	// step 5
	return verifySignatures(in, now, sess, dlg, keys)
}

// sessionParts is a Session JWT that is parsed and whose claims that need nothing from the agent are checked.
type sessionParts struct {
	issuer string
	kid    string
	dlgRaw string
	claims jwt.MapClaims
}

// delegationParts is a delegation that is parsed, unverified, and bound to the Session key.
type delegationParts struct {
	raw        string
	alg        string
	kid        string
	sessionKey *ecdsa.PublicKey
}

// parseSession runs the steps 1 and 2: the shape of the token, its header and the claims that need nothing from the agent.
func parseSession(in *VerifyInput, now time.Time) (*sessionParts, error) {
	sessTok, err := parseUnverified(in.Token)
	if err != nil {
		return nil, invalid("the Session JWT is malformed")
	}
	if errHeader := checkHeader(sessTok.Header, poppy.TypeSession); errHeader != nil {
		return nil, errHeader
	}
	if alg, _ := sessTok.Header["alg"].(string); alg != poppy.AlgSession {
		return nil, invalid("the Session JWT algorithm is not allowed")
	}
	kid, _ := sessTok.Header["kid"].(string)
	dlgRaw, _ := sessTok.Header["poppy_dlg"].(string)
	if kid == "" || dlgRaw == "" {
		return nil, invalid("the Session JWT has no key id or no delegation")
	}

	claims, ok := sessTok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, invalid("the Session JWT claims are malformed")
	}
	issuer, _ := claims["iss"].(string)
	if _, errClient := validateClientID(issuer); errClient != nil {
		return nil, invalid("iss is not a valid client id")
	}

	if _, errClaims := sessionClaims(claims, in, now); errClaims != nil {
		return nil, errClaims
	}

	return &sessionParts{issuer: issuer, kid: kid, dlgRaw: dlgRaw, claims: claims}, nil
}

// parseDelegation runs the step 3: the delegation, unverified, and the binding of the Session key to it.
func parseDelegation(sess *sessionParts, now time.Time) (*delegationParts, error) {
	dlgTok, err := parseUnverified(sess.dlgRaw)
	if err != nil {
		return nil, invalid("the delegation is malformed")
	}
	if errHeader := checkHeader(dlgTok.Header, poppy.TypeDelegation); errHeader != nil {
		return nil, errHeader
	}
	alg, _ := dlgTok.Header["alg"].(string)
	if alg != poppy.AlgDelegationES256 && alg != poppy.AlgDelegationPS384 {
		return nil, invalid("the delegation algorithm is not allowed")
	}
	kid, _ := dlgTok.Header["kid"].(string)
	if kid == "" || len(kid) > poppy.IDMaxLength {
		return nil, invalid("the delegation has no key id")
	}

	claims, ok := dlgTok.Claims.(jwt.MapClaims)
	if !ok {
		return nil, invalid("the delegation claims are malformed")
	}
	sessionKey, err := checkDelegationClaims(claims, sess.issuer, sess.kid, now)
	if err != nil {
		return nil, err
	}

	return &delegationParts{raw: sess.dlgRaw, alg: alg, kid: kid, sessionKey: sessionKey}, nil
}

// verifySignatures runs the step 5: the signatures, and the claims taken from the verified Session.
func verifySignatures(in *VerifyInput, now time.Time, sess *sessionParts, dlg *delegationParts, keys []poppy.AgentKey) (*Claims, error) {
	dlgKey, err := delegationKey(keys, dlg.kid, dlg.alg)
	if err != nil {
		return nil, invalid("the delegation key was not found in the key set")
	}

	parser := func(alg string) *jwt.Parser {
		return jwt.NewParser(jwt.WithValidMethods([]string{alg}), jwt.WithoutClaimsValidation(), jwt.WithStrictDecoding())
	}
	delegation, errParse := parser(dlg.alg).Parse(dlg.raw, func(*jwt.Token) (any, error) { return dlgKey, nil })
	if errParse != nil {
		return nil, invalid("the delegation signature is not valid")
	}
	expiry, err := delegationExpiry(delegation)
	if err != nil {
		return nil, err
	}

	verified, err := parser(poppy.AlgSession).Parse(in.Token, func(*jwt.Token) (any, error) { return dlg.sessionKey, nil })
	if err != nil {
		return nil, invalid("the Session signature is not valid")
	}
	verifiedClaims, ok := verified.Claims.(jwt.MapClaims)
	if !ok {
		return nil, invalid("the Session JWT claims are malformed")
	}

	res, err := sessionClaims(verifiedClaims, in, now)
	if err != nil {
		return nil, err
	}
	res.DelegationExpiry = expiry

	return res, nil
}

// delegationExpiry reads the exp of a verified delegation.
func delegationExpiry(delegation *jwt.Token) (time.Time, error) {
	claims, ok := delegation.Claims.(jwt.MapClaims)
	if !ok {
		return time.Time{}, invalid("the delegation claims are malformed")
	}

	res, ok := numericDate(claims["exp"])
	if !ok {
		return time.Time{}, invalid("the delegation has no iat or no exp")
	}

	return res, nil
}

func parseUnverified(token string) (*jwt.Token, error) {
	if strings.Count(token, ".") != 2 {
		return nil, fmt.Errorf("a JWT has three parts")
	}

	tok, _, err := jwt.NewParser().ParseUnverified(token, jwt.MapClaims{})
	return tok, err
}

func checkHeader(header map[string]any, typ string) *poppy.Error {
	if t, _ := header["typ"].(string); t != typ {
		return invalid("a token has the wrong typ")
	}
	for _, name := range refusedHeaderMembers {
		if _, ok := header[name]; ok {
			return invalid("a token has a header member that is not allowed")
		}
	}

	return nil
}

// sessionClaims checks the claims of a Session JWT that need nothing from the agent and returns them.
func sessionClaims(claims jwt.MapClaims, in *VerifyInput, now time.Time) (*Claims, error) {
	if err := checkRequestClaims(claims, in, now); err != nil {
		return nil, err
	}

	sid, _ := claims["sid"].(string)
	if !poppy.IsID(sid) {
		return nil, invalid("sid is missing or malformed")
	}
	sub, _ := claims["sub"].(string)
	if sub == "" || len(sub) > poppy.IDMaxLength {
		return nil, invalid("sub is missing or malformed")
	}
	jti, _ := claims["jti"].(string)
	if jti == "" || len(jti) > poppy.IDMaxLength {
		return nil, invalid("jti is missing or malformed")
	}

	agentID := ""
	if raw, present := claims["agent_id"]; present {
		s, isString := raw.(string)
		if !isString || len(s) > poppy.IDMaxLength {
			return nil, invalid("agent_id is malformed")
		}
		agentID = s
	}

	if err := checkATH(claims, in.AccessToken); err != nil {
		return nil, err
	}

	iss, _ := claims["iss"].(string)

	return &Claims{ClientID: iss, UserID: sub, SessionID: sid, AgentID: agentID}, nil
}

// checkRequestClaims checks that the Session is made for this request: aud, htm, htu and iat.
func checkRequestClaims(claims jwt.MapClaims, in *VerifyInput, now time.Time) error {
	if aud, ok := claims["aud"].(string); !ok || aud != in.Audience {
		return invalid("aud is not the issuer of this endpoint")
	}
	if htm, ok := claims["htm"].(string); !ok || htm != in.Method {
		return invalid("htm is not the method of the request")
	}

	htu, ok := claims["htu"].(string)
	if !ok || strings.ContainsAny(htu, "?#") {
		return invalid("htu is missing or has a query or a fragment")
	}
	got, errGot := normalizeURL(htu)
	want, errWant := normalizeURL(in.HTU)
	if errGot != nil || errWant != nil || got != want {
		return invalid("htu is not the URL of the request")
	}

	iat, ok := numericDate(claims["iat"])
	if !ok || iat.Before(now.Add(-poppy.IATPast)) || iat.After(now.Add(poppy.IATFuture)) {
		return invalid("iat is missing or outside the accepted window")
	}

	return nil
}

// checkATH checks that ath is present exactly when an access token is.
func checkATH(claims jwt.MapClaims, accessToken string) error {
	ath, hasATH := claims["ath"]
	if accessToken == "" {
		if hasATH {
			return invalid("ath is present without an access token")
		}
		return nil
	}

	sum := sha256.Sum256([]byte(accessToken))
	if s, isString := ath.(string); !hasATH || !isString || s != base64.RawURLEncoding.EncodeToString(sum[:]) {
		return invalid("ath does not match the access token")
	}

	return nil
}

// checkDelegationClaims checks the claims of a delegation and returns the delegated Session key.
func checkDelegationClaims(claims jwt.MapClaims, issuer, sessionKID string, now time.Time) (*ecdsa.PublicKey, error) {
	if iss, _ := claims["iss"].(string); iss != issuer {
		return nil, invalid("the delegation iss is not the Session iss")
	}

	iat, okIAT := numericDate(claims["iat"])
	exp, okEXP := numericDate(claims["exp"])
	if !okIAT || !okEXP {
		return nil, invalid("the delegation has no iat or no exp")
	}
	if !exp.After(now) {
		return nil, invalid("the delegation is expired")
	}
	if iat.After(now.Add(poppy.IATFuture)) {
		return nil, invalid("the delegation iat is in the future")
	}
	if life := exp.Sub(iat); life <= 0 || life > poppy.DelegationMax {
		return nil, invalid("the delegation lifetime is not allowed")
	}

	cnf, _ := claims["cnf"].(map[string]any)
	key, thumbprint, err := parseDelegatedKey(cnf["jwk"])
	if err != nil {
		return nil, invalid("the delegated key is not valid")
	}
	if thumbprint != sessionKID {
		return nil, invalid("the Session kid is not the thumbprint of the delegated key")
	}

	return key, nil
}

// delegationKey returns the key of the key set that verifies a delegation of the algorithm.
func delegationKey(keys []poppy.AgentKey, kid, alg string) (any, error) {
	wantKty := "EC"
	if alg == poppy.AlgDelegationPS384 {
		wantKty = "RSA"
	}

	for _, k := range keys {
		if k.KID != kid || k.Kty != wantKty {
			continue
		}
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if k.Alg != "" && k.Alg != alg {
			continue
		}

		return publicKey(k)
	}

	return nil, fmt.Errorf("no key")
}

// numericDate reads a JWT NumericDate.
func numericDate(raw any) (time.Time, bool) {
	f, ok := raw.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) || f <= 0 || f >= 9e9 {
		return time.Time{}, false
	}

	return time.Unix(0, int64(f*1e9)), true
}

// normalizeURL returns the comparable form of an absolute http or https URL without query and fragment:
// lower case scheme and host, no default port.
func normalizeURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}

	scheme := strings.ToLower(u.Scheme)
	if (scheme != "https" && scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("not an absolute URL")
	}

	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}

	return scheme + "://" + host + u.EscapedPath(), nil
}
