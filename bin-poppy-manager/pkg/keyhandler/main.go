// Package keyhandler creates, stores and uses the signing keys of the Poppy issuers.
//
// A key is RSA 2048 for RS256. The private key is encrypted with the platform secret package
// before it is stored and never leaves this service.
package keyhandler

//go:generate mockgen -package keyhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/pkg/envsecret"
	"monorepo/bin-common-handler/pkg/secretcrypto"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
)

const (
	keyBits = 2048

	// Algorithm is the signature algorithm of the issuer keys.
	Algorithm = "RS256"
)

// ErrNotUsable is returned when no signing key can be used: no encryption key is configured, the
// configuration has no signing key, or the newest one can not be decrypted.
var ErrNotUsable = errors.New("no usable signing key")

// errors of a rotation
var (
	// ErrNoKey is returned when the configuration has no signing key to rotate.
	ErrNoKey = errors.New("no signing key to rotate")
	// ErrKeyLimit is returned when the configuration holds the maximum number of keys.
	ErrKeyLimit = errors.New("the signing key limit is reached")
)

// EnvEncryptionKeys is the key list ("<version>:<base64 32 bytes>[,...]") the issuer signing keys
// are encrypted with.
const EnvEncryptionKeys = "POPPY_ENCRYPTION_KEYS"

// NewCryptoFromEnv reads the key list. Unset, empty or an unresolved deployment placeholder means
// not configured: the service starts and the operations that need a key are refused. A value that is
// not a valid key list is an error that never holds the value.
func NewCryptoFromEnv() (*secretcrypto.Crypto, error) {
	raw, _ := envsecret.Lookup(EnvEncryptionKeys)

	res, err := secretcrypto.New(raw)
	if err != nil {
		return nil, fmt.Errorf("could not read %s. err: %w", EnvEncryptionKeys, err)
	}
	logrus.WithField("configured", res.HasKey()).Info("Read the Poppy encryption keys.")

	return res, nil
}

// ReencryptResult is the result of moving the stored keys to the current encryption key.
type ReencryptResult struct {
	Moved    int         // keys moved by this call
	Failed   int         // keys that could not be moved
	Versions map[int]int // number of keys per encryption key version after the call
}

// Signer signs with the newest key of one configuration.
type Signer struct {
	KID string
	key *rsa.PrivateKey
}

// KeyHandler manages the signing keys.
type KeyHandler interface {
	// Ensure makes sure the configuration has a signing key that can be used, and creates one if
	// it has none or the newest one can not be decrypted.
	Ensure(ctx context.Context, poppyID uuid.UUID) error

	// Signer returns the signer of the newest key.
	Signer(ctx context.Context, poppyID uuid.UUID) (*Signer, error)

	// PublicKeys returns the public keys of the configuration, the newest first. It needs no
	// encryption key.
	PublicKeys(ctx context.Context, poppyID uuid.UUID) ([]*signin.PublicKey, error)

	// Rotate stores a new signing key, which signs from then on, and returns its kid. With
	// revokePrevious the keys that existed before are deleted at once.
	Rotate(ctx context.Context, poppyID uuid.UUID, revokePrevious bool) (string, error)

	// Check reports how many stored keys there are and how many of them can not be used with the
	// configured encryption keys. It changes nothing. ErrNotUsable when no encryption key is configured.
	Check(ctx context.Context) (checked int, failed int, err error)

	// Reencrypt encrypts the private keys stored under another encryption key version with the
	// current one.
	Reencrypt(ctx context.Context) (*ReencryptResult, error)
}

type keyHandler struct {
	utilHandler utilhandler.UtilHandler
	db          dbhandler.DBHandler
	crypto      *secretcrypto.Crypto
}

// NewKeyHandler returns a KeyHandler. A crypto without a key is valid: no key can then be created
// or used.
func NewKeyHandler(db dbhandler.DBHandler, c *secretcrypto.Crypto) KeyHandler {
	return &keyHandler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          db,
		crypto:      c,
	}
}

