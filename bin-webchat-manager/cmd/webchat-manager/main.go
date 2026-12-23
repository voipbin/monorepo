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

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/runtimemetrics"
	"monorepo/bin-common-handler/pkg/sockhandler"

	_ "github.com/go-sql-driver/mysql"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-webchat-manager/internal/config"
	"monorepo/bin-webchat-manager/migrations"
	"monorepo/bin-webchat-manager/models/poppy"
	"monorepo/bin-webchat-manager/models/signin"
	"monorepo/bin-webchat-manager/pkg/cachehandler"
	"monorepo/bin-webchat-manager/pkg/dbhandler"
	"monorepo/bin-webchat-manager/pkg/domaincheckhandler"
	"monorepo/bin-webchat-manager/pkg/keyhandler"
	"monorepo/bin-webchat-manager/pkg/listenhandler"
	"monorepo/bin-webchat-manager/pkg/messagehandler"
	"monorepo/bin-webchat-manager/pkg/poppyhandler"
	"monorepo/bin-webchat-manager/pkg/sessionhandler"
	"monorepo/bin-webchat-manager/pkg/signinhandler"
	"monorepo/bin-webchat-manager/pkg/widgethandler"
)

const serviceName = commonoutline.ServiceNameWebchatManager

// domainCheckTick is how often the periodic job looks for Poppy configurations whose domains are due for a check.
const domainCheckTick = 5 * time.Minute

// channels
var chSigs = make(chan os.Signal, 1)
var chDone = make(chan bool, 1)

func main() {
	rootCmd := &cobra.Command{
		Use:   "webchat-manager",
		Short: "Voipbin Webchat Manager Daemon",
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
	log.Info("Webchat-manager stopped safely.")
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

	// create handlers
	reqHandler := requesthandler.NewRequestHandler(sockHandler, serviceName)
	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameWebchatEvent, serviceName, notifyhandler.WithGlobalTopicPublish())
	widgetHandler := widgethandler.NewWidgetHandler(reqHandler, db)
	sessionHandler := sessionhandler.NewSessionHandler(reqHandler, notifyHandler, db, widgetHandler)
	messageHandler := messagehandler.NewMessageHandler(reqHandler, notifyHandler, db)
	poppyCrypto, err := keyhandler.NewCryptoFromEnv()
	if err != nil {
		return err
	}
	keyHandler := keyhandler.NewKeyHandler(db, poppyCrypto)
	poppyHandler, signinHandler := newPoppyHandlers(db, keyHandler, config.Get())

	// remove the ended sign-in items periodically
	go runSigninCleanup(ctx, signinHandler, signin.CleanupInterval)

	// check the domains of the Poppy configurations periodically
	go runDomainCheck(ctx, poppyHandler, domainCheckTick)

	// run listen
	if err := runListen(sockHandler, widgetHandler, sessionHandler, messageHandler, poppyHandler, signinHandler); err != nil {
		log.Errorf("Could not run listen. err: %v", err)
		return err
	}

	return nil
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
	widgetHandler widgethandler.WidgetHandler,
	sessionHandler sessionhandler.SessionHandler,
	messageHandler messagehandler.MessageHandler,
	poppyHandler poppyhandler.PoppyHandler,
	signinHandler signinhandler.SigninHandler,
) error {
	listenHandler := listenhandler.NewListenHandler(sockHandler, widgetHandler, sessionHandler, messageHandler, poppyHandler, signinHandler)

	// run
	if err := listenHandler.Run(string(commonoutline.QueueNameWebchatRequest), string(commonoutline.QueueNameDelay)); err != nil {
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
	}).Info("Starting webchat-manager...")

	// the widgets of this service work without it, so the process goes on
	if poppy.ParseIssuerBase(cfg.PoppyIssuerBaseURL()) == "" {
		setting := "API_PUBLIC_BASE_URL"
		if cfg.PoppyPublicBaseURL != "" {
			setting = "POPPY_PUBLIC_BASE_URL"
		}
		log.Errorf("The public address of Poppy can not carry issuers, no Poppy is served. It has to be an https address of a host name on port 443 without a path. setting: %s", setting)
	}
}
