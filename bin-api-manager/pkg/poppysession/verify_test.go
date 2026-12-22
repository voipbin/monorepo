package poppysession

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"monorepo/bin-api-manager/models/poppy"

	"github.com/golang-jwt/jwt/v5"
)

// assertInvalid checks that the error is the invalid_session answer.
func assertInvalid(t *testing.T, err error) *poppy.Error {
	t.Helper()

	var pe *poppy.Error
	if !errors.As(err, &pe) {
		t.Fatalf("Wrong match. expect: *poppy.Error, got: %v", err)
	}
	if pe.Code != poppy.CodeInvalidSession || pe.Status != 400 {
		t.Fatalf("Wrong match. expect: invalid_session 400, got: %s %d", pe.Code, pe.Status)
	}

	return pe
}

func Test_Verify_accepted(t *testing.T) {
	tests := []struct {
		name string
		opts func(a *testAgent) buildOpts
		in   func(in *VerifyInput)
	}{
		{
			name: "ES256 delegation",
			opts: func(*testAgent) buildOpts { return buildOpts{} },
		},
		{
			name: "PS384 delegation",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{dlgMethod: jwt.SigningMethodPS384, dlgKey: a.dlgRSA, dlgKID: "dlg-rsa"}
			},
		},
		{
			name: "iat at the lower edge of the window",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{sessClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(-poppy.IATPast).Unix() }}
			},
		},
		{
			name: "iat at the upper edge of the window",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{sessClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(poppy.IATFuture).Unix() }}
			},
		},
		{
			name: "delegation of exactly 24 hours",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["exp"] = a.clock().Add(poppy.DelegationMax).Unix() }}
			},
		},
		{
			name: "htu in another notation of the same URL",
			opts: func(*testAgent) buildOpts {
				return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = "HTTPS://API.EXAMPLE.NET:443/poppies/acme/conversations" }}
			},
		},
		{
			name: "agent_id is returned",
			opts: func(*testAgent) buildOpts {
				return buildOpts{sessClaims: func(c jwt.MapClaims) { c["agent_id"] = "agent-7" }}
			},
		},
		{
			name: "access token with the matching ath",
			opts: func(*testAgent) buildOpts {
				sum := sha256.Sum256([]byte("access-token-1"))
				ath := base64.RawURLEncoding.EncodeToString(sum[:])
				return buildOpts{sessClaims: func(c jwt.MapClaims) { c["ath"] = ath }}
			},
			in: func(in *VerifyInput) { in.AccessToken = "access-token-1" },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			v := a.verifier(Options{})

			in := a.input(a.build(tt.opts(a)))
			if tt.in != nil {
				tt.in(in)
			}

			res, err := v.Verify(context.Background(), in)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			expectAgent := ""
			if strings.Contains(tt.name, "agent_id") {
				expectAgent = "agent-7"
			}
			// the expiry is the exp of the delegation, which is in the future and at most 24 hours away
			if life := res.DelegationExpiry.Sub(a.clock()); life <= 0 || life > poppy.DelegationMax {
				t.Errorf("Wrong delegation expiry. got: %v", res.DelegationExpiry)
			}
			if strings.Contains(tt.name, "24 hours") && !res.DelegationExpiry.Equal(a.clock().Add(poppy.DelegationMax).Truncate(time.Second)) {
				t.Errorf("Wrong delegation expiry. expect: %v, got: %v", a.clock().Add(poppy.DelegationMax), res.DelegationExpiry)
			}
			res.DelegationExpiry = time.Time{}

			expect := &Claims{ClientID: testClientID, UserID: "user-1", SessionID: "sid-1", AgentID: expectAgent}
			if !reflect.DeepEqual(res, expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", expect, res)
			}
		})
	}
}

