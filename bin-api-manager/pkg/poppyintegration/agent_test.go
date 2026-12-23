package poppyintegration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/cachehandler"
)

const (
	redirectURI  = "https://localhost/callback"
	codeVerifier = "0123456789012345678901234567890123456789abc"
	agentKeyID   = "agent-key"
)

// agent is a Personal Agent with its own signing key. Its key set and client metadata are put into
// the cache of the api service, so nothing is fetched and the signatures are still verified. The
// host of the client id is localhost: a lookup after a cache miss is refused by the address guard.
type agent struct {
	clientID string
	key      *ecdsa.PrivateKey
}

func newKey(t *testing.T) (*ecdsa.PrivateKey, string, string) {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("could not generate a key. err: %v", err)
	}
	public, err := key.PublicKey.Bytes()
	if err != nil {
		t.Fatalf("could not encode the key. err: %v", err)
	}
	// the uncompressed point: 0x04, x (32 bytes), y (32 bytes)

	return key, base64.RawURLEncoding.EncodeToString(public[1:33]), base64.RawURLEncoding.EncodeToString(public[33:])
}

func newAgent(t *testing.T, cache cachehandler.CacheHandler, clientID string) *agent {
	t.Helper()
	ctx := context.Background()
	key, x, y := newKey(t)
	now := time.Now().Unix()

	if err := cache.PoppyAgentSet(ctx, clientID, &poppy.AgentRecord{
		FetchedAt:   now,
		RefreshedAt: now,
		Keys:        []poppy.AgentKey{{KID: agentKeyID, Kty: "EC", Crv: "P-256", X: x, Y: y}},
	}, 10*time.Minute); err != nil {
		t.Fatalf("could not store the agent keys. err: %v", err)
	}

	sum := sha256.Sum256([]byte(clientID))
	if err := cache.PoppyClientDocSet(ctx, hex.EncodeToString(sum[:]), &poppy.ClientDocument{
		Name:         "Test Agent",
		RedirectURIs: []string{redirectURI},
	}, 10*time.Minute); err != nil {
		t.Fatalf("could not store the client metadata. err: %v", err)
	}

	return &agent{clientID: clientID, key: key}
}

func sign(t *testing.T, key *ecdsa.PrivateKey, header map[string]any, claims jwt.MapClaims) string {
	t.Helper()

	token := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	for k, v := range header {
		token.Header[k] = v
	}
	res, err := token.SignedString(key)
	if err != nil {
		t.Fatalf("could not sign. err: %v", err)
	}

	return res
}

// assertion adds a new client assertion to a form (private_key_jwt).
func (a *agent) assertion(t *testing.T, form url.Values) url.Values {
	t.Helper()
	now := time.Now()

	form.Set("client_assertion_type", poppy.ClientAssertionType)
	form.Set("client_assertion", sign(t, a.key, map[string]any{"kid": agentKeyID}, jwt.MapClaims{
		"iss": a.clientID,
		"sub": a.clientID,
		"aud": issuer,
		"iat": now.Unix(),
		"exp": now.Add(time.Minute).Unix(),
		"jti": uuid.Must(uuid.NewV4()).String(),
	}))

	return form
}

// session returns the Poppy-Session header of a new conversation request with the access token.
func (a *agent) session(t *testing.T, accessToken string) string {
	t.Helper()
	now := time.Now()
	sessionKey, x, y := newKey(t)
	thumbprint := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + x + `","y":"` + y + `"}`))

	delegation := sign(t, a.key, map[string]any{"typ": poppy.TypeDelegation, "kid": agentKeyID}, jwt.MapClaims{
		"iss": a.clientID,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour).Unix(),
		"cnf": map[string]any{"jwk": map[string]any{"kty": "EC", "crv": "P-256", "x": x, "y": y}},
	})

	ath := sha256.Sum256([]byte(accessToken))

	return sign(t, sessionKey, map[string]any{
		"typ":       poppy.TypeSession,
		"kid":       base64.RawURLEncoding.EncodeToString(thumbprint[:]),
		"poppy_dlg": delegation,
	}, jwt.MapClaims{
		"iss": a.clientID,
		"sub": "user-1",
		"aud": issuer,
		"htm": http.MethodPost,
		"htu": issuer + poppy.ConversationsURI,
		"iat": now.Unix(),
		"sid": uuid.Must(uuid.NewV4()).String(),
		"jti": uuid.Must(uuid.NewV4()).String(),
		"ath": base64.RawURLEncoding.EncodeToString(ath[:]),
	})
}

// access asks the conversation endpoint to accept a signed request with the access token.
func (f *fixture) access(t *testing.T, a *agent, accessToken string) (*poppy.Access, error) {
	t.Helper()

	return f.service.PoppyConversationAccess(context.Background(), poppyPathID, &poppy.SessionInput{
		Session:            a.session(t, accessToken),
		SessionCount:       1,
		Version:            "1.0",
		VersionCount:       1,
		Authorization:      "Bearer " + accessToken,
		AuthorizationCount: 1,
		Method:             http.MethodPost,
	})
}

