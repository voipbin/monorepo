package main

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/migrationhandler"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/runtimemetrics"
	"monorepo/bin-common-handler/pkg/sockhandler"

	_ "github.com/go-sql-driver/mysql"
	joonix "github.com/joonix/log"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-interpret-manager/internal/config"
	"monorepo/bin-interpret-manager/migrations"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
	"monorepo/bin-interpret-manager/pkg/interprethandler"
	"monorepo/bin-interpret-manager/pkg/listenhandler"
	"monorepo/bin-interpret-manager/pkg/subscribehandler"
	"monorepo/bin-interpret-manager/pkg/translatehandler"
)

const serviceName = commonoutline.ServiceNameInterpretManager

// channels
var chSigs = make(chan os.Signal, 1)
var chDone = make(chan bool, 1)

func main() {
	rootCmd := &cobra.Command{
		Use:   "interpret-manager",
		Short: "Voipbin Interpret Manager Daemon",
		Long:  `Interpret Manager is a microservice that runs the real-time voice interpretation of two party calls.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			config.LoadGlobalConfig()
			return runDaemon()
		},
	}

	logrus.SetFormatter(joonix.NewFormatter())
	logrus.SetLevel(logrus.DebugLevel)

	if errBind := config.Bootstrap(rootCmd); errBind != nil {
		logrus.Fatalf("Failed to bind config: %v", errBind)
	}

	if errExecute := rootCmd.Execute(); errExecute != nil {
		logrus.Errorf("Command execution failed: %v", errExecute)
		os.Exit(1)
	}
}

func runDaemon() error {
	log := logrus.WithField("func", "runDaemon")
	cfg := config.Get()

	initSignal()
	initProm(cfg.PrometheusEndpoint, cfg.PrometheusListenAddress)

	logStartup(log, cfg)

	// connect to database
	sqlDB, err := commondatabasehandler.Connect(cfg.DatabaseDSN)
	if err != nil {
		return errors.Wrapf(err, "could not connect to database")
	}
	defer commondatabasehandler.Close(sqlDB)

	// apply the schema migrations before anything else uses the database
	if errMigrate := migrationhandler.Run(cfg.DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		return errors.Wrapf(errMigrate, "could not apply the database migrations")
	}

	// connect to cache
	cache := cachehandler.NewHandler(cfg.RedisAddress, cfg.RedisPassword, cfg.RedisDatabase)
	if err := cache.Connect(); err != nil {
		return errors.Wrapf(err, "could not connect to cache server")
	}

	if errRun := run(sqlDB, cache); errRun != nil {
		return errors.Wrapf(errRun, "run func has finished")
	}

	<-chDone
	log.Info("Interpret-manager stopped safely.")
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

// run creates the infrastructure clients and the handlers.
func run(sqlDB *sql.DB, cache cachehandler.CacheHandler) error {
	cfg := config.Get()

	// rabbitmq sock connect
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, cfg.RabbitMQAddress)
	sockHandler.Connect()

	// the request handler registers its metrics, so it is built once per process
	reqHandler := requesthandler.NewRequestHandler(sockHandler, serviceName)

	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameInterpretEvent, serviceName, notifyhandler.WithGlobalTopicPublish())
	db := dbhandler.NewHandler(sqlDB)

	// the key is read for every request, so a changed key is used without a restart
	translateHandler := translatehandler.NewTranslateHandler(translatehandler.DefaultBaseURL, cfg.TranslateModel, func() string { return config.Get().GoogleAPIKey })

	interpretHandler := interprethandler.NewInterpretHandler(reqHandler, notifyHandler, db, cache, translateHandler, cfg.MaxSessionsPerCustomer, config.Get().IsTranslateKeyConfigured)

	listenHandler := listenhandler.NewListenHandler(sockHandler, interpretHandler)
	if errListen := listenHandler.Run(string(commonoutline.QueueNameInterpretRequest)); errListen != nil {
		return errors.Wrapf(errListen, "could not run the listen handler")
	}

	subscribeHandler := subscribehandler.NewSubscribeHandler(sockHandler, commonoutline.QueueNameInterpretSubscribe, interpretHandler)
	if errSubscribe := subscribeHandler.Run(); errSubscribe != nil {
		return errors.Wrapf(errSubscribe, "could not run the subscribe handler")
	}

	// the reaper loop runs until the process stops
	go interpretHandler.Run(context.Background())

	return nil
}

// logStartup logs the settings at startup. The credentials of the config are left out on purpose.
func logStartup(log *logrus.Entry, cfg *config.Config) {
	log.WithFields(logrus.Fields{
		"prometheus_endpoint":       cfg.PrometheusEndpoint,
		"prometheus_listen_address": cfg.PrometheusListenAddress,
		"redis_address":             cfg.RedisAddress,
		"redis_database":            cfg.RedisDatabase,
		"translate_model":           cfg.TranslateModel,
		"translate_key_configured":  cfg.IsTranslateKeyConfigured(),
		"max_sessions_per_customer": cfg.MaxSessionsPerCustomer,
	}).Info("Starting interpret-manager...")
}