// Test_Verify_refusedBeforeLookup covers every check that needs nothing from the agent:
// each must be refused as invalid_session without any request to the agent.
func Test_Verify_refusedBeforeLookup(t *testing.T) {
	longValue := strings.Repeat("a", 257)

	tests := []struct {
		name string
		opts func(a *testAgent) buildOpts
		in   func(a *testAgent, in *VerifyInput)
	}{
		{"session alg PS384", func(a *testAgent) buildOpts {
			return buildOpts{sessMethod: jwt.SigningMethodPS384, sessKey: a.dlgRSA}
		}, nil},
		{"session alg none", func(*testAgent) buildOpts {
			return buildOpts{sessMethod: jwt.SigningMethodNone, sessKey: jwt.UnsafeAllowNoneSignatureType}
		}, nil},
		{"session alg HS256", func(*testAgent) buildOpts {
			return buildOpts{sessMethod: jwt.SigningMethodHS256, sessKey: []byte("secret")}
		}, nil},
		{"session without delegation", func(*testAgent) buildOpts { return buildOpts{omitDelegation: true} }, nil},
		{"session typ", func(*testAgent) buildOpts {
			return buildOpts{sessHeader: func(h map[string]any) { h["typ"] = "JWT" }}
		}, nil},
		{"session header member jku", func(*testAgent) buildOpts {
			return buildOpts{sessHeader: func(h map[string]any) { h["jku"] = "https://example.com/keys" }}
		}, nil},
		{"session header member crit", func(*testAgent) buildOpts {
			return buildOpts{sessHeader: func(h map[string]any) { h["crit"] = []string{"x"} }}
		}, nil},
		{"session header member jwk", func(*testAgent) buildOpts {
			return buildOpts{sessHeader: func(h map[string]any) { h["jwk"] = map[string]any{"kty": "EC"} }}
		}, nil},
		{"session without kid", func(*testAgent) buildOpts {
			return buildOpts{sessHeader: func(h map[string]any) { delete(h, "kid") }}
		}, nil},
		{"session kid is not the thumbprint", func(*testAgent) buildOpts { return buildOpts{sessKID: "other"} }, nil},
		{"delegation alg RS256", func(a *testAgent) buildOpts {
			return buildOpts{dlgMethod: jwt.SigningMethodRS256, dlgKey: a.dlgRSA, dlgKID: "dlg-rsa"}
		}, nil},
		{"delegation alg HS256", func(*testAgent) buildOpts {
			return buildOpts{dlgMethod: jwt.SigningMethodHS256, dlgKey: []byte("secret"), dlgKID: "dlg-ec"}
		}, nil},
		{"delegation alg none", func(*testAgent) buildOpts {
			return buildOpts{dlgMethod: jwt.SigningMethodNone, dlgKey: jwt.UnsafeAllowNoneSignatureType, dlgKID: "dlg-ec"}
		}, nil},
		{"delegation typ", func(*testAgent) buildOpts {
			return buildOpts{dlgHeader: func(h map[string]any) { h["typ"] = poppy.TypeSession }}
		}, nil},
		{"delegation header member x5u", func(*testAgent) buildOpts {
			return buildOpts{dlgHeader: func(h map[string]any) { h["x5u"] = "https://example.com/x" }}
		}, nil},
		{"delegation without kid", func(*testAgent) buildOpts {
			return buildOpts{dlgHeader: func(h map[string]any) { delete(h, "kid") }}
		}, nil},
		{"delegation iss differs", func(*testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["iss"] = "https://other.example.com/agent.json" }}
		}, nil},
		{"delegation expired", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["exp"] = a.clock().Add(-time.Second).Unix() }}
		}, nil},
		{"delegation longer than 24 hours", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["exp"] = a.clock().Add(poppy.DelegationMax + time.Second).Unix() }}
		}, nil},
		{"delegation expired in the past", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				c["iat"] = a.clock().Add(-2 * time.Hour).Unix()
				c["exp"] = a.clock().Add(-time.Hour).Unix()
			}}
		}, nil},
		{"delegation exp before iat but after now", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				c["iat"] = a.clock().Add(20 * time.Second).Unix()
				c["exp"] = a.clock().Add(10 * time.Second).Unix()
			}}
		}, nil},
		{"delegation exp not after iat", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(30*time.Minute).Unix() - 1800; c["exp"] = c["iat"] }}
		}, nil},
		{"delegation iat far in the future", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				c["iat"] = a.clock().Add(10 * 365 * 24 * time.Hour).Unix()
				c["exp"] = a.clock().Add(10*365*24*time.Hour + time.Hour).Unix()
			}}
		}, nil},
		{"delegation iat 31 seconds ahead", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(31 * time.Second).Unix() }}
		}, nil},
		{"delegation without iat", func(*testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { delete(c, "iat") }}
		}, nil},
		{"delegation without exp", func(*testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { delete(c, "exp") }}
		}, nil},
		{"delegated key of another type with the same curve member", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["kty"] = "OKP"
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegated key with a private member", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["d"] = "AAAA"
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegated key on another curve", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["crv"] = "P-384"
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegated key with a short x", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["x"] = "AQAB"
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegated key off the curve", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["y"] = coord([]byte{1})
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegated key not canonical base64url", func(a *testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) {
				jwk := ecJWK("", &a.sess.PublicKey)
				jwk["x"] = jwk["x"].(string) + "="
				c["cnf"] = map[string]any{"jwk": jwk}
			}}
		}, nil},
		{"delegation without cnf", func(*testAgent) buildOpts {
			return buildOpts{dlgClaims: func(c jwt.MapClaims) { delete(c, "cnf") }}
		}, nil},
		{"aud differs in one character", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["aud"] = testAudience + "x" }}
		}, nil},
		{"aud with a trailing slash", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["aud"] = testAudience + "/" }}
		}, nil},
		{"aud in other case", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["aud"] = strings.ToUpper(testAudience) }}
		}, nil},
		{"aud as an array", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["aud"] = []string{testAudience} }}
		}, nil},
		{"aud missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "aud") }}
		}, nil},
		{"htm differs", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htm"] = "GET" }}
		}, nil},
		{"htu path differs", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "/x/messages" }}
		}, nil},
		{"htu with a trailing slash", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "/" }}
		}, nil},
		{"htu host differs", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = "https://api.example.org/poppies/acme/conversations" }}
		}, nil},
		{"htu scheme differs", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = "http://api.example.net/poppies/acme/conversations" }}
		}, nil},
		{"htu with a query", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "?wait=5" }}
		}, nil},
		{"htu with an empty query", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "?" }}
		}, nil},
		{"htu with an empty fragment", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "#" }}
		}, nil},
		{"htu with a fragment", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["htu"] = testHTU + "#x" }}
		}, nil},
		{"htu missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "htu") }}
		}, nil},
		{"iat 61 seconds in the past", func(a *testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(-61 * time.Second).Unix() }}
		}, nil},
		{"iat 31 seconds in the future", func(a *testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["iat"] = a.clock().Add(31 * time.Second).Unix() }}
		}, nil},
		{"iat missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "iat") }}
		}, nil},
		{"iat is a string", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["iat"] = "1790000000" }}
		}, nil},
		{"sid missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "sid") }}
		}, nil},
		{"sid outside the alphabet", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["sid"] = "a/b" }}
		}, nil},
		{"sub missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "sub") }}
		}, nil},
		{"sub too long", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["sub"] = longValue }}
		}, nil},
		{"jti missing", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { delete(c, "jti") }}
		}, nil},
		{"jti too long", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["jti"] = longValue }}
		}, nil},
		{"agent_id over 256", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["agent_id"] = longValue }}
		}, nil},
		{"agent_id is a number", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["agent_id"] = 7 }}
		}, nil},
		{"ath without an access token", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["ath"] = "abc" }}
		}, nil},
		{"access token without ath", func(*testAgent) buildOpts { return buildOpts{} },
			func(_ *testAgent, in *VerifyInput) { in.AccessToken = "access-token-1" }},
		{"access token with another ath", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["ath"] = "AAAA" }}
		}, func(_ *testAgent, in *VerifyInput) { in.AccessToken = "access-token-1" }},
		{"iss is not a client id", func(*testAgent) buildOpts {
			return buildOpts{clientID: "http://example.com/agent.json"}
		}, nil},
		{"iss with a port other than 443", func(*testAgent) buildOpts {
			return buildOpts{clientID: "https://example.com:8443/agent.json"}
		}, nil},
		{"token over 16 KiB", func(*testAgent) buildOpts {
			return buildOpts{sessClaims: func(c jwt.MapClaims) { c["pad"] = strings.Repeat("a", poppy.SessionHeaderMax) }}
		}, nil},
		{"token with two parts", func(*testAgent) buildOpts { return buildOpts{} },
			func(_ *testAgent, in *VerifyInput) { in.Token = "a.b" }},
		{"empty token", func(*testAgent) buildOpts { return buildOpts{} },
			func(_ *testAgent, in *VerifyInput) { in.Token = "" }},
		{"precheck refuses", func(*testAgent) buildOpts { return buildOpts{} },
			func(_ *testAgent, in *VerifyInput) {
				in.Precheck = func(string, string) error { return poppy.NewErrorf(poppy.CodeInvalidSession, "refused") }
			}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			v := a.verifier(Options{})

			in := a.input(a.build(tt.opts(a)))
			if tt.in != nil {
				tt.in(a, in)
			}

			_, err := v.Verify(context.Background(), in)
			assertInvalid(t, err)

			if hits := a.totalHits(); hits != 0 {
				t.Errorf("Wrong match. expect: no request to the agent, got: %d", hits)
			}
		})
	}
}