// Ensure makes sure the configuration has a usable signing key.
func (h *keyHandler) Ensure(ctx context.Context, poppyID uuid.UUID) error {
	if !h.crypto.HasKey() {
		return ErrNotUsable
	}

	_, err := h.Signer(ctx, poppyID)
	if !errors.Is(err, ErrNotUsable) {
		return err
	}

	_, err = h.create(ctx, poppyID)

	return err
}

// Signer returns the signer of the newest key.
func (h *keyHandler) Signer(ctx context.Context, poppyID uuid.UUID) (*Signer, error) {
	if !h.crypto.HasKey() {
		return nil, ErrNotUsable
	}

	keys, err := h.db.PoppyKeyList(ctx, poppyID)
	if err != nil {
		return nil, fmt.Errorf("could not list the signing keys. err: %w", err)
	}
	if len(keys) == 0 {
		return nil, ErrNotUsable
	}

	key, ok := h.privateKey(keys[0])
	if !ok {
		return nil, ErrNotUsable
	}

	return &Signer{KID: keys[0].KID, key: key}, nil
}

// privateKey decrypts and parses the private key. No error is returned, so that no key material can leave.
func (h *keyHandler) privateKey(k *signin.Key) (*rsa.PrivateKey, bool) {
	der, err := h.crypto.Decrypt(k.PrivateKeyCiphertext, k.EncryptionKeyVersion)
	if err != nil {
		return nil, false
	}
	parsed, err := x509.ParsePKCS8PrivateKey([]byte(der))
	if err != nil {
		return nil, false
	}
	res, ok := parsed.(*rsa.PrivateKey)

	return res, ok
}

// Check reports how many of the stored keys can not be used.
func (h *keyHandler) Check(ctx context.Context) (int, int, error) {
	if !h.crypto.HasKey() {
		return 0, 0, ErrNotUsable
	}

	keys, err := h.db.PoppyKeyListAll(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("could not list the signing keys. err: %w", err)
	}

	failed := 0
	for _, k := range keys {
		if _, ok := h.privateKey(k); !ok {
			logrus.Errorf("Could not use a signing key. kid: %s, version: %d", k.KID, k.EncryptionKeyVersion)
			failed++
		}
	}

	return len(keys), failed, nil
}

// PublicKeys returns the public keys of the configuration.
func (h *keyHandler) PublicKeys(ctx context.Context, poppyID uuid.UUID) ([]*signin.PublicKey, error) {
	keys, err := h.db.PoppyKeyList(ctx, poppyID)
	if err != nil {
		return nil, fmt.Errorf("could not list the signing keys. err: %w", err)
	}

	res := make([]*signin.PublicKey, 0, len(keys))
	for _, k := range keys {
		res = append(res, &signin.PublicKey{KID: k.KID, Alg: Algorithm, JWK: json.RawMessage(k.PublicJWK)})
	}

	return res, nil
}

// Rotate stores a new signing key.
func (h *keyHandler) Rotate(ctx context.Context, poppyID uuid.UUID, revokePrevious bool) (string, error) {
	if !h.crypto.HasKey() {
		return "", ErrNotUsable
	}

	keys, err := h.db.PoppyKeyList(ctx, poppyID)
	if err != nil {
		return "", fmt.Errorf("could not list the signing keys. err: %w", err)
	}
	if len(keys) == 0 {
		return "", ErrNoKey
	}
	if !revokePrevious && len(keys) >= signin.MaxKeys {
		return "", ErrKeyLimit
	}

	res, err := h.create(ctx, poppyID)
	if err != nil {
		return "", err
	}

	if revokePrevious {
		// only the keys read before the new one was stored: calls at the same time keep a key
		ids := make([]uuid.UUID, 0, len(keys))
		for _, k := range keys {
			ids = append(ids, k.ID)
		}
		if err := h.db.PoppyKeyDelete(ctx, ids); err != nil {
			return "", fmt.Errorf("could not delete the previous signing keys. err: %w", err)
		}
	}

	return res, nil
}

