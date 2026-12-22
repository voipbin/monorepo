package signinhandler

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"github.com/smotes/purse"
	gomock "go.uber.org/mock/gomock"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/secretcrypto"

	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/cachehandler"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/domaincheckhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
	"monorepo/bin-webchat-manager/pkg/poppyhandler"
)

const (
	testBaseURL  = "https://api.example.net"
	testClient   = "https://agent.example.org/client.json"
	testRedirect = "https://agent.example.org/callback"
	testPhone    = "+15550100200"
	testNumber   = "+15550100100"
	testVerifier = "0123456789012345678901234567890123456789abc"
)

var testDB *sql.DB

func TestMain(m *testing.M) {
	db, err := sql.Open("sqlite3", `file::memory:?cache=shared`)
	if err != nil {
		panic(err)
	}
	db.SetMaxOpenConns(1)

	ps, err := purse.New(filepath.Join("../../scripts/database_scripts_test"))
	if err != nil {
		panic(err)
	}
	for _, file := range ps.Files() {
		contents, _ := ps.Get(file)
		if _, err := db.Exec(contents); err != nil {
			panic(err)
		}
	}
	testDB = db

	os.Exit(m.Run())
}

func testKeys(t *testing.T, version int, fill byte) *secretcrypto.Crypto {
	t.Helper()
	res, err := secretcrypto.New(fmt.Sprintf("%d:%s", version, base64.StdEncoding.EncodeToString([]byte(strings.Repeat(string(rune(fill)), 32)))))
	if err != nil {
		t.Fatalf("could not make the crypto. err: %v", err)
	}

	return res
}

type fixture struct {
	db      dbhandler.DBHandler
	keys    keyhandler.KeyHandler
	poppies poppyhandler.PoppyHandler
	signin  SigninHandler
	poppy   *poppy.Poppy
}

var testSlug int

// newFixture creates a configuration with one scope pair and sign-in on.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	mc := gomock.NewController(t)
	cache := cachehandler.NewMockCacheHandler(mc)
	cache.EXPECT().PoppySet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	cache.EXPECT().PoppyGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("miss")).AnyTimes()

	db := dbhandler.NewHandler(testDB, cache)
	keys := keyhandler.NewKeyHandler(db, testKeys(t, 1, 'a'))
	f := &fixture{
		db:      db,
		keys:    keys,
		poppies: poppyhandler.NewPoppyHandler(db, domaincheckhandler.NewMockDomainCheckHandler(mc), keys, testBaseURL),
		signin:  NewSigninHandler(db, keys, testBaseURL),
	}

	testSlug++
	p, err := f.poppies.Create(context.Background(), uuid.Must(uuid.NewV4()), "Acme", fmt.Sprintf("signin-%d", testSlug), "", "", nil, uuid.Nil, uuid.Nil)
	if err != nil {
		t.Fatalf("could not create the poppy. err: %v", err)
	}
	f.poppy = p

	personal := true
	enabled, number := true, testNumber
	scopes := []poppy.Scope{
		{Name: "orders.read", Description: "Read orders", Risk: poppy.ScopeRiskLow, ScopeHints: poppy.ScopeHints{Changes: poppy.ScopeChangesNone, PersonalData: &personal}},
		{Name: "orders.cancel", Description: "Cancel orders", Risk: poppy.ScopeRiskLow, ScopeHints: poppy.ScopeHints{Changes: poppy.ScopeChangesReversible, PersonalData: &personal}},
	}
	f.update(t, poppy.SignInChange{Enabled: &enabled, SourceNumber: &number, Scopes: &scopes})

	return f
}

func (f *fixture) updateErr(change poppy.SignInChange) (*poppy.Poppy, error) {
	return f.poppies.Update(context.Background(), f.poppy.CustomerID, f.poppy.ID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, nil, nil, change)
}

func (f *fixture) update(t *testing.T, change poppy.SignInChange) *poppy.Poppy {
	t.Helper()
	res, err := f.updateErr(change)
	if err != nil {
		t.Fatalf("could not update. err: %v", err)
	}
	f.poppy = res

	return res
}