func Test_Verify_precheck(t *testing.T) {
	a := newTestAgent(t)
	v := a.verifier(Options{})

	var gotClient, gotUser string
	in := a.input(a.build(buildOpts{}))
	in.Precheck = func(clientID, userID string) error {
		gotClient, gotUser = clientID, userID
		return nil
	}
	if _, err := v.Verify(context.Background(), in); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if gotClient != testClientID || gotUser != "user-1" {
		t.Errorf("Wrong match. expect: %s user-1, got: %s %s", testClientID, gotClient, gotUser)
	}

	internal := errors.New("internal")
	in = a.input(a.build(buildOpts{}))
	in.Precheck = func(string, string) error { return internal }
	if _, err := v.Verify(context.Background(), in); !errors.Is(err, internal) {
		t.Errorf("Wrong match. expect: the error of the precheck, got: %v", err)
	}
}

// Test_Verify_refusedAfterLookup covers the checks that need the key set or the signatures.
func Test_Verify_refusedAfterLookup(t *testing.T) {
	tests := []struct {
		name string
		keys func(a *testAgent) []any
		opts func(a *testAgent) buildOpts
		edit func(token string) string
	}{
		{name: "unknown delegation kid", opts: func(*testAgent) buildOpts { return buildOpts{dlgKID: "nobody"} }},
		{name: "delegation signed by another key", opts: func(*testAgent) buildOpts { return buildOpts{dlgKey: newECKey(t)} }},
		{name: "session signed by another key", opts: func(*testAgent) buildOpts { return buildOpts{sessKey: newECKey(t)} }},
		{
			name: "delegation PS384 against an EC key",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{dlgMethod: jwt.SigningMethodPS384, dlgKey: a.dlgRSA, dlgKID: "dlg-ec"}
			},
		},
		{
			name: "delegation ES256 against an RSA key",
			opts: func(a *testAgent) buildOpts {
				return buildOpts{dlgMethod: jwt.SigningMethodES256, dlgKey: a.dlgEC, dlgKID: "dlg-rsa"}
			},
		},
		{
			name: "key used for encryption",
			keys: func(a *testAgent) []any {
				k := ecJWK("dlg-ec", &a.dlgEC.PublicKey)
				k["use"] = "enc"
				return []any{k}
			},
			opts: func(*testAgent) buildOpts { return buildOpts{} },
		},
		{
			name: "key for another algorithm",
			keys: func(a *testAgent) []any {
				k := ecJWK("dlg-ec", &a.dlgEC.PublicKey)
				k["alg"] = "PS384"
				return []any{k}
			},
			opts: func(*testAgent) buildOpts { return buildOpts{} },
		},
		{
			name: "session signature that is not canonical base64url",
			opts: func(*testAgent) buildOpts { return buildOpts{} },
			edit: func(token string) string {
				// the last character of a 64 byte signature carries 4 bits that are not data
				const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
				last := strings.IndexByte(alphabet, token[len(token)-1])
				return token[:len(token)-1] + string(alphabet[last^1])
			},
		},
		{
			name: "tampered session signature",
			opts: func(*testAgent) buildOpts { return buildOpts{} },
			edit: func(token string) string {
				last := token[len(token)-1]
				repl := byte('A')
				if last == 'A' {
					repl = 'B'
				}
				return token[:len(token)-1] + string(repl)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newTestAgent(t)
			if tt.keys != nil {
				keys := tt.keys(a)
				a.setJWKS(func(w http.ResponseWriter, _ *http.Request) { a.writeJSON(w, map[string]any{"keys": keys}) })
			}
			v := a.verifier(Options{})

			token := a.build(tt.opts(a))
			if tt.edit != nil {
				token = tt.edit(token)
			}

			_, err := v.Verify(context.Background(), a.input(token))
			assertInvalid(t, err)

			if hits := a.hitCount("/jwks.json"); hits != 1 {
				t.Errorf("Wrong match. expect: the key set was read once, got: %d", hits)
			}
		})
	}
}

