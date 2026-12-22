package poppysession

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/golang-jwt/jwt/v5"
)

type assertionOpts struct {
	method jwt.SigningMethod
	key    any
	kid    string // "-" leaves the header out
	claims func(c jwt.MapClaims)
	header func(h map[string]any)
}

func (a *testAgent) assertion(o assertionOpts) string {
	a.t.Helper()

	if o.method == nil {
		o.method, o.key = jwt.SigningMethodES256, a.dlgEC
		if o.kid == "" {
			o.kid = "dlg-ec"
		}
	}
	now := a.clock()
	claims := jwt.MapClaims{
		"iss": testClientID,
		"sub": testClientID,
		"aud": testAudience,
		"iat": now.Unix(),
		"exp": now.Add(time.Minute).Unix(),
		"jti": "jti-assertion",
	}
	if o.claims != nil {
		o.claims(claims)
	}
	tok := jwt.NewWithClaims(o.method, claims)
	if o.kid != "-" {
		tok.Header["kid"] = o.kid
	}
	if o.header != nil {
		o.header(tok.Header)
	}
	res, err := tok.SignedString(o.key)
	if err != nil {
		a.t.Fatalf("could not sign the assertion: %v", err)
	}

	return res
}

func verifyAssertion(v Verifier, token string) (string, error) {
	return v.VerifyAssertion(context.Background(), &AssertionInput{Assertion: token, Issuer: testAudience})
}

func assertInvalidClient(t *testing.T, err error) {
	t.Helper()
	var oe *poppy.OAuthError
	if !errors.As(err, &oe) || oe.Code != poppy.OAuthInvalidClient {
		t.Errorf("Wrong error. expect: invalid_client, got: %v", err)
	}
}

func Test_VerifyAssertion_accepted(t *testing.T) {
	tests := []struct {
		name string
		opts func(a *testAgent) assertionOpts
	}{
		{"ES256", func(*testAgent) assertionOpts { return assertionOpts{} }},
		{"PS384", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodPS384, key: a.dlgRSA, kid: "dlg-rsa"}
		}},
		{"ES256 without kid", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodES256, key: a.dlgEC, kid: "-"}
		}},
		{"PS384 without kid", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodPS384, key: a.dlgRSA, kid: "-"}
		}},
		{"nbf now", func(a *testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) { c["nbf"] = a.clock().Unix() }}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			got, err := verifyAssertion(a.verifier(Options{}), a.assertion(tt.opts(a)))
			if err != nil || got != testClientID {
				t.Errorf("Wrong result. got: %q, err: %v", got, err)
			}
		})
	}
}