// wantAccepted checks that the request with the token is signed in as the user of the token. A
// request that ignores the token is not an error, so the sign-in of the answer is checked.
func (f *fixture) wantAccepted(t *testing.T, a *agent, accessToken string, phone string, scopes ...string) {
	t.Helper()

	res, err := f.access(t, a, accessToken)
	if err != nil {
		t.Fatalf("the access token was refused. err: %v", err)
	}
	if res.SignIn == nil {
		t.Fatalf("the request is not signed in")
	}
	if res.SignIn.PhoneNumber != phone || strings.Join(res.SignIn.Scopes, " ") != strings.Join(scopes, " ") {
		t.Errorf("wrong sign-in. got: %+v, expect phone: %s, scopes: %v", res.SignIn, phone, scopes)
	}
	if res.GrantID == uuid.Nil || res.GrantID.String() != tokenClaim(t, accessToken, 1, "sub") {
		t.Errorf("wrong grant. got: %s", res.GrantID)
	}
}

func (f *fixture) wantRefused(t *testing.T, a *agent, accessToken string) {
	t.Helper()

	res, err := f.access(t, a, accessToken)
	var pe *poppy.Error
	if !errors.As(err, &pe) || pe.Code != poppy.CodeInvalidToken {
		t.Errorf("the access token was not refused. res: %+v, err: %v", res, err)
	}
}

// tokenClaim reads a member of the header (part 0) or the claims (part 1) of a token.
func tokenClaim(t *testing.T, token string, part int, name string) string {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a token")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[part])
	if err != nil {
		t.Fatalf("could not decode the token. err: %v", err)
	}
	var res map[string]any
	if errJSON := json.Unmarshal(raw, &res); errJSON != nil {
		t.Fatalf("could not parse the token. err: %v", errJSON)
	}
	v, _ := res[name].(string)

	return v
}

// post sends a form to an endpoint of the issuer.
func (f *fixture) post(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/poppies/"+poppyPathID+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res := httptest.NewRecorder()
	f.router.ServeHTTP(res, req)

	return res
}

func decode(t *testing.T, res *httptest.ResponseRecorder, out any) {
	t.Helper()

	if res.Code != http.StatusOK {
		t.Fatalf("wrong status. got: %d, body: %s", res.Code, res.Body.String())
	}
	if err := json.Unmarshal(res.Body.Bytes(), out); err != nil {
		t.Fatalf("could not parse the answer. err: %v", err)
	}
}

func wantOAuthError(t *testing.T, res *httptest.ResponseRecorder, code string) {
	t.Helper()

	var body struct {
		Error string `json:"error"`
	}
	if res.Code != http.StatusBadRequest || json.Unmarshal(res.Body.Bytes(), &body) != nil || body.Error != code {
		t.Errorf("wrong answer. expect: 400 %s, got: %d %s", code, res.Code, res.Body.String())
	}
}

// token asks the token endpoint.
func (f *fixture) token(t *testing.T, a *agent, form url.Values) *httptest.ResponseRecorder {
	t.Helper()

	return f.post("/token", a.assertion(t, form))
}

func (f *fixture) issued(t *testing.T, res *httptest.ResponseRecorder) *poppy.TokenResponse {
	t.Helper()

	var out poppy.TokenResponse
	decode(t, res, &out)
	if out.AccessToken == "" || out.RefreshToken == "" || out.TokenType != poppy.TokenTypeBearer || out.ExpiresIn <= 0 {
		t.Fatalf("incomplete token response. got: %+v", out)
	}

	return &out
}

func codeForm(code string, redirect string, verifier string) url.Values {
	return url.Values{
		"grant_type":    {poppy.GrantTypeAuthorizationCode},
		"code":          {code},
		"redirect_uri":  {redirect},
		"code_verifier": {verifier},
	}
}

func deviceForm(deviceCode string) url.Values {
	return url.Values{"grant_type": {poppy.GrantTypeDeviceCode}, "device_code": {deviceCode}}
}

func refreshForm(refreshToken string) url.Values {
	return url.Values{"grant_type": {poppy.GrantTypeRefreshToken}, "refresh_token": {refreshToken}}
}

func (f *fixture) refresh(t *testing.T, refreshToken string) *httptest.ResponseRecorder {
	t.Helper()

	return f.token(t, f.agent, refreshForm(refreshToken))
}

// keyIDs returns the key ids of the published key set.
func (f *fixture) keyIDs(t *testing.T) []string {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, "/poppies/"+poppyPathID+"/jwks.json", nil)
	res := httptest.NewRecorder()
	f.router.ServeHTTP(res, req)

	var set poppy.JWKS
	decode(t, res, &set)
	ids := make([]string, 0, len(set.Keys))
	for _, k := range set.Keys {
		ids = append(ids, k.KID)
	}

	return ids
}
