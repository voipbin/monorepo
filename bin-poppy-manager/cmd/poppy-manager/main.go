package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/migrationhandler"

	"monorepo/bin-common-handler/pkg/runtimemetrics"
	"monorepo/bin-common-handler/pkg/sockhandler"

	_ "github.com/go-sql-driver/mysql"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-poppy-manager/internal/config"
	"monorepo/bin-poppy-manager/migrations"
	"monorepo/bin-poppy-manager/models/poppy"
	"monorepo/bin-poppy-manager/models/signin"
	"monorepo/bin-poppy-manager/pkg/cachehandler"
	"monorepo/bin-poppy-manager/pkg/datagate"
	"monorepo/bin-poppy-manager/pkg/dbhandler"
	"monorepo/bin-poppy-manager/pkg/domaincheckhandler"
	"monorepo/bin-poppy-manager/pkg/keyhandler"
	"monorepo/bin-poppy-manager/pkg/listenhandler"
	"monorepo/bin-poppy-manager/pkg/poppyhandler"
	"monorepo/bin-poppy-manager/pkg/signinhandler"
)

// domainCheckTick is how often the periodic job looks for Poppy configurations whose domains are due for a check.
const domainCheckTick = 5 * time.Minute

// dataImportRetry is how long the data import waits before the next attempt.
const dataImportRetry = 5 * time.Second

// channels
var chSigs = make(chan os.Signal, 1)
var chDone = make(chan bool, 1)

func main() {
	rootCmd := &cobra.Command{
		Use:   "poppy-manager",
		Short: "Voipbin Poppy Manager Daemon",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon()
		},
	}

	if errBind := config.Bootstrap(rootCmd); errBind != nil {
		logrus.Fatalf("Failed to bind config: %v", errBind)
	}

	if errExecute := rootCmd.Execute(); errExecute != nil {
		logrus.Errorf("Command execution failed: %v", errExecute)
		os.Exit(1)
	}
}

func runDaemon() error {
	initSignal()
	initProm(config.Get().PrometheusEndpoint, config.Get().PrometheusListenAddress)

	log := logrus.WithField("func", "runDaemon")
	logStartup(log, config.Get())

	// connect to database
	sqlDB, err := commondatabasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return errors.Wrapf(err, "could not connect to database")
	}
	defer commondatabasehandler.Close(sqlDB)

	// apply the schema migrations before anything else uses the database
	if errMigrate := migrationhandler.Run(config.Get().DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		return errors.Wrapf(errMigrate, "could not apply the database migrations")
	}

	// connect to cache
	cache := cachehandler.NewHandler(config.Get().RedisAddress, config.Get().RedisPassword, config.Get().RedisDatabase)
	if err := cache.Connect(); err != nil {
		return errors.Wrapf(err, "could not connect to cache server")
	}

	db := dbhandler.NewHandler(sqlDB, cache)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	if errRun := run(ctx, db); errRun != nil {
		return errors.Wrapf(errRun, "run func has finished")
	}

	<-chDone
	log.Info("Poppy-manager stopped safely.")
	return nil
}

func initSignal() {
	signal.Notify(chSigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		sig := <-chSigs
		logrus.Infof("Received signal: %v", sig)
		chDone <- true
	}()
}

func initProm(endpoint, listen string) {
	runtimemetrics.Register()
	http.Handle(endpoint, promhttp.Handler())
	go func() {
		logrus.Infof("Prometheus metrics server starting on %s%s", listen, endpoint)
		if err := http.ListenAndServe(listen, nil); err != nil { //nolint:gosec // G114: internal Prometheus metrics listener, not exposed publicly
			logrus.Errorf("Prometheus server error: %v", err)
		}
	}()
}

// run runs the listen
func run(ctx context.Context, db dbhandler.DBHandler) error {
	log := logrus.WithFields(
		logrus.Fields{
			"func": "run",
		},
	)

	// rabbitmq sock connect
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, config.Get().RabbitMQAddress)
	sockHandler.Connect()

	// create handlers. The service sends no request and publishes no event.
	poppyCrypto, err := keyhandler.NewCryptoFromEnv()
	if err != nil {
		return err
	}
	keyHandler := keyhandler.NewKeyHandler(db, poppyCrypto)

	poppyHandler, signinHandler := newPoppyHandlers(db, keyHandler, config.Get())

	// requests are refused and no job runs until the data of webchat-manager was copied
	gate := datagate.NewGate(db)
	go startJobs(ctx, gate, keyHandler, poppyHandler, signinHandler)

	// run listen
	if err := runListen(sockHandler, poppyHandler, signinHandler, gate.Ready); err != nil {
		log.Errorf("Could not run listen. err: %v", err)
		return err
	}

	return nil
}