func challenge() string {
	sum := sha256.Sum256([]byte(testVerifier))

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (f *fixture) code(t *testing.T) *signin.IssuedCode {
	t.Helper()
	res, err := f.signin.AuthorizationCodeCreate(context.Background(), f.poppy.ID, testClient, testPhone, []string{"orders.read", "orders.cancel"}, testRedirect, challenge())
	if err != nil {
		t.Fatalf("could not create the code. err: %v", err)
	}

	return res
}

func (f *fixture) redeem(code string) (*signin.TokenGrant, error) {
	return f.signin.AuthorizationCodeRedeem(context.Background(), f.poppy.ID, code, testClient, testRedirect, testVerifier)
}

func (f *fixture) rotate(token string, scopes ...string) (*signin.TokenGrant, error) {
	return f.signin.RefreshTokenRotate(context.Background(), f.poppy.ID, token, testClient, scopes)
}

func (f *fixture) token(t *testing.T) *signin.TokenGrant {
	t.Helper()
	res, err := f.redeem(f.code(t).Code)
	if err != nil {
		t.Fatalf("could not redeem. err: %v", err)
	}

	return res
}

func checkReason(t *testing.T, err error, reason string) {
	t.Helper()
	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) || ve.Reason != reason {
		t.Errorf("Wrong error. expect: %s, got: %v", reason, err)
	}
}

func expire(t *testing.T, table string, column string, id []byte) {
	t.Helper()
	if _, err := testDB.Exec("update "+table+" set tm_expire = ? where "+column+" = ?", time.Now().UTC().Add(-time.Minute), id); err != nil {
		t.Fatalf("could not expire. err: %v", err)
	}
}

func Test_settings(t *testing.T) {
	f := newFixture(t)
	p := f.poppy
	if !p.SignInEnabled || p.SignInSourceNumber != testNumber || len(p.SignInScopes) != 2 || p.SignInDailySendLimit != 300 {
		t.Fatalf("Wrong settings. got: %+v", p)
	}

	// a write without the sign-in fields, as the current admin screen sends, keeps them
	res := f.update(t, poppy.SignInChange{})
	if !res.SignInEnabled || res.SignInSourceNumber != testNumber || len(res.SignInScopes) != 2 {
		t.Errorf("The settings were lost. got: %+v", res)
	}

	empty, zero, large, limit := "", 0, 1001, 10
	bad := "12345"
	_, err := f.updateErr(poppy.SignInChange{SourceNumber: &empty})
	checkReason(t, err, "POPPY_SIGN_IN_SOURCE_REQUIRED")
	_, err = f.updateErr(poppy.SignInChange{SourceNumber: &bad})
	checkReason(t, err, "POPPY_SIGN_IN_SOURCE_INVALID")
	for _, v := range []*int{&zero, &large} {
		_, err = f.updateErr(poppy.SignInChange{DailySendLimit: v})
		checkReason(t, err, "POPPY_SIGN_IN_DAILY_SEND_LIMIT_INVALID")
	}
	personal := false
	high := []poppy.Scope{{Name: "pay", Description: "Pay", Risk: poppy.ScopeRiskHigh, ScopeHints: poppy.ScopeHints{Changes: poppy.ScopeChangesIrreversible, PersonalData: &personal}}}
	_, err = f.updateErr(poppy.SignInChange{Scopes: &high})
	checkReason(t, err, "POPPY_SIGN_IN_SCOPES_INVALID")

	// switching off and clearing works
	off := false
	cleared := []poppy.Scope{}
	res = f.update(t, poppy.SignInChange{Enabled: &off, SourceNumber: &empty, Scopes: &cleared, DailySendLimit: &limit})
	if res.SignInEnabled || res.SignInSourceNumber != "" || len(res.SignInScopes) != 0 || res.SignInDailySendLimit != 10 {
		t.Errorf("Wrong settings. got: %+v", res)
	}
	on := true
	_, err = f.updateErr(poppy.SignInChange{Enabled: &on})
	checkReason(t, err, "POPPY_SIGN_IN_SOURCE_REQUIRED")
}

func Test_settings_noEncryptionKey(t *testing.T) {
	f := newFixture(t)
	mc := gomock.NewController(t)
	none, _ := secretcrypto.New("")
	f.poppies = poppyhandler.NewPoppyHandler(f.db, domaincheckhandler.NewMockDomainCheckHandler(mc), keyhandler.NewKeyHandler(f.db, none), testBaseURL)

	// switching off needs no key, switching on does
	off, on := false, true
	f.update(t, poppy.SignInChange{Enabled: &off})
	_, err := f.updateErr(poppy.SignInChange{Enabled: &on})
	checkReason(t, err, "POPPY_SIGN_IN_NOT_CONFIGURED")
}

