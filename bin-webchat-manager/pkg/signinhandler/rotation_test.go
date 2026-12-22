package signinhandler

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/pkg/secretcrypto"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
)

// verifies reports whether the token verifies against one of the published keys.
func verifies(t *testing.T, token string, keys []*signin.PublicKey) bool {
	t.Helper()
	parts := strings.Split(token, ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("could not decode the signature. err: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))

	for _, k := range keys {
		var jwk struct{ N, E string }
		if err := json.Unmarshal(k.JWK, &jwk); err != nil {
			t.Fatalf("could not read the jwk. err: %v", err)
		}
		n, _ := base64.RawURLEncoding.DecodeString(jwk.N)
		e, _ := base64.RawURLEncoding.DecodeString(jwk.E)
		pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil {
			return true
		}
	}

	return false
}

func (f *fixture) sign(t *testing.T) *signin.SignedToken {
	t.Helper()
	res, err := f.signin.Sign(context.Background(), f.poppy.ID, map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())})
	if err != nil {
		t.Fatalf("could not sign. err: %v", err)
	}

	return res
}

func (f *fixture) publicKeys(t *testing.T) []*signin.PublicKey {
	t.Helper()
	res, err := f.keys.PublicKeys(context.Background(), f.poppy.ID)
	if err != nil {
		t.Fatalf("could not list the keys. err: %v", err)
	}

	return res
}

// setKeyAge moves the creation time of the key into the past.
func setKeyAge(t *testing.T, kid string, age time.Duration) {
	t.Helper()
	if _, err := testDB.Exec("update webchat_poppy_keys set tm_create = ? where kid = ?", time.Now().UTC().Add(-age), kid); err != nil {
		t.Fatalf("could not age the key. err: %v", err)
	}
}

func Test_signingKeyRotate(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	before := f.sign(t)

	rotated, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, false)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	after := f.sign(t)
	if after.KID != rotated.KID || after.KID == before.KID {
		t.Errorf("The new key does not sign. before: %s, rotated: %s, after: %s", before.KID, rotated.KID, after.KID)
	}
	keys := f.publicKeys(t)
	if len(keys) != 2 || !verifies(t, before.Token, keys) || !verifies(t, after.Token, keys) {
		t.Errorf("Both tokens must verify. keys: %d", len(keys))
	}

	// the earlier key was superseded just now: it stays, however old it is
	setKeyAge(t, before.KID, 30*24*time.Hour)
	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 2 {
		t.Errorf("A key superseded just now was removed. keys: %d", len(got))
	}

	// superseded longer ago than the retention
	setKeyAge(t, rotated.KID, signin.KeyRetention-time.Minute)
	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 2 {
		t.Errorf("Removed before the retention ended. keys: %d", len(got))
	}
	setKeyAge(t, rotated.KID, signin.KeyRetention+time.Minute)
	f.signin.CleanupRun(ctx)
	got := f.publicKeys(t)
	if len(got) != 1 || got[0].KID != rotated.KID {
		t.Errorf("Only the newest key must stay. keys: %v", got)
	}

	// the newest key is never removed
	setKeyAge(t, rotated.KID, 365*24*time.Hour)
	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 1 {
		t.Errorf("The newest key was removed. keys: %d", len(got))
	}
}

func Test_signingKeyRotate_revokePrevious(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	grant := f.token(t)
	before := f.sign(t)

	rotated, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, true)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	keys := f.publicKeys(t)
	if len(keys) != 1 || keys[0].KID != rotated.KID || verifies(t, before.Token, keys) {
		t.Errorf("The earlier key must be gone. keys: %v", keys)
	}
	if _, err := f.rotate(grant.RefreshToken); err != nil {
		t.Errorf("The refresh token must stay. err: %v", err)
	}
}

func Test_signingKeyRotate_refused(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	// another customer
	if _, err := f.poppies.SigningKeyRotate(ctx, uuid.Must(uuid.NewV4()), f.poppy.ID, true); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong error. got: %v", err)
	}

	// an inactive configuration can be rotated
	inactive := poppy.StatusInactive
	if _, err := f.poppies.Update(ctx, f.poppy.CustomerID, f.poppy.ID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, &inactive, nil, poppy.SignInChange{}); err != nil {
		t.Fatalf("could not update. err: %v", err)
	}
	for i := 1; i < signin.MaxKeys; i++ {
		if _, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, false); err != nil {
			t.Fatalf("could not rotate. i: %d, err: %v", i, err)
		}
	}
	_, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, false)
	checkReason(t, err, "POPPY_SIGNING_KEY_LIMIT")
	// dropping the earlier keys is still possible at the limit
	if _, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, true); err != nil {
		t.Errorf("could not rotate at the limit. err: %v", err)
	}
	if got := f.publicKeys(t); len(got) != 1 {
		t.Errorf("Wrong count. got: %d", len(got))
	}

	// no key at all
	if _, err := testDB.Exec("delete from webchat_poppy_keys where poppy_id = ?", f.poppy.ID.Bytes()); err != nil {
		t.Fatalf("could not delete. err: %v", err)
	}
	_, err = f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, true)
	checkReason(t, err, "POPPY_SIGNING_KEY_NOT_FOUND")

	// no encryption key
	none := keyhandler.NewKeyHandler(f.db, testNoKeys(t))
	if _, err := none.Rotate(ctx, f.poppy.ID, false); !errors.Is(err, keyhandler.ErrNotUsable) {
		t.Errorf("Wrong error. got: %v", err)
	}
	if _, err := none.Reencrypt(ctx); !errors.Is(err, keyhandler.ErrNotUsable) {
		t.Errorf("Wrong error. got: %v", err)
	}
}

