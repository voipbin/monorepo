package poppysession

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"math/big"

	"monorepo/bin-api-manager/models/poppy"
)

const (
	ecCoordinateSize = 32
	rsaBitsMin       = 2048
	rsaBitsMax       = 4096
	rsaExponentMax   = 1<<31 - 1
)

// privateMembers are the members of a JWK that only a private key has.
var privateMembers = []string{"d", "p", "q", "dp", "dq", "qi", "oth", "k"}

// b64 decodes a canonical base64url value without padding.
var b64 = base64.RawURLEncoding.Strict()

// jwkMap is the raw form of a JWK.
type jwkMap map[string]any

func (m jwkMap) str(name string) (string, bool) {
	v, ok := m[name].(string)
	return v, ok
}

func (m jwkMap) hasPrivate() bool {
	for _, name := range privateMembers {
		if _, ok := m[name]; ok {
			return true
		}
	}

	return false
}

// ecPoint decodes and validates the coordinates of an EC P-256 key.
func ecPoint(x, y string) (*ecdsa.PublicKey, error) {
	xb, err := b64.DecodeString(x)
	if err != nil || len(xb) != ecCoordinateSize {
		return nil, fmt.Errorf("x is not a 32 byte base64url value")
	}
	yb, err := b64.DecodeString(y)
	if err != nil || len(yb) != ecCoordinateSize {
		return nil, fmt.Errorf("y is not a 32 byte base64url value")
	}

	point := make([]byte, 0, 1+2*ecCoordinateSize)
	point = append(point, 0x04)
	point = append(point, xb...)
	point = append(point, yb...)

	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), point)
	if err != nil {
		return nil, fmt.Errorf("the point is not on the curve")
	}

	return key, nil
}

// parseDelegatedKey validates the cnf.jwk member of a delegation: a public EC P-256 key.
// It returns the key and its RFC 7638 thumbprint.
func parseDelegatedKey(raw any) (*ecdsa.PublicKey, string, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("cnf.jwk is not an object")
	}
	jwk := jwkMap(m)
	if jwk.hasPrivate() {
		return nil, "", fmt.Errorf("cnf.jwk has private members")
	}

	kty, _ := jwk.str("kty")
	crv, _ := jwk.str("crv")
	x, _ := jwk.str("x")
	y, _ := jwk.str("y")
	if kty != "EC" || crv != "P-256" {
		return nil, "", fmt.Errorf("cnf.jwk is not an EC P-256 key")
	}

	key, err := ecPoint(x, y)
	if err != nil {
		return nil, "", fmt.Errorf("cnf.jwk: %w", err)
	}

	return key, thumbprintEC(x, y), nil
}

// thumbprintEC returns the RFC 7638 thumbprint of an EC P-256 key: the base64url SHA-256 of the
// members crv, kty, x and y in this order.
func thumbprintEC(x, y string) string {
	sum := sha256.Sum256([]byte(`{"crv":"P-256","kty":"EC","x":"` + x + `","y":"` + y + `"}`))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// agentKey validates a JWK of a key set. It returns false for a key that is skipped:
// a key with private members, an unknown type, a `use` other than sig, a missing kid, an
// EC curve other than P-256, or an RSA key outside 2048 to 4096 bits.
func agentKey(m map[string]any) (poppy.AgentKey, bool) {
	jwk := jwkMap(m)
	if jwk.hasPrivate() {
		return poppy.AgentKey{}, false
	}

	kid, _ := jwk.str("kid")
	kty, _ := jwk.str("kty")
	if kid == "" || len(kid) > poppy.IDMaxLength {
		return poppy.AgentKey{}, false
	}

	res := poppy.AgentKey{KID: kid, Kty: kty}
	if use, ok := m["use"]; ok {
		u, isString := use.(string)
		if !isString || u != "sig" {
			return poppy.AgentKey{}, false
		}
		res.Use = u
	}
	if alg, ok := m["alg"]; ok {
		a, isString := alg.(string)
		if !isString {
			return poppy.AgentKey{}, false
		}
		res.Alg = a
	}

	switch kty {
	case "EC":
		crv, _ := jwk.str("crv")
		x, _ := jwk.str("x")
		y, _ := jwk.str("y")
		if crv != "P-256" {
			return poppy.AgentKey{}, false
		}
		if _, err := ecPoint(x, y); err != nil {
			return poppy.AgentKey{}, false
		}
		res.Crv, res.X, res.Y = crv, x, y
	case "RSA":
		n, _ := jwk.str("n")
		e, _ := jwk.str("e")
		if _, err := rsaKey(n, e); err != nil {
			return poppy.AgentKey{}, false
		}
		res.N, res.E = n, e
	default:
		return poppy.AgentKey{}, false
	}

	return res, true
}

func rsaKey(n, e string) (*rsa.PublicKey, error) {
	nb, err := b64.DecodeString(n)
	if err != nil || len(nb) == 0 {
		return nil, fmt.Errorf("n is not a base64url value")
	}
	eb, err := b64.DecodeString(e)
	if err != nil || len(eb) == 0 || len(eb) > 4 {
		return nil, fmt.Errorf("e is not a base64url value")
	}

	mod := new(big.Int).SetBytes(nb)
	if bits := mod.BitLen(); bits < rsaBitsMin || bits > rsaBitsMax {
		return nil, fmt.Errorf("the modulus size is not allowed")
	}

	exp := new(big.Int).SetBytes(eb)
	if !exp.IsInt64() || exp.Int64() < 3 || exp.Int64() > rsaExponentMax || exp.Bit(0) == 0 {
		return nil, fmt.Errorf("the exponent is not allowed")
	}

	return &rsa.PublicKey{N: mod, E: int(exp.Int64())}, nil
}

// publicKey returns the key of the key set entry as a Go public key.
func publicKey(k poppy.AgentKey) (any, error) {
	switch k.Kty {
	case "EC":
		return ecPoint(k.X, k.Y)
	case "RSA":
		return rsaKey(k.N, k.E)
	}

	return nil, fmt.Errorf("unknown key type")
}