func Test_normalizeURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string

		expectRes string
		expectOK  bool
	}{
		{"plain", "https://api.example.net/poppies/acme/conversations", "https://api.example.net/poppies/acme/conversations", true},
		{"upper case scheme and host", "HTTPS://API.Example.NET/poppies/acme", "https://api.example.net/poppies/acme", true},
		{"default port", "https://api.example.net:443/x", "https://api.example.net/x", true},
		{"other port", "https://api.example.net:8443/x", "https://api.example.net:8443/x", true},
		{"http default port", "http://api.example.net:80/x", "http://api.example.net/x", true},
		{"path case is kept", "https://api.example.net/Poppies", "https://api.example.net/Poppies", true},
		{"ipv6 host", "https://[2001:db8::1]:443/x", "https://[2001:db8::1]/x", true},
		{"no path", "https://api.example.net", "https://api.example.net", true},
		{"query", "https://api.example.net/x?a=1", "", false},
		{"fragment", "https://api.example.net/x#a", "", false},
		{"user info", "https://u:p@api.example.net/x", "", false},
		{"relative", "/poppies/acme", "", false},
		{"other scheme", "ftp://api.example.net/x", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := normalizeURL(tt.raw)
			if (err == nil) != tt.expectOK {
				t.Fatalf("Wrong match. expect ok: %v, got: %v", tt.expectOK, err)
			}
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRes, res)
			}
		})
	}
}

func Test_numericDate(t *testing.T) {
	tests := []struct {
		name string
		raw  any

		expectOK bool
	}{
		{"integer", float64(1790000000), true},
		{"fraction", 1790000000.5, true},
		{"zero", float64(0), false},
		{"negative", float64(-1), false},
		{"huge", float64(1e12), false},
		{"string", "1790000000", false},
		{"nil", nil, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := numericDate(tt.raw); ok != tt.expectOK {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectOK, ok)
			}
		})
	}
}
