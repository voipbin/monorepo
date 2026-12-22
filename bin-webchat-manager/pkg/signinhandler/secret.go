package signinhandler

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"math/big"
	"regexp"
	"strings"
)

const (
	secretBytes = 32

	// the letters of a user code: no vowels, so no words, and nothing easy to confuse
	userCodeAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeLength   = 8

	maxClientIDLength    = 512
	maxRedirectURILength = 2048
)

var (
	regPrintable     = regexp.MustCompile(`^[\x20-\x7E]+$`)
	regCodeChallenge = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
	regCodeVerifier  = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
)

func newSecret() (string, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}

	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newSeed returns the seed of the successor of a refresh token.
func newSeed() ([]byte, error) {
	b := make([]byte, secretBytes)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}

	return b, nil
}

// successorToken returns the refresh token that replaces the used one: HMAC-SHA256 of the used
// token under its seed. The stored seed is of no use without the token, and the token is of no use
// without the seed.
func successorToken(seed []byte, used string) string {
	mac := hmac.New(sha256.New, seed)
	mac.Write([]byte(used))

	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// hash is what is stored of a code or token.
func hash(secret string) []byte {
	res := sha256.Sum256([]byte(secret))

	return res[:]
}

// newUserCode returns a user code without the separator.
func newUserCode() (string, error) {
	res := make([]byte, userCodeLength)
	for i := range res {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(userCodeAlphabet))))
		if err != nil {
			return "", err
		}
		res[i] = userCodeAlphabet[n.Int64()]
	}

	return string(res), nil
}

// formatUserCode returns the code as it is shown: XXXX-XXXX.
func formatUserCode(code string) string {
	return code[:userCodeLength/2] + "-" + code[userCodeLength/2:]
}

// normalizeUserCode ignores case, hyphens and spaces of a typed user code.
func normalizeUserCode(code string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
}

func isClientID(v string) bool {
	return len(v) <= maxClientIDLength && regPrintable.MatchString(v)
}

func isRedirectURI(v string) bool {
	return len(v) <= maxRedirectURILength && regPrintable.MatchString(v)
}

// verifyPKCE checks the verifier against an S256 challenge.
func verifyPKCE(verifier string, challenge string) bool {
	if !regCodeVerifier.MatchString(verifier) {
		return false
	}
	got := base64.RawURLEncoding.EncodeToString(hash(verifier))

	return subtle.ConstantTimeCompare([]byte(got), []byte(challenge)) == 1
}