// dataImporter copies the data once and reports whether this instance did it.
type dataImporter interface {
	Run(ctx context.Context, interval time.Duration) (bool, error)
}

// startJobs waits for the data and then runs the jobs until the context is done: the report of the signing
// keys, the check after the import when this instance copied the data, and the periodic jobs. The domain
// check after the import ends before the periodic one starts, so the two do not overlap.
func startJobs(ctx context.Context, data dataImporter, keys keyhandler.KeyHandler, poppies poppyhandler.PoppyHandler, signins signinhandler.SigninHandler) {
	copied, err := data.Run(ctx, dataImportRetry)
	if err != nil {
		return
	}

	// report once whether the stored signing keys can be used with the configured encryption keys
	checkSigningKeys(ctx, keys)

	// remove the ended sign-in items periodically
	go runSigninCleanup(ctx, signins, signin.CleanupInterval)

	if copied {
		poppies.DomainCheckRunAfterImport(ctx)
	}

	// check the domains of the Poppy configurations periodically
	runDomainCheck(ctx, poppies, domainCheckTick)
}

// checkSigningKeys logs how many stored signing keys can be used. A wrong or missing encryption key does not
// stop the service, so this line is how it is noticed. It reads only and holds no key material.
func checkSigningKeys(ctx context.Context, h keyhandler.KeyHandler) {
	log := logrus.WithField("func", "checkSigningKeys")

	checked, failed, err := h.Check(ctx)
	switch {
	case err != nil:
		log.Errorf("Could not check the signing keys. err: %v", err)
	case failed > 0:
		log.WithFields(logrus.Fields{"checked": checked, "failed": failed}).Error("Some signing keys can not be used.")
	default:
		log.WithFields(logrus.Fields{"checked": checked, "failed": failed}).Info("Checked the signing keys.")
	}
}

// newPoppyHandlers returns the handlers that build Poppy issuers. Both take the same base address.
func newPoppyHandlers(db dbhandler.DBHandler, keys keyhandler.KeyHandler, cfg *config.Config) (poppyhandler.PoppyHandler, signinhandler.SigninHandler) {
	base := cfg.PoppyIssuerBaseURL()

	return poppyhandler.NewPoppyHandler(db, domaincheckhandler.NewDomainCheckHandler(), keys, base),
		signinhandler.NewSigninHandler(db, keys, base)
}

// runDomainCheck runs the periodic domain check until the context is done. A pass that takes longer than
// the interval makes the ticker skip ticks, so the passes of one instance never overlap. The passes are
// idempotent, so the instances need no coordination.
func runDomainCheck(ctx context.Context, h poppyhandler.PoppyHandler, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.DomainCheckRun(ctx)
		}
	}
}

// runSigninCleanup removes the ended sign-in items until the context is done. The passes are
// idempotent, so the instances need no coordination.
func runSigninCleanup(ctx context.Context, h signinhandler.SigninHandler, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			h.CleanupRun(ctx)
		}
	}
}

// runListen runs the listen service
func runListen(
	sockHandler sockhandler.SockHandler,
	poppyHandler poppyhandler.PoppyHandler,
	signinHandler signinhandler.SigninHandler,
	ready func(ctx context.Context) bool,
) error {
	listenHandler := listenhandler.NewListenHandler(sockHandler, poppyHandler, signinHandler, ready)

	// run
	if err := listenHandler.Run(string(commonoutline.QueueNamePoppyRequest), string(commonoutline.QueueNameDelay)); err != nil {
		logrus.Errorf("Could not run the listenhandler correctly. err: %v", err)
	}

	return nil
}

// logStartup logs the settings at startup. The credentials of the config are left out on purpose.
func logStartup(log *logrus.Entry, cfg *config.Config) {
	log.WithFields(logrus.Fields{
		"prometheus_endpoint":       cfg.PrometheusEndpoint,
		"prometheus_listen_address": cfg.PrometheusListenAddress,
		"redis_address":             cfg.RedisAddress,
		"redis_database":            cfg.RedisDatabase,
		"api_public_base_url":       cfg.APIPublicBaseURL,
		"poppy_public_base_url":     cfg.PoppyPublicBaseURL,
		"poppy_issuer_base":         poppy.ParseIssuerBase(cfg.PoppyIssuerBaseURL()),
	}).Info("Starting poppy-manager...")

	// the process goes on: the settings of the configurations can still be managed
	if poppy.ParseIssuerBase(cfg.PoppyIssuerBaseURL()) == "" {
		setting := "API_PUBLIC_BASE_URL"
		if cfg.PoppyPublicBaseURL != "" {
			setting = "POPPY_PUBLIC_BASE_URL"
		}
		log.Errorf("The public address of Poppy can not carry issuers, no Poppy is served. It has to be an https address of a host name on port 443 without a path. setting: %s", setting)
	}
}
