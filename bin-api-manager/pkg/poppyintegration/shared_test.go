package poppyintegration

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
)

// Both services work on the same tables and Redis keys until the tables are copied. The tests here run them on one database and one Redis.

type sharedStorage struct {
	client requesthandler.RequestHandler

	webchat *storageService
	poppy   *storageService

	customerID uuid.UUID
	poppyID    uuid.UUID
}

// newSharedStorage starts both services on one database and creates the configuration with the old one.
func newSharedStorage(t *testing.T, webchatVerified func() bool) (*sharedStorage, func(query string) int) {
	t.Helper()

	db := newDatabase(t, webchatStorage.schemaDir)
	redisAddr := miniredis.RunT(t).Addr()
	s := &sharedStorage{
		client:     newRPCClient(),
		webchat:    webchatStorage.start(t, db, redisAddr, webchatVerified),
		poppy:      poppyStorage.start(t, db, redisAddr, func() bool { return true }),
		customerID: uuid.Must(uuid.NewV4()),
	}
	theBus.reset()
	theBus.serve(t, s.webchat, commonoutline.QueueNameWebchatRequest)
	theBus.serve(t, s.poppy, commonoutline.QueueNamePoppyRequest)

	// execute runs a statement and returns the count of affected rows
	execute := func(query string) int {
		res, err := db.ExecContext(context.Background(), query)
		if err != nil {
			t.Fatalf("could not execute %s. err: %v", query, err)
		}
		n, _ := res.RowsAffected()

		return int(n)
	}

	return s, execute
}

// createOldPoppy is createPoppy with the old service: the shared tests prove that the new service reads
// and continues what the old one wrote.
func createOldPoppy(t *testing.T, client requesthandler.RequestHandler, customerID uuid.UUID, sourceNumber string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	p, err := client.WebchatV1PoppyCreate(ctx, customerID, "Acme", "", "", []string{domain}, uuid.Nil, uuid.Nil)
	if err != nil {
		t.Fatalf("could not create the poppy. err: %v", err)
	}

	personal, enabled := true, true
	scopes := []wcpoppy.Scope{
		{Name: scopeRead, Description: "Read orders", Risk: wcpoppy.ScopeRiskLow, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesNone, PersonalData: &personal}},
		{Name: scopeCancel, Description: "Cancel orders", Risk: wcpoppy.ScopeRiskLow, ScopeHints: wcpoppy.ScopeHints{Changes: wcpoppy.ScopeChangesReversible, PersonalData: &personal}},
	}
	change := wcpoppy.SignInChange{Enabled: &enabled, SourceNumber: &sourceNumber, Scopes: &scopes}
	if _, err := client.WebchatV1PoppyUpdate(ctx, customerID, p.ID, "Acme", "", "", []string{domain}, uuid.Nil, uuid.Nil, nil, nil, change); err != nil {
		t.Fatalf("could not turn sign-in on. err: %v", err)
	}

	if _, err := client.WebchatV1PoppyDomainCheck(ctx, customerID, p.ID); err != nil {
		t.Fatalf("could not check the domain. err: %v", err)
	}

	return p.ID
}