// Reencrypt moves the stored keys to the current encryption key.
func (h *keyHandler) Reencrypt(ctx context.Context) (*ReencryptResult, error) {
	if !h.crypto.HasKey() {
		return nil, ErrNotUsable
	}

	keys, err := h.db.PoppyKeyListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not list the signing keys. err: %w", err)
	}

	res := &ReencryptResult{Versions: map[int]int{}}
	current := h.crypto.CurrentVersion()
	for _, k := range keys {
		if k.EncryptionKeyVersion == current {
			continue
		}

		// the errors carry no key material
		der, err := h.crypto.Decrypt(k.PrivateKeyCiphertext, k.EncryptionKeyVersion)
		if err != nil {
			logrus.Errorf("Could not decrypt a signing key. kid: %s, version: %d, err: %v", k.KID, k.EncryptionKeyVersion, err)
			res.Failed++
			continue
		}
		ciphertext, version, err := h.crypto.Encrypt(der)
		if err != nil {
			return nil, fmt.Errorf("could not encrypt a signing key. err: %w", err)
		}
		moved, err := h.db.PoppyKeyUpdateEncryption(ctx, k.ID, k.EncryptionKeyVersion, ciphertext, version)
		if err != nil {
			return nil, fmt.Errorf("could not store a signing key. err: %w", err)
		}
		if moved {
			res.Moved++
		}
	}

	left, err := h.db.PoppyKeyListAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not list the signing keys. err: %w", err)
	}
	for _, k := range left {
		res.Versions[k.EncryptionKeyVersion]++
	}

	return res, nil
}

// create generates, encrypts and stores a new key and returns its kid.
func (h *keyHandler) create(ctx context.Context, poppyID uuid.UUID) (string, error) {
	key, err := rsa.GenerateKey(rand.Reader, keyBits)
	if err != nil {
		return "", fmt.Errorf("could not generate a signing key. err: %w", err)
	}

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return "", fmt.Errorf("could not encode the signing key. err: %w", err)
	}
	ciphertext, version, err := h.crypto.Encrypt(string(der))
	if err != nil {
		return "", fmt.Errorf("could not encrypt the signing key. err: %w", err)
	}

	n := base64.RawURLEncoding.EncodeToString(key.N.Bytes())
	e := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())

	// the kid is the RFC 7638 thumbprint: the required members in lexicographic order
	thumb := sha256.Sum256([]byte(`{"e":"` + e + `","kty":"RSA","n":"` + n + `"}`))
	kid := base64.RawURLEncoding.EncodeToString(thumb[:])

	jwk, err := json.Marshal(map[string]string{
		"kty": "RSA",
		"use": "sig",
		"alg": Algorithm,
		"kid": kid,
		"n":   n,
		"e":   e,
	})
	if err != nil {
		return "", fmt.Errorf("could not encode the public key. err: %w", err)
	}

	if err := h.db.PoppyKeyCreate(ctx, &signin.Key{
		ID:                   h.utilHandler.UUIDCreate(),
		PoppyID:              poppyID,
		KID:                  kid,
		PublicJWK:            string(jwk),
		PrivateKeyCiphertext: ciphertext,
		EncryptionKeyVersion: version,
	}); err != nil {
		return "", fmt.Errorf("could not store the signing key. err: %w", err)
	}

	return kid, nil
}

// Sign returns the RS256 signed JWT of the claims.
func (s *Signer) Sign(claims map[string]any) (string, error) {
	header, err := json.Marshal(map[string]string{"alg": Algorithm, "typ": "at+jwt", "kid": s.KID})
	if err != nil {
		return "", fmt.Errorf("could not encode the header. err: %w", err)
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", fmt.Errorf("could not encode the claims. err: %w", err)
	}

	input := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("could not sign. err: %w", err)
	}

	return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
