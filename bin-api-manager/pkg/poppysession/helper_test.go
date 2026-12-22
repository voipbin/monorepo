package poppysession

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"
	"monorepo/bin-api-manager/pkg/cachehandler"

	"github.com/gofrs/uuid"
	"github.com/golang-jwt/jwt/v5"
)

const (
	testClientID  = "https://example.com/agent.json"
	testClientID2 = "https://example.com/agent2.json"
	testJWKSURI   = "https://example.com/jwks.json"
	testAudience  = "https://api.example.net/poppies/acme"
	testHTU       = "https://api.example.net/poppies/acme/conversations"
)

var (
	testNow = time.Date(2026, 12, 22, 3, 0, 0, 0, time.UTC)

	rsaOnce sync.Once
	rsaTest *rsa.PrivateKey
)

func testRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()

	rsaOnce.Do(func() {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			panic(err)
		}
		rsaTest = key
	})

	return rsaTest
}

func newECKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("could not generate a key: %v", err)
	}

	return key
}

func coord(b []byte) string {
	buf := make([]byte, 32)
	copy(buf[32-len(b):], b)
	return base64.RawURLEncoding.EncodeToString(buf)
}

func base64Raw(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func ecJWK(kid string, pub *ecdsa.PublicKey) map[string]any {
	raw, err := pub.Bytes()
	if err != nil {
		panic(err)
	}
	res := map[string]any{"kty": "EC", "crv": "P-256", "x": base64.RawURLEncoding.EncodeToString(raw[1:33]), "y": base64.RawURLEncoding.EncodeToString(raw[33:65])}
	if kid != "" {
		res["kid"] = kid
	}

	return res
}

func rsaJWK(kid string, pub *rsa.PublicKey) map[string]any {
	return map[string]any{
		"kty": "RSA",
		"kid": kid,
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString([]byte{0x01, 0x00, 0x01}),
	}
}

// fakeCache is a CacheHandler of the agent records for the tests.
type fakeCache struct {
	// the sign-in flow methods are not used by the verifier
	cachehandler.CacheHandler

	docs    map[string]*poppy.ClientDocument
	docTTLs map[string]time.Duration

	mu     sync.Mutex
	recs   map[string]*poppy.AgentRecord
	ttls   map[string]time.Duration
	getErr error
	setErr error
	sets   int
	used   map[string]time.Duration
	useErr error
}

func newFakeCache() *fakeCache {
	return &fakeCache{
		recs: map[string]*poppy.AgentRecord{}, ttls: map[string]time.Duration{},
		docs: map[string]*poppy.ClientDocument{}, docTTLs: map[string]time.Duration{},
	}
}

func (c *fakeCache) PoppyClientDocGet(_ context.Context, key string) (*poppy.ClientDocument, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.docs[key], nil
}

func (c *fakeCache) PoppyClientDocSet(_ context.Context, key string, doc *poppy.ClientDocument, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.docs[key] = doc
	c.docTTLs[key] = ttl

	return nil
}

func (c *fakeCache) Connect() error { return nil }

func (c *fakeCache) ProvisioningTokenSet(context.Context, string, uuid.UUID, time.Duration) error {
	return nil
}

func (c *fakeCache) ProvisioningTokenGet(context.Context, string) (uuid.UUID, error) {
	return uuid.Nil, nil
}

func (c *fakeCache) PoppyAssertionUse(_ context.Context, clientID string, jti string, ttl time.Duration) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.useErr != nil {
		return false, c.useErr
	}
	key := clientID + " " + jti
	if _, ok := c.used[key]; ok {
		return false, nil
	}
	if c.used == nil {
		c.used = map[string]time.Duration{}
	}
	c.used[key] = ttl

	return true, nil
}

func (c *fakeCache) PoppyAgentGet(_ context.Context, clientID string) (*poppy.AgentRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.getErr != nil {
		return nil, c.getErr
	}

	rec, ok := c.recs[clientID]
	if !ok {
		return nil, nil
	}
	cp := *rec

	return &cp, nil
}

func (c *fakeCache) PoppyAgentSet(_ context.Context, clientID string, rec *poppy.AgentRecord, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.setErr != nil {
		return c.setErr
	}

	cp := *rec
	c.recs[clientID] = &cp
	c.ttls[clientID] = ttl
	c.sets++

	return nil
}

func (c *fakeCache) get(clientID string) (*poppy.AgentRecord, time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.recs[clientID], c.ttls[clientID]
}

// testAgent is an agent: a TLS server that serves its metadata and key set, and the keys of its tokens.
type testAgent struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	cache  *fakeCache

	dlgEC  *ecdsa.PrivateKey
	dlgRSA *rsa.PrivateKey
	sess   *ecdsa.PrivateKey

	mu    sync.Mutex
	hits  map[string]int
	metaH http.HandlerFunc
	jwksH http.HandlerFunc
	now   time.Time
}

func newTestAgent(t *testing.T) *testAgent {
	t.Helper()

	a := &testAgent{
		t:      t,
		cache:  newFakeCache(),
		dlgEC:  newECKey(t),
		dlgRSA: testRSAKey(t),
		sess:   newECKey(t),
		hits:   map[string]int{},
		now:    testNow,
	}

	a.srv = httptest.NewTLSServer(http.HandlerFunc(a.serve))
	t.Cleanup(a.srv.Close)

	pool := x509.NewCertPool()
	pool.AddCert(a.srv.Certificate())
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, a.srv.Listener.Addr().String())
	}
	a.client = newGuardedClient(2*time.Second, dial, &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12})

	return a
}