func Test_grantsRevoke(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()

	// more than one batch of grants
	exchanged := f.token(t)
	code := f.code(t)
	untouched := other.token(t)
	for i := 0; i < 205; i++ {
		if _, err := testDB.Exec("insert into webchat_poppy_grants(id, customer_id, poppy_id, client_id, phone_number, scopes, tm_create, tm_expire) values (?,?,?,?,?,?,?,?)",
			uuid.Must(uuid.NewV4()).Bytes(), f.poppy.CustomerID.Bytes(), f.poppy.ID.Bytes(), testClient, testPhone, `[]`, time.Now().UTC(), time.Now().UTC().Add(time.Hour)); err != nil {
			t.Fatalf("could not insert. err: %v", err)
		}
	}
	pending, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	if err != nil {
		t.Fatalf("could not create the device code. err: %v", err)
	}

	if _, err := f.poppies.GrantsRevoke(ctx, other.poppy.CustomerID, f.poppy.ID); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("Wrong error. got: %v", err)
	}

	res, err := f.poppies.GrantsRevoke(ctx, f.poppy.CustomerID, f.poppy.ID)
	if err != nil {
		t.Fatalf("could not revoke. err: %v", err)
	}
	if res.Revoked != 207 {
		t.Errorf("Wrong count. expect: 207, got: %d", res.Revoked)
	}

	_, err = f.rotate(exchanged.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.redeem(code.Code)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.signin.GrantGet(ctx, f.poppy.ID, exchanged.Grant.ID)
	checkReason(t, err, "POPPY_GRANT_NOT_FOUND")

	// the other configuration and the request without a decision are not touched
	if _, err := other.rotate(untouched.RefreshToken); err != nil {
		t.Errorf("Another configuration was touched. err: %v", err)
	}
	if _, err := f.signin.DeviceCodeLookup(ctx, f.poppy.ID, pending.UserCode); err != nil {
		t.Errorf("The pending request was touched. err: %v", err)
	}

	// sign-in stays on: a user can sign in again
	if _, err := f.redeem(f.code(t).Code); err != nil {
		t.Errorf("could not sign in again. err: %v", err)
	}
}

func Test_cleanup_keysOfDeletedConfiguration(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()
	if _, err := f.poppies.Delete(ctx, f.poppy.CustomerID, f.poppy.ID); err != nil {
		t.Fatalf("could not delete. err: %v", err)
	}

	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 1 {
		t.Errorf("Removed too early. keys: %d", len(got))
	}

	if _, err := testDB.Exec("update webchat_poppies set tm_delete = ? where id = ?", time.Now().UTC().Add(-signin.CleanupRetention-time.Minute), f.poppy.ID.Bytes()); err != nil {
		t.Fatalf("could not age the deletion. err: %v", err)
	}
	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 0 {
		t.Errorf("The keys of the deleted configuration stay. keys: %d", len(got))
	}
	if got := other.publicKeys(t); len(got) != 1 {
		t.Errorf("Another configuration was touched. keys: %d", len(got))
	}
}

func Test_reencrypt(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if _, err := testDB.Exec("delete from webchat_poppy_keys"); err != nil {
		t.Fatalf("could not empty the keys. err: %v", err)
	}
	if err := f.keys.Ensure(ctx, f.poppy.ID); err != nil {
		t.Fatalf("could not create the key. err: %v", err)
	}
	before := f.sign(t)

	// the list holds the old and the new version
	both := keyhandler.NewKeyHandler(f.db, testKeyList(t, "1:a", "2:b"))
	res, err := both.Reencrypt(ctx)
	if err != nil || res.Moved != 1 || res.Failed != 0 || res.Versions[2] != 1 || res.Versions[1] != 0 {
		t.Fatalf("Wrong result. got: %+v, err: %v", res, err)
	}
	again, err := both.Reencrypt(ctx)
	if err != nil || again.Moved != 0 {
		t.Errorf("Wrong second result. got: %+v, err: %v", again, err)
	}

	// the new version alone reads the same key
	signer, err := keyhandler.NewKeyHandler(f.db, testKeys(t, 2, 'b')).Signer(ctx, f.poppy.ID)
	if err != nil || signer.KID != before.KID {
		t.Fatalf("The key can not be read. err: %v", err)
	}

	// a key of an unknown version is counted and left as it is
	failed, err := keyhandler.NewKeyHandler(f.db, testKeys(t, 3, 'c')).Reencrypt(ctx)
	if err != nil || failed.Moved != 0 || failed.Failed != 1 || failed.Versions[2] != 1 {
		t.Errorf("Wrong result. got: %+v, err: %v", failed, err)
	}
}