func Test_keys(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	keys, err := f.signin.PublicKeys(ctx, f.poppy.ID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("Wrong keys. got: %v, err: %v", keys, err)
	}
	stored, _ := f.db.PoppyKeyList(ctx, f.poppy.ID)
	if strings.Contains(string(stored[0].PrivateKeyCiphertext), "rsaEncryption") || stored[0].EncryptionKeyVersion != 1 {
		t.Errorf("Wrong stored key.")
	}

	signed, err := f.signin.Sign(ctx, f.poppy.ID, map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix()), "iss": "other"})
	if err != nil {
		t.Fatalf("could not sign. err: %v", err)
	}

	// the signature verifies with the published key and the issuer is the one of the configuration
	var jwk struct{ N, E, Kid string }
	if err := json.Unmarshal(keys[0].JWK, &jwk); err != nil || jwk.Kid != signed.KID {
		t.Fatalf("Wrong jwk. err: %v", err)
	}
	n, _ := base64.RawURLEncoding.DecodeString(jwk.N)
	e, _ := base64.RawURLEncoding.DecodeString(jwk.E)
	pub := &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	parts := strings.Split(signed.Token, ".")
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig); err != nil {
		t.Errorf("Wrong signature. err: %v", err)
	}
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if !strings.Contains(string(payload), testBaseURL+"/poppies/"+f.poppy.Slug) {
		t.Errorf("Wrong issuer. got: %s", payload)
	}

	for _, claims := range []map[string]any{nil, {"exp": float64(time.Now().Add(-time.Second).Unix())}, {"exp": float64(time.Now().Add(25 * time.Hour).Unix())}} {
		_, err := f.signin.Sign(ctx, f.poppy.ID, claims)
		checkReason(t, err, "POPPY_INVALID_REQUEST")
	}

	// an encryption key that is gone: a new signing key is made at the next switch on
	other := keyhandler.NewKeyHandler(f.db, testKeys(t, 2, 'b'))
	if _, err := other.Signer(ctx, f.poppy.ID); !errors.Is(err, keyhandler.ErrNotUsable) {
		t.Errorf("Wrong error. got: %v", err)
	}
	if err := other.Ensure(ctx, f.poppy.ID); err != nil {
		t.Fatalf("could not ensure. err: %v", err)
	}
	if res, _ := other.PublicKeys(ctx, f.poppy.ID); len(res) != 2 {
		t.Errorf("Wrong count. got: %d", len(res))
	}
}

func Test_authorizationCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	code := f.code(t)

	// a request that does not prove the client changes nothing
	_, err := f.signin.AuthorizationCodeRedeem(ctx, f.poppy.ID, code.Code, "other", testRedirect, testVerifier)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.signin.AuthorizationCodeRedeem(ctx, f.poppy.ID, code.Code, testClient, "https://other.example.org", testVerifier)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.signin.AuthorizationCodeRedeem(ctx, f.poppy.ID, code.Code, testClient, testRedirect, strings.Repeat("x", 43))
	checkReason(t, err, "POPPY_INVALID_GRANT")

	res, err := f.redeem(code.Code)
	if err != nil {
		t.Fatalf("could not redeem. err: %v", err)
	}
	if res.Grant.PhoneNumber != testPhone || len(res.Grant.Scopes) != 2 || res.RefreshTokenExpiresIn != 30*24*3600 || time.Until(*res.Grant.TMExpire) < 89*24*time.Hour {
		t.Errorf("Wrong result. got: %+v %+v", res, res.Grant)
	}
	if got, err := f.signin.GrantGet(ctx, f.poppy.ID, res.Grant.ID); err != nil || len(got.Scopes) != 2 {
		t.Errorf("Wrong grant. got: %v, err: %v", got, err)
	}
	_, err = f.signin.GrantGet(ctx, uuid.Must(uuid.NewV4()), res.Grant.ID)
	checkReason(t, err, "POPPY_GRANT_NOT_FOUND")

	// a second redemption revokes the grant
	_, err = f.redeem(code.Code)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.rotate(res.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.signin.GrantGet(ctx, f.poppy.ID, res.Grant.ID)
	checkReason(t, err, "POPPY_GRANT_NOT_FOUND")

	expired := f.code(t)
	expire(t, "webchat_poppy_authorization_codes", "grant_id", expired.GrantID.Bytes())
	_, err = f.redeem(expired.Code)
	checkReason(t, err, "POPPY_INVALID_GRANT")
}