func (a *testAgent) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.hits[r.URL.Path]++
	meta, jwks := a.metaH, a.jwksH
	a.mu.Unlock()

	switch r.URL.Path {
	case "/agent.json":
		if meta != nil {
			meta(w, r)
			return
		}
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	case "/alt-agent.json":
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	case "/alt-jwks.json":
		a.writeJSON(w, map[string]any{"keys": a.keys()})
	case "/agent2.json":
		a.writeJSON(w, map[string]any{"client_id": testClientID2, "jwks_uri": testJWKSURI})
	case "/jwks.json":
		if jwks != nil {
			jwks(w, r)
			return
		}
		a.writeJSON(w, map[string]any{"keys": a.keys()})
	default:
		http.NotFound(w, r)
	}
}

func (a *testAgent) writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (a *testAgent) keys() []any {
	return []any{ecJWK("dlg-ec", &a.dlgEC.PublicKey), rsaJWK("dlg-rsa", &a.dlgRSA.PublicKey)}
}

func (a *testAgent) setMeta(h http.HandlerFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.metaH = h
}

func (a *testAgent) setJWKS(h http.HandlerFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.jwksH = h
}

func (a *testAgent) hitCount(path string) int {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.hits[path]
}

func (a *testAgent) totalHits() int {
	a.mu.Lock()
	defer a.mu.Unlock()

	total := 0
	for _, n := range a.hits {
		total += n
	}

	return total
}

func (a *testAgent) clock() time.Time {
	a.mu.Lock()
	defer a.mu.Unlock()

	return a.now
}

func (a *testAgent) advance(d time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = a.now.Add(d)
}

func (a *testAgent) verifier(opts Options) Verifier {
	if opts.Client == nil {
		opts.Client = a.client
	}
	if opts.Now == nil {
		opts.Now = a.clock
	}

	return NewVerifier(a.cache, opts)
}

// buildOpts tune the tokens of a test. A nil member is the default.
type buildOpts struct {
	dlgMethod jwt.SigningMethod
	dlgKey    any
	dlgKID    string

	sessMethod jwt.SigningMethod
	sessKey    any
	sessKID    string

	dlgHeader  func(h map[string]any)
	dlgClaims  func(c jwt.MapClaims)
	sessHeader func(h map[string]any)
	sessClaims func(c jwt.MapClaims)

	omitDelegation bool
	clientID       string
}

// build returns a Poppy-Session header value.
func (a *testAgent) build(o buildOpts) string {
	a.t.Helper()

	now := a.clock()

	if o.dlgMethod == nil {
		o.dlgMethod = jwt.SigningMethodES256
	}
	if o.dlgKey == nil {
		o.dlgKey = a.dlgEC
	}
	if o.dlgKID == "" {
		o.dlgKID = "dlg-ec"
	}
	if o.sessMethod == nil {
		o.sessMethod = jwt.SigningMethodES256
	}
	if o.sessKey == nil {
		o.sessKey = a.sess
	}
	if o.sessKID == "" {
		o.sessKID = thumbprintEC(ecJWK("", &a.sess.PublicKey)["x"].(string), ecJWK("", &a.sess.PublicKey)["y"].(string))
	}

	if o.clientID == "" {
		o.clientID = testClientID
	}

	dlgClaims := jwt.MapClaims{
		"iss": o.clientID,
		"iat": now.Unix(),
		"exp": now.Add(time.Hour).Unix(),
		"cnf": map[string]any{"jwk": ecJWK("", &a.sess.PublicKey)},
	}
	if o.dlgClaims != nil {
		o.dlgClaims(dlgClaims)
	}
	dt := jwt.NewWithClaims(o.dlgMethod, dlgClaims)
	dt.Header["typ"] = poppy.TypeDelegation
	dt.Header["kid"] = o.dlgKID
	if o.dlgHeader != nil {
		o.dlgHeader(dt.Header)
	}
	dlg, err := dt.SignedString(o.dlgKey)
	if err != nil {
		a.t.Fatalf("could not sign the delegation: %v", err)
	}

	claims := jwt.MapClaims{
		"iss": o.clientID,
		"aud": testAudience,
		"sid": "sid-1",
		"sub": "user-1",
		"htm": "POST",
		"htu": testHTU,
		"iat": now.Unix(),
		"jti": "jti-1",
	}
	if o.sessClaims != nil {
		o.sessClaims(claims)
	}
	st := jwt.NewWithClaims(o.sessMethod, claims)
	st.Header["typ"] = poppy.TypeSession
	st.Header["kid"] = o.sessKID
	if !o.omitDelegation {
		st.Header["poppy_dlg"] = dlg
	}
	if o.sessHeader != nil {
		o.sessHeader(st.Header)
	}

	token, err := st.SignedString(o.sessKey)
	if err != nil {
		a.t.Fatalf("could not sign the Session JWT: %v", err)
	}

	return token
}

func (a *testAgent) input(token string) *VerifyInput {
	return &VerifyInput{Token: token, Audience: testAudience, Method: "POST", HTU: testHTU}
}
