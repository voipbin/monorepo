package poppyintegration

import (
	"context"
	"database/sql"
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
)

// schemaDir holds the test schema of bin-poppy-manager.
const schemaDir = "../../../bin-poppy-manager/scripts/database_scripts_test"

// storageService is one running Poppy storage: its listen handler.
type storageService struct {
	listen func(sock sockhandler.SockHandler, queue string) error
}

// startStorage starts the storage of bin-poppy-manager. Every domain check verifies.
func startStorage(t *testing.T, db *sql.DB, redisAddr string) *storageService {
	t.Helper()

	cache := pmcachehandler.NewHandler(redisAddr, "", 0)
	if err := cache.Connect(); err != nil {
		t.Fatalf("could not connect the poppy cache. err: %v", err)
	}
	dbHandler := pmdbhandler.NewHandler(db, cache)
	keys := pmkeyhandler.NewKeyHandler(dbHandler, newEncryption(t))

	check := pmdomaincheckhandler.NewMockDomainCheckHandler(gomock.NewController(t))
	check.EXPECT().Check(gomock.Any(), domain, gomock.Any(), gomock.Any()).
		Return(&pmpoppy.DomainCheck{Domain: domain, Verified: true}).AnyTimes()

	poppies := pmpoppyhandler.NewPoppyHandler(dbHandler, check, keys, publicBaseURL)
	signins := pmsigninhandler.NewSigninHandler(dbHandler, keys, publicBaseURL)

	return &storageService{
		listen: func(sock sockhandler.SockHandler, queue string) error {
			ready := func(context.Context) bool { return true }
			return pmlistenhandler.NewListenHandler(sock, poppies, signins, ready).Run(queue, "")
		},
	}
}