func Test_refreshRotation(t *testing.T) {
	f := newFixture(t)
	first := f.token(t)

	_, err := f.rotate(first.RefreshToken, "unknown")
	checkReason(t, err, "POPPY_INVALID_SCOPE")

	second, err := f.rotate(first.RefreshToken, "orders.read")
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}
	if second.RefreshToken == first.RefreshToken || len(second.Grant.Scopes) != 1 {
		t.Errorf("Wrong result. got: %+v", second.Grant)
	}
	// the narrowing is not stored
	third, err := f.rotate(second.RefreshToken)
	if err != nil || len(third.Grant.Scopes) != 2 {
		t.Fatalf("Wrong result. got: %v, err: %v", third, err)
	}

	// re-use of a rotated token revokes the grant
	_, err = f.rotate(first.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.rotate(third.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")
}

func Test_stateChanges(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	token := f.token(t)
	code := f.code(t)

	// sign-in off: no new sign-in, refresh keeps working
	off := false
	f.update(t, poppy.SignInChange{Enabled: &off})
	_, err := f.redeem(code.Code)
	checkReason(t, err, "POPPY_SIGN_IN_DISABLED")
	token, err = f.rotate(token.RefreshToken)
	if err != nil {
		t.Fatalf("could not rotate. err: %v", err)
	}

	// without a usable key nothing is consumed
	none, _ := secretcrypto.New("")
	noKey := NewSigninHandler(f.db, keyhandler.NewKeyHandler(f.db, none), testBaseURL)
	_, err = noKey.RefreshTokenRotate(ctx, f.poppy.ID, token.RefreshToken, testClient, nil)
	checkReason(t, err, "POPPY_SIGN_IN_NOT_CONFIGURED")
	noIssuer := NewSigninHandler(f.db, f.keys, "")
	_, err = noIssuer.RefreshTokenRotate(ctx, f.poppy.ID, token.RefreshToken, testClient, nil)
	checkReason(t, err, "POPPY_SIGN_IN_NOT_CONFIGURED")

	// a removed scope is not effective; none left refuses
	none2 := []poppy.Scope{}
	f.update(t, poppy.SignInChange{Scopes: &none2})
	_, err = f.rotate(token.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_SCOPE")

	// blocked client, then revocation still works
	blocked := []string{testClient}
	if _, err := f.poppies.Update(ctx, f.poppy.CustomerID, f.poppy.ID, "Acme", "", "", nil, uuid.Nil, uuid.Nil, nil, &blocked, poppy.SignInChange{}); err != nil {
		t.Fatalf("could not block. err: %v", err)
	}
	_, err = f.rotate(token.RefreshToken)
	checkReason(t, err, "POPPY_UNAUTHORIZED_CLIENT")

	checkReason(t, f.signin.RefreshTokenRevoke(ctx, f.poppy.ID, token.RefreshToken, "other"), "POPPY_INVALID_GRANT")
	if err := f.signin.RefreshTokenRevoke(ctx, f.poppy.ID, "unknown", testClient); err != nil {
		t.Errorf("Wrong error. got: %v", err)
	}
	if _, err := f.poppies.Delete(ctx, f.poppy.CustomerID, f.poppy.ID); err != nil {
		t.Fatalf("could not delete. err: %v", err)
	}
	_, err = f.rotate(token.RefreshToken)
	checkReason(t, err, "POPPY_NOT_FOUND")
	if err := f.signin.RefreshTokenRevoke(ctx, f.poppy.ID, token.RefreshToken, testClient); err != nil {
		t.Errorf("Wrong error. got: %v", err)
	}
	g, err := f.db.SigninGrantGet(ctx, token.Grant.ID)
	if err != nil || g.TMRevoke == nil {
		t.Errorf("The grant is not revoked. got: %v, err: %v", g, err)
	}
}

func Test_deviceCode(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	_, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"unknown"})
	checkReason(t, err, "POPPY_INVALID_SCOPE")

	d, err := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	if err != nil {
		t.Fatalf("could not create. err: %v", err)
	}
	if len(d.UserCode) != 9 || d.Interval != 5 || d.ExpiresIn != 600 {
		t.Errorf("Wrong result. got: %+v", d)
	}

	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient)
	checkReason(t, err, "POPPY_AUTHORIZATION_PENDING")
	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient)
	checkReason(t, err, "POPPY_SLOW_DOWN")

	typed := strings.ToLower(strings.ReplaceAll(d.UserCode, "-", " "))
	req, err := f.signin.DeviceCodeLookup(ctx, f.poppy.ID, typed)
	if err != nil || req.ClientID != testClient || req.Status != signin.DeviceCodeStatusPending {
		t.Fatalf("Wrong lookup. got: %v, err: %v", req, err)
	}

	// more than was asked can not be approved
	_, err = f.signin.DeviceCodeApprove(ctx, f.poppy.ID, typed, testPhone, []string{"orders.read", "orders.cancel"})
	checkReason(t, err, "POPPY_INVALID_SCOPE")
	if _, err := f.signin.DeviceCodeApprove(ctx, f.poppy.ID, typed, testPhone, []string{"orders.read"}); err != nil {
		t.Fatalf("could not approve. err: %v", err)
	}
	_, err = f.signin.DeviceCodeDeny(ctx, f.poppy.ID, typed)
	checkReason(t, err, "POPPY_USER_CODE_NOT_FOUND")

	nextPoll := func() {
		if _, err := testDB.Exec("update webchat_poppy_device_codes set tm_last_poll = null"); err != nil {
			t.Fatalf("could not reset. err: %v", err)
		}
	}
	nextPoll()
	res, err := f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient)
	if err != nil {
		t.Fatalf("could not poll. err: %v", err)
	}
	if len(res.Grant.Scopes) != 1 || res.RefreshToken == "" {
		t.Errorf("Wrong result. got: %+v", res.Grant)
	}

	// a second poll of a consumed code revokes the grant
	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, d.DeviceCode, testClient)
	checkReason(t, err, "POPPY_INVALID_GRANT")
	_, err = f.rotate(res.RefreshToken)
	checkReason(t, err, "POPPY_INVALID_GRANT")

	// denied, and expired while pending
	denied, _ := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	if _, err := f.signin.DeviceCodeDeny(ctx, f.poppy.ID, denied.UserCode); err != nil {
		t.Fatalf("could not deny. err: %v", err)
	}
	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, denied.DeviceCode, testClient)
	checkReason(t, err, "POPPY_ACCESS_DENIED")

	old, _ := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	expire(t, "webchat_poppy_device_codes", "device_code_hash", hash(old.DeviceCode))
	_, err = f.signin.DeviceCodePoll(ctx, f.poppy.ID, old.DeviceCode, testClient)
	checkReason(t, err, "POPPY_EXPIRED_TOKEN")
	_, err = f.signin.DeviceCodeLookup(ctx, f.poppy.ID, old.UserCode)
	checkReason(t, err, "POPPY_USER_CODE_NOT_FOUND")
}