func testNoKeys(t *testing.T) *secretcrypto.Crypto {
	t.Helper()
	res, err := secretcrypto.New("")
	if err != nil {
		t.Fatalf("could not make the crypto. err: %v", err)
	}

	return res
}

// testKeyList makes a list of "<version>:<fill>" entries.
func testKeyList(t *testing.T, entries ...string) *secretcrypto.Crypto {
	t.Helper()
	list := make([]string, 0, len(entries))
	for _, e := range entries {
		version, fill, _ := strings.Cut(e, ":")
		list = append(list, version+":"+base64.StdEncoding.EncodeToString([]byte(strings.Repeat(fill, 32))))
	}
	res, err := secretcrypto.New(strings.Join(list, ","))
	if err != nil {
		t.Fatalf("could not make the crypto. err: %v", err)
	}

	return res
}

// The cleanup of one configuration never takes a newer key of another one into account.
func Test_cleanup_keysOfOtherConfigurations(t *testing.T) {
	f := newFixture(t)
	other := newFixture(t)
	ctx := context.Background()
	old := f.sign(t).KID
	rotated, err := f.poppies.SigningKeyRotate(ctx, f.poppy.CustomerID, f.poppy.ID, false)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	setKeyAge(t, old, 30*24*time.Hour)
	setKeyAge(t, rotated.KID, signin.KeyRetention+time.Minute)
	setKeyAge(t, other.sign(t).KID, 30*24*time.Hour)

	f.signin.CleanupRun(ctx)
	if got := f.publicKeys(t); len(got) != 1 || got[0].KID != rotated.KID {
		t.Errorf("Wrong keys. got: %v", got)
	}
	if got := other.publicKeys(t); len(got) != 1 {
		t.Errorf("The only key of another configuration was removed. keys: %d", len(got))
	}
}

func Test_grantsRevoke_selection(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Now().UTC()

	tests := []struct {
		name    string
		created time.Time
		expires time.Time

		expectRevoked bool
	}{
		{"live", now.Add(-time.Hour), now.Add(time.Hour), true},
		{"ended within the clock difference", now.Add(-time.Hour), now.Add(-30 * time.Second), true},
		{"expired", now.Add(-time.Hour), now.Add(-2 * time.Minute), false},
		{"created by a clock that is ahead", now.Add(30 * time.Second), now.Add(time.Hour), true},
		{"created after the call", now.Add(2 * time.Minute), now.Add(time.Hour), false},
	}
	ids := make([]uuid.UUID, len(tests))
	for i, tt := range tests {
		ids[i] = uuid.Must(uuid.NewV4())
		if _, err := testDB.Exec("insert into webchat_poppy_grants(id, customer_id, poppy_id, client_id, phone_number, scopes, tm_create, tm_expire) values (?,?,?,?,?,?,?,?)",
			ids[i].Bytes(), f.poppy.CustomerID.Bytes(), f.poppy.ID.Bytes(), testClient, testPhone, `[]`, tt.created, tt.expires); err != nil {
			t.Fatalf("could not insert. err: %v", err)
		}
	}

	res, err := f.poppies.GrantsRevoke(ctx, f.poppy.CustomerID, f.poppy.ID)
	if err != nil || res.Revoked != 3 {
		t.Fatalf("Wrong result. got: %v, err: %v", res, err)
	}
	for i, tt := range tests {
		g, err := f.db.SigninGrantGet(ctx, ids[i])
		if err != nil {
			t.Fatalf("could not get. err: %v", err)
		}
		if (g.TMRevoke != nil) != tt.expectRevoked {
			t.Errorf("Wrong state. name: %s, revoked: %v", tt.name, g.TMRevoke)
		}
	}
}

// A row that was moved in the meantime is not written again.
func Test_keyUpdateEncryption_conditional(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	keys, err := f.db.PoppyKeyList(ctx, f.poppy.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("Wrong keys. err: %v", err)
	}

	moved, err := f.db.PoppyKeyUpdateEncryption(ctx, keys[0].ID, 7, []byte("other"), 8)
	if err != nil || moved {
		t.Errorf("Wrong result. moved: %t, err: %v", moved, err)
	}
	f.sign(t)
}