// Test_shared_signingKey: the key the old service created signs in the new one.
func Test_shared_signingKey(t *testing.T) {
	ctx := context.Background()
	s, _ := newSharedStorage(t, func() bool { return true })
	s.poppyID = createOldPoppy(t, s.client, s.customerID, "+15555200003")

	keys, err := s.client.WebchatV1PoppyKeyList(ctx, s.poppyID)
	if err != nil || len(keys) != 1 {
		t.Fatalf("expected one key of the old service. keys: %d, err: %v", len(keys), err)
	}

	signed, err := s.client.PoppyV1PoppyTokenSign(ctx, s.poppyID, map[string]any{"sub": "user", "exp": time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatalf("the new service could not sign. err: %v", err)
	}
	if signed.KID != keys[0].KID {
		t.Errorf("Wrong key. expect: %s, got: %s", keys[0].KID, signed.KID)
	}

	var jwk struct {
		N string `json:"n"`
		E string `json:"e"`
	}
	if err := json.Unmarshal(keys[0].JWK, &jwk); err != nil {
		t.Fatalf("could not read the public key. err: %v", err)
	}
	decode := func(v string) []byte {
		res, errDecode := base64.RawURLEncoding.DecodeString(v)
		if errDecode != nil {
			t.Fatalf("could not decode. err: %v", errDecode)
		}
		return res
	}
	public := &rsa.PublicKey{N: new(big.Int).SetBytes(decode(jwk.N)), E: int(new(big.Int).SetBytes(decode(jwk.E)).Int64())}

	parts := strings.Split(signed.Token, ".")
	if len(parts) != 3 {
		t.Fatalf("not a token")
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(public, crypto.SHA256, digest[:], decode(parts[2])); err != nil {
		t.Errorf("the public key of the old service does not verify the token. err: %v", err)
	}
}

// Test_shared_documents: the domain check compares the published documents with the generated ones, so
// both services have to generate the same bytes.
func Test_shared_documents(t *testing.T) {
	ctx := context.Background()
	s, _ := newSharedStorage(t, func() bool { return true })

	for name, signIn := range map[string]bool{"without sign-in": false, "with sign-in": true} {
		t.Run(name, func(t *testing.T) {
			var id uuid.UUID
			if signIn {
				id = createOldPoppy(t, s.client, s.customerID, "+15555200004")
			} else {
				p, err := s.client.WebchatV1PoppyCreate(ctx, s.customerID, "Plain", "Plain Inc", "Helps", []string{domain}, uuid.Nil, uuid.Nil)
				if err != nil {
					t.Fatalf("could not create. err: %v", err)
				}
				id = p.ID
			}

			old, err := s.client.WebchatV1PoppyPublicDocuments(ctx, id, domain)
			if err != nil {
				t.Fatalf("could not generate with the old service. err: %v", err)
			}
			moved, err := s.client.PoppyV1PoppyPublicDocuments(ctx, id, domain)
			if err != nil {
				t.Fatalf("could not generate with the new service. err: %v", err)
			}
			if old.PoppyJSON != moved.PoppyJSON || old.OAuthProtectedResource != moved.OAuthProtectedResource {
				t.Errorf("Wrong match.\nold: %s%s\nnew: %s%s", old.PoppyJSON, old.OAuthProtectedResource, moved.PoppyJSON, moved.OAuthProtectedResource)
			}
		})
	}
}

// Test_shared_domainCheck: both run the periodic check on the same row. The old one reads it first and
// finishes last with another result: its write is dropped, because the row changed in between.
func Test_shared_domainCheck(t *testing.T) {
	ctx := context.Background()

	var s *sharedStorage
	race := false
	s, execute := newSharedStorage(t, func() bool {
		if !race {
			return true
		}
		s.poppy.domainCheckRun(ctx) // the other service runs while this check is under way
		return false
	})
	s.poppyID = createOldPoppy(t, s.client, s.customerID, "+15555200005")
	if n := execute("UPDATE webchat_poppies SET tm_domain_check = '2020-01-01 00:00:00.000000'"); n != 1 {
		t.Fatalf("could not make the configuration due. rows: %d", n)
	}

	race = true
	s.webchat.domainCheckRun(ctx)

	res, err := s.client.PoppyV1PoppyGetFresh(ctx, s.customerID, s.poppyID)
	if err != nil {
		t.Fatalf("could not get. err: %v", err)
	}
	if res.DomainStatus != "verified" || res.TMDomainCheck == nil || res.TMDomainCheck.Year() == 2020 {
		t.Errorf("Wrong state. expect: the result of the new service, got: %s %v", res.DomainStatus, res.TMDomainCheck)
	}
}

// Test_shared_cleanup: both remove the ended sign-in items of the same tables.
func Test_shared_cleanup(t *testing.T) {
	ctx := context.Background()
	s, execute := newSharedStorage(t, func() bool { return true })
	s.poppyID = createOldPoppy(t, s.client, s.customerID, "+15555200006")

	create := func() {
		if _, err := s.client.WebchatV1PoppyDeviceCodeCreate(ctx, s.poppyID, "https://localhost/agent.json", []string{scopeRead}); err != nil {
			t.Fatalf("could not create a device code. err: %v", err)
		}
	}
	// end makes the newest device code one that ended long ago
	end := func() {
		if n := execute("UPDATE webchat_poppy_device_codes SET tm_expire = '2020-01-01 00:00:00.000000' " +
			"WHERE rowid = (SELECT max(rowid) FROM webchat_poppy_device_codes)"); n != 1 {
			t.Fatalf("could not end a device code. rows: %d", n)
		}
	}
	count := func() int { return execute("UPDATE webchat_poppy_device_codes SET status = status") }

	create() // stays alive

	// each service removes an ended item by itself
	for name, cleanup := range map[string]func(context.Context){"poppy": s.poppy.cleanupRun, "webchat": s.webchat.cleanupRun} {
		create()
		end()
		cleanup(ctx)
		if n := count(); n != 1 {
			t.Errorf("Wrong count of device codes after %s. expect: the live one, got: %d", name, n)
		}
	}

	// a second pass of the other service finds nothing
	s.poppy.cleanupRun(ctx)
	s.webchat.cleanupRun(ctx)
	if n := count(); n != 1 {
		t.Errorf("Wrong count of device codes. expect: 1, got: %d", n)
	}
}

var regComposeEnv = regexp.MustCompile(`(?m)^\s*- ([A-Z_]+)=(.*)$`)

// Test_shared_composeEnvironment: the two stacks have to run with the same Poppy settings, or one service
// writes a failed domain check or can not read the keys of the other.
func Test_shared_composeEnvironment(t *testing.T) {

	read := func(service string) map[string]string {
		raw, err := os.ReadFile(filepath.Join("..", "..", "..", service, "komodo", "docker-compose.yml"))
		if err != nil {
			t.Fatalf("could not read the compose file. err: %v", err)
		}
		res := map[string]string{}
		for _, m := range regComposeEnv.FindAllStringSubmatch(string(raw), -1) {
			res[m[1]] = m[2]
		}
		return res
	}
	old, moved := read("bin-webchat-manager"), read("bin-poppy-manager")

	for _, name := range []string{"DATABASE_DSN", "RABBITMQ_ADDRESS", "REDIS_ADDRESS", "REDIS_DATABASE", "POPPY_PUBLIC_BASE_URL", "POPPY_ENCRYPTION_KEYS"} {
		if old[name] == "" || old[name] != moved[name] {
			t.Errorf("Wrong match. setting: %s, expect: %q, got: %q", name, old[name], moved[name])
		}
	}
	// the fallback of the public address: both use the default
	if old["API_PUBLIC_BASE_URL"] != moved["API_PUBLIC_BASE_URL"] {
		t.Errorf("Wrong match. setting: API_PUBLIC_BASE_URL, expect: %q, got: %q", old["API_PUBLIC_BASE_URL"], moved["API_PUBLIC_BASE_URL"])
	}
}

// Test_shared_testSchema: the tests of both services run on the same definition of the tables.
func Test_shared_testSchema(t *testing.T) {

	for _, name := range []string{"poppies.sql", "poppy_sign_in.sql"} {
		old, errOld := os.ReadFile(filepath.Join(webchatStorage.schemaDir, name))
		moved, errMoved := os.ReadFile(filepath.Join(poppyStorage.schemaDir, name))
		if errOld != nil || errMoved != nil {
			t.Fatalf("could not read. err: %v %v", errOld, errMoved)
		}
		if string(old) != string(moved) {
			t.Errorf("the copies of %s differ", name)
		}
	}
}