func Test_VerifyAssertion_refused(t *testing.T) {
	set := func(k string, v any) func(a *testAgent) assertionOpts {
		return func(*testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) { c[k] = v }}
		}
	}
	del := func(k string) func(a *testAgent) assertionOpts {
		return func(*testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) { delete(c, k) }}
		}
	}
	header := func(k string, v any) func(a *testAgent) assertionOpts {
		return func(*testAgent) assertionOpts {
			return assertionOpts{header: func(h map[string]any) { h[k] = v }}
		}
	}
	at := func(k string, d time.Duration) func(a *testAgent) assertionOpts {
		return func(a *testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) { c[k] = a.clock().Add(d).Unix() }}
		}
	}
	tests := []struct {
		name string
		opts func(a *testAgent) assertionOpts
		// fetched tells whether the refusal comes after the lookup of the agent
		fetched bool
	}{
		{"no iss", del("iss"), false},
		{"iss is not a client id", set("iss", "agent"), false},
		{"sub differs", set("sub", testClientID2), false},
		{"aud is the token endpoint", set("aud", testAudience+"/token"), false},
		{"aud is a list", set("aud", []string{testAudience}), false},
		{"no aud", del("aud"), false},
		{"no iat", del("iat"), false},
		{"no exp", del("exp"), false},
		{"no jti", del("jti"), false},
		{"long jti", set("jti", strings.Repeat("a", poppy.IDMaxLength+1)), false},
		{"expired", func(a *testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) {
				c["iat"] = a.clock().Add(-2 * time.Minute).Unix()
				c["exp"] = a.clock().Add(-time.Minute).Unix()
			}}
		}, false},
		{"iat in the future", func(a *testAgent) assertionOpts {
			return assertionOpts{claims: func(c jwt.MapClaims) {
				c["iat"] = a.clock().Add(time.Minute).Unix()
				c["exp"] = a.clock().Add(2 * time.Minute).Unix()
			}}
		}, false},
		{"exp before iat", at("exp", -time.Second), false},
		{"too long", at("exp", poppy.AssertionMaxLifetime+time.Second), false},
		{"nbf in the future", at("nbf", time.Minute), false},
		{"Session typ", header("typ", poppy.TypeSession), false},
		{"delegation typ", header("typ", poppy.TypeDelegation), false},
		{"jwk header", header("jwk", map[string]any{}), false},
		{"jku header", header("jku", "https://example.com/k"), false},
		{"empty kid", header("kid", ""), false},
		{"x5u header", header("x5u", "https://example.com/k"), false},
		{"crit header", header("crit", []string{"exp"}), false},
		{"HS256", func(*testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodHS256, key: []byte("secret"), kid: "dlg-ec"}
		}, false},
		{"RS256", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodRS256, key: a.dlgRSA, kid: "dlg-rsa"}
		}, false},
		{"unknown kid", header("kid", "other"), true},
		{"kid of a key of another type", header("kid", "dlg-rsa"), true},
		{"signed with another key", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodES256, key: a.sess, kid: "dlg-ec"}
		}, true},
		{"another key without kid", func(a *testAgent) assertionOpts {
			return assertionOpts{method: jwt.SigningMethodES256, key: a.sess, kid: "-"}
		}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			got, err := verifyAssertion(a.verifier(Options{}), a.assertion(tt.opts(a)))
			assertInvalidClient(t, err)
			if got != "" {
				t.Errorf("A client id was returned.")
			}
			if fetched := a.totalHits() > 0; fetched != tt.fetched {
				t.Errorf("Wrong lookup. expect: %v, got: %v", tt.fetched, fetched)
			}
			if len(a.cache.used) != 0 {
				t.Errorf("The jti of a refused assertion was recorded.")
			}
		})
	}
}

func Test_VerifyAssertion_input(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	token := a.assertion(assertionOpts{})

	for name, in := range map[string]*AssertionInput{
		"nil":                 nil,
		"empty":               {Issuer: testAudience},
		"no issuer":           {Assertion: token},
		"not a JWT":           {Assertion: "a.b", Issuer: testAudience},
		"too large":           {Assertion: strings.Repeat("a", poppy.AssertionMaxBytes+1), Issuer: testAudience},
		"another client_id":   {Assertion: token, Issuer: testAudience, ClientID: testClientID2},
		"altered signature":   {Assertion: token[:len(token)-4] + "AAAA", Issuer: testAudience},
		"another issuer":      {Assertion: token, Issuer: testAudience + "x"},
		"trailing slash diff": {Assertion: token, Issuer: testAudience + "/"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := v.VerifyAssertion(context.Background(), in)
			assertInvalidClient(t, err)
		})
	}

	if _, err := v.VerifyAssertion(context.Background(), &AssertionInput{Assertion: a.assertion(assertionOpts{}), Issuer: testAudience, ClientID: testClientID}); err != nil {
		t.Errorf("The matching client_id was refused. err: %v", err)
	}
}

func Test_VerifyAssertion_jti(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})
	token := a.assertion(assertionOpts{})

	if _, err := verifyAssertion(v, token); err != nil {
		t.Fatalf("could not verify. err: %v", err)
	}
	_, err := verifyAssertion(v, token)
	assertInvalidClient(t, err)

	for key, ttl := range a.cache.used {
		if ttl != time.Minute+poppy.ClockSkew {
			t.Errorf("Wrong ttl of %s. got: %v", key, ttl)
		}
	}

	// at the end of the skew the record lives a second
	b := newTestAgent(t)
	last := b.assertion(assertionOpts{claims: func(c jwt.MapClaims) {
		c["iat"] = b.clock().Add(-time.Minute).Unix()
		c["exp"] = b.clock().Add(-poppy.ClockSkew+time.Millisecond*500).Unix() + 1
	}})
	if _, err := verifyAssertion(b.verifier(Options{}), last); err != nil {
		t.Fatalf("could not verify. err: %v", err)
	}
	for _, ttl := range b.cache.used {
		if ttl < time.Second {
			t.Errorf("Wrong ttl. got: %v", ttl)
		}
	}
}

