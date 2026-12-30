package linehandler

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// reasons of a rejected webhook. They are logged, so they hold no secret, signature or body.
var (
	errSecretEmpty       = errors.New("the channel secret is empty")
	errSignatureMissing  = errors.New("the signature is missing")
	errSignatureMismatch = errors.New("the signature does not match")
)

// verifySignature checks the X-Line-Signature of a webhook: the base64 encoded HMAC-SHA256 of the
// raw body, keyed with the channel secret. It is the same check as the one of the LINE SDK, which
// only offers it together with an http.Request.
func verifySignature(secret string, body []byte, signature string) error {
	if secret == "" {
		return errSecretEmpty
	}
	if signature == "" {
		return errSignatureMissing
	}

	decoded, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return errSignatureMismatch
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	if !hmac.Equal(decoded, mac.Sum(nil)) {
		return errSignatureMismatch
	}

	return nil
}
