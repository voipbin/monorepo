package poppyintegration

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/sockhandler"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmcachehandler "monorepo/bin-poppy-manager/pkg/cachehandler"
	pmdbhandler "monorepo/bin-poppy-manager/pkg/dbhandler"
	pmdomaincheckhandler "monorepo/bin-poppy-manager/pkg/domaincheckhandler"
	pmkeyhandler "monorepo/bin-poppy-manager/pkg/keyhandler"
	pmlistenhandler "monorepo/bin-poppy-manager/pkg/listenhandler"
	pmpoppyhandler "monorepo/bin-poppy-manager/pkg/poppyhandler"
	pmsigninhandler "monorepo/bin-poppy-manager/pkg/signinhandler"

	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wccachehandler "monorepo/bin-webchat-manager/pkg/cachehandler"
	wcdbhandler "monorepo/bin-webchat-manager/pkg/dbhandler"
	wcdomaincheckhandler "monorepo/bin-webchat-manager/pkg/domaincheckhandler"
	wckeyhandler "monorepo/bin-webchat-manager/pkg/keyhandler"
	wclistenhandler "monorepo/bin-webchat-manager/pkg/listenhandler"
	wcpoppyhandler "monorepo/bin-webchat-manager/pkg/poppyhandler"
	wcsigninhandler "monorepo/bin-webchat-manager/pkg/signinhandler"
)

// storageService is one running Poppy storage: its listen handler and its periodic jobs.
type storageService struct {
	listen         func(sock sockhandler.SockHandler, queue string) error
	domainCheckRun func(ctx context.Context)
	cleanupRun     func(ctx context.Context)
}

// storageBackend builds the storage of one of the two services. verified is the answer of the domain check.
type storageBackend struct {
	name      string
	schemaDir string
	start     func(t *testing.T, db *sql.DB, redisAddr string, verified func() bool) *storageService
}

var (
	webchatStorage = storageBackend{
		name:      "webchat-manager",
		schemaDir: "../../../bin-webchat-manager/scripts/database_scripts_test",
		start:     startWebchatStorage,
	}
	poppyStorage = storageBackend{
		name:      "poppy-manager",
		schemaDir: "../../../bin-poppy-manager/scripts/database_scripts_test",
		start:     startPoppyStorage,
	}

	current storageBackend // the storage the scenarios run against
)

// onlyOnce skips the second run of a test that builds both storages itself.
func onlyOnce(t *testing.T) {
	t.Helper()

	if current.name != webchatStorage.name {
		t.Skip("runs both storages itself")
	}
}

// TestMain runs the tests of the package once per storage.
func TestMain(m *testing.M) {
	code := 0
	for _, backend := range []storageBackend{webchatStorage, poppyStorage} {
		current = backend
		fmt.Printf("=== storage: %s\n", backend.name)
		if res := m.Run(); res != 0 {
			code = res
		}
	}

	os.Exit(code)
}

func startWebchatStorage(t *testing.T, db *sql.DB, redisAddr string, verified func() bool) *storageService {
	t.Helper()

	cache := wccachehandler.NewHandler(redisAddr, "", 0)
	if err := cache.Connect(); err != nil {
		t.Fatalf("could not connect the webchat cache. err: %v", err)
	}
	dbHandler := wcdbhandler.NewHandler(db, cache)
	keys := wckeyhandler.NewKeyHandler(dbHandler, newEncryption(t))

	check := wcdomaincheckhandler.NewMockDomainCheckHandler(gomock.NewController(t))
	check.EXPECT().Check(gomock.Any(), domain, gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, string, []byte, []byte) *wcpoppy.DomainCheck {
			return &wcpoppy.DomainCheck{Domain: domain, Verified: verified()}
		}).AnyTimes()

	poppies := wcpoppyhandler.NewPoppyHandler(dbHandler, check, keys, publicBaseURL)
	signins := wcsigninhandler.NewSigninHandler(dbHandler, keys, publicBaseURL)

	return &storageService{
		listen: func(sock sockhandler.SockHandler, queue string) error {
			return wclistenhandler.NewListenHandler(sock, nil, nil, nil, poppies, signins).Run(queue, "")
		},
		domainCheckRun: poppies.DomainCheckRun,
		cleanupRun:     signins.CleanupRun,
	}
}

func startPoppyStorage(t *testing.T, db *sql.DB, redisAddr string, verified func() bool) *storageService {
	t.Helper()

	cache := pmcachehandler.NewHandler(redisAddr, "", 0)
	if err := cache.Connect(); err != nil {
		t.Fatalf("could not connect the poppy cache. err: %v", err)
	}
	dbHandler := pmdbhandler.NewHandler(db, cache)
	keys := pmkeyhandler.NewKeyHandler(dbHandler, newEncryption(t))

	check := pmdomaincheckhandler.NewMockDomainCheckHandler(gomock.NewController(t))
	check.EXPECT().Check(gomock.Any(), domain, gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, string, []byte, []byte) *pmpoppy.DomainCheck {
			return &pmpoppy.DomainCheck{Domain: domain, Verified: verified()}
		}).AnyTimes()

	poppies := pmpoppyhandler.NewPoppyHandler(dbHandler, check, keys, publicBaseURL)
	signins := pmsigninhandler.NewSigninHandler(dbHandler, keys, publicBaseURL)

	return &storageService{
		listen: func(sock sockhandler.SockHandler, queue string) error {
			return pmlistenhandler.NewListenHandler(sock, poppies, signins).Run(queue, "")
		},
		domainCheckRun: poppies.DomainCheckRun,
		cleanupRun:     signins.CleanupRun,
	}
}