func Test_cleanup(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	live := f.token(t)
	dead := f.token(t)
	if err := f.signin.RefreshTokenRevoke(ctx, f.poppy.ID, dead.RefreshToken, testClient); err != nil {
		t.Fatalf("could not revoke. err: %v", err)
	}
	pending, _ := f.signin.DeviceCodeCreate(ctx, f.poppy.ID, testClient, []string{"orders.read"})
	expire(t, "webchat_poppy_device_codes", "device_code_hash", hash(pending.DeviceCode))

	// nothing is old enough yet
	f.signin.CleanupRun(ctx)
	if _, err := f.db.SigninGrantGet(ctx, dead.Grant.ID); err != nil {
		t.Errorf("Removed too early. err: %v", err)
	}

	if err := f.db.SigninCleanup(ctx, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatalf("could not clean up. err: %v", err)
	}
	if _, err := f.db.SigninGrantGet(ctx, dead.Grant.ID); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("The ended grant stays. err: %v", err)
	}
	if _, err := f.db.SigninRefreshTokenGet(ctx, hash(dead.RefreshToken)); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("The token of the ended grant stays. err: %v", err)
	}
	if _, err := f.db.SigninDeviceCodeGet(ctx, hash(pending.DeviceCode)); !errors.Is(err, dbhandler.ErrNotFound) {
		t.Errorf("The expired device code stays. err: %v", err)
	}
	if _, err := f.rotate(live.RefreshToken); err != nil {
		t.Errorf("The live grant was touched. err: %v", err)
	}
}

// The published poppy.json follows the sign-in settings; a configuration with sign-in off names no scope.
func Test_documentsFollowSignInSettings(t *testing.T) {
	f := newFixture(t)
	on, err := poppy.BuildPoppyJSON(f.poppy, "example.com", poppy.Issuer(testBaseURL, f.poppy.Slug))
	if err != nil {
		t.Fatalf("could not build. err: %v", err)
	}
	off := *f.poppy
	off.SignInEnabled = false
	res, err := poppy.BuildPoppyJSON(&off, "example.com", poppy.Issuer(testBaseURL, f.poppy.Slug))
	if err != nil {
		t.Fatalf("could not build. err: %v", err)
	}

	compact := func(b []byte) string { return strings.ReplaceAll(string(b), " ", "") }
	if !strings.Contains(compact(on), `"disabled":false`) || !strings.Contains(compact(on), `"scope_hints"`) {
		t.Errorf("Wrong document. got: %s", on)
	}
	if !strings.Contains(compact(res), `"disabled":true`) || strings.Contains(compact(res), `"scope`) {
		t.Errorf("Wrong document. got: %s", res)
	}
}