// A failure that says nothing about the client is not invalid_client.
func Test_VerifyAssertion_temporary(t *testing.T) {
	assertNotClient := func(t *testing.T, err error) {
		t.Helper()
		var oe *poppy.OAuthError
		if err == nil || errors.As(err, &oe) {
			t.Errorf("Wrong error. got: %v", err)
		}
	}

	t.Run("jti store", func(t *testing.T) {
		a := newTestAgent(t)
		a.cache.useErr = errors.New("redis is away")
		_, err := verifyAssertion(a.verifier(Options{}), a.assertion(assertionOpts{}))
		assertNotClient(t, err)
	})
	t.Run("busy", func(t *testing.T) {
		a := newTestAgent(t)
		v := a.verifier(Options{HostSlots: 1, SlotWait: 10 * time.Millisecond})
		release, err := v.(*verifier).limit.acquire(context.Background(), "example.com", false)
		if err != nil {
			t.Fatalf("could not take the slot. err: %v", err)
		}
		defer release()
		_, err = verifyAssertion(v, a.assertion(assertionOpts{}))
		if !errors.Is(err, poppy.ErrBusy) {
			t.Errorf("Wrong error. expect: ErrBusy, got: %v", err)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		a := newTestAgent(t)
		release := make(chan struct{})
		defer close(release)
		a.setMeta(func(http.ResponseWriter, *http.Request) { <-release })
		ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		_, err := a.verifier(Options{}).VerifyAssertion(ctx, &AssertionInput{Assertion: a.assertion(assertionOpts{}), Issuer: testAudience})
		assertNotClient(t, err)
	})
	t.Run("agent can not be fetched", func(t *testing.T) {
		a := newTestAgent(t)
		a.setMeta(http.NotFound)
		_, err := verifyAssertion(a.verifier(Options{}), a.assertion(assertionOpts{}))
		assertInvalidClient(t, err)
	})
}

// A cached key set that verifies the signature is used without a fetch, also without kid and when no
// refresh slot is free; a set that does not is fetched again after the refresh interval.
func Test_VerifyAssertion_cache(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{SlotWait: 10 * time.Millisecond, RefreshSlots: 1})
	noKID := func(jti string) string {
		return a.assertion(assertionOpts{method: jwt.SigningMethodES256, key: a.dlgEC, kid: "-", claims: func(c jwt.MapClaims) { c["jti"] = jti }})
	}
	if _, err := verifyAssertion(v, noKID("1")); err != nil {
		t.Fatalf("could not verify. err: %v", err)
	}
	a.advance(2 * refreshInterval)
	release, err := v.(*verifier).limit.acquire(context.Background(), "other.example.com", true)
	if err != nil {
		t.Fatalf("could not take the slot. err: %v", err)
	}
	defer release()
	hits := a.totalHits()
	if _, err := verifyAssertion(v, noKID("2")); err != nil {
		t.Errorf("could not verify with the cached keys. err: %v", err)
	}
	if a.totalHits() != hits {
		t.Errorf("The keys were fetched again.")
	}
}

// An assertion that expires while the agent is looked up is refused and its jti is not recorded.
func Test_VerifyAssertion_expiresDuringLookup(t *testing.T) {
	a := newTestAgent(t)
	a.setMeta(func(w http.ResponseWriter, _ *http.Request) {
		a.advance(2 * time.Minute)
		a.writeJSON(w, map[string]any{"client_id": testClientID, "jwks_uri": testJWKSURI})
	})

	_, err := verifyAssertion(a.verifier(Options{}), a.assertion(assertionOpts{}))
	assertInvalidClient(t, err)
	if len(a.cache.used) != 0 {
		t.Errorf("The jti of an expired assertion was recorded.")
	}
}

// A blocked client is refused before anything is fetched.
func Test_VerifyAssertion_blockedNotFetched(t *testing.T) {
	a := newTestAgent(t)
	_, err := a.verifier(Options{}).VerifyAssertion(context.Background(), &AssertionInput{
		Assertion: a.assertion(assertionOpts{}), Issuer: testAudience, Blocked: []string{testClientID},
	})
	assertInvalidClient(t, err)
	if a.totalHits() != 0 {
		t.Errorf("A blocked client was looked up.")
	}
}
