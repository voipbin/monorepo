package main

import (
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
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-agent-manager/internal/config"
	"monorepo/bin-agent-manager/migrations"
	"monorepo/bin-agent-manager/pkg/agenthandler"
	"monorepo/bin-agent-manager/pkg/cachehandler"
	"monorepo/bin-agent-manager/pkg/dbhandler"
	"monorepo/bin-agent-manager/pkg/listenhandler"
	"monorepo/bin-agent-manager/pkg/subscribehandler"
)

const serviceName = commonoutline.ServiceNameAgentManager

var (
	chSigs = make(chan os.Signal, 1)
	chDone = make(chan bool, 1)
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "agent-manager",
		Short: "Voipbin Agent Manager Daemon",
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			config.LoadGlobalConfig()
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDaemon()
		},
	}

	if errBind := config.Bootstrap(rootCmd); errBind != nil {
		logrus.Fatalf("Failed to bootstrap config: %v", errBind)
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

	sqlDB, err := commondatabasehandler.Connect(config.Get().DatabaseDSN)
	if err != nil {
		return errors.Wrapf(err, "could not connect to the database")
	}
	defer commondatabasehandler.Close(sqlDB)

	// apply the schema migrations of the owned tables before the cache and anything else use them
	if errMigrate := migrationhandler.Run(config.Get().DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		return errors.Wrapf(errMigrate, "could not apply the database migrations")
	}

	cache, err := initCache()
	if err != nil {
		return errors.Wrapf(err, "could not initialize the cache")
	}

	if errStart := runServices(sqlDB, cache); errStart != nil {
		return errors.Wrapf(errStart, "could not start services")
	}

	<-chDone
	log.Info("Agent-manager stopped safely.")
	return nil
}

func runServices(sqlDB *sql.DB, cache cachehandler.CacheHandler) error {
	db := dbhandler.NewHandler(sqlDB, cache)

	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, config.Get().RabbitMQAddress)
	sockHandler.Connect()

	reqHandler := requesthandler.NewRequestHandler(sockHandler, serviceName)
	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameAgentEvent, serviceName, notifyhandler.WithGlobalTopicPublish())
	agentHandler := agenthandler.NewAgentHandler(reqHandler, db, notifyHandler, cache)

	if errListen := runServiceListen(sockHandler, agentHandler); errListen != nil {
		return errors.Wrapf(errListen, "failed to run service listen")
	}

	if errSubscribe := runServiceSubscribe(sockHandler, agentHandler); errSubscribe != nil {
		return errors.Wrapf(errSubscribe, "failed to run service subscribe")
	}

	return nil
}

func initCache() (cachehandler.CacheHandler, error) {
	res := cachehandler.NewHandler(config.Get().RedisAddress, config.Get().RedisPassword, config.Get().RedisDatabase)
	if errConnect := res.Connect(); errConnect != nil {
		return nil, errors.Wrap(errConnect, "cache connect error")
	}
	return res, nil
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
		if err := http.ListenAndServe(listen, nil); err != nil { //nolint:gosec // internal metrics port, monorepo-wide http.ListenAndServe handling is tracked separately
			// Prometheus server error is logged but not treated as fatal to avoid unsafe exit from a goroutine.
			logrus.Errorf("Prometheus server error: %v", err)
		}
	}()
}

// runServiceListen runs the listen service
func runServiceListen(sockHandler sockhandler.SockHandler, agentHandler agenthandler.AgentHandler) error {
	listenHandler := listenhandler.NewListenHandler(sockHandler, agentHandler)

	// run
	if errRun := listenHandler.Run(string(commonoutline.QueueNameAgentRequest), string(commonoutline.QueueNameDelay)); errRun != nil {
		logrus.Errorf("Could not run the listenhandler correctly. err: %v", errRun)
		return errRun
	}

	return nil
}

// runServiceSubscribe runs the subscribed event handler
func runServiceSubscribe(
	sockHandler sockhandler.SockHandler,
	agentHandler agenthandler.AgentHandler,
) error {

	queueNamePod := string(commonoutline.QueueNameAgentSubscribe)
	subHandler := subscribehandler.NewSubscribeHandler(sockHandler, queueNamePod, agentHandler)

	// run. NOTE: the VOIP-1258 topic-exchange cutover (QueueBind/QueueUnbind) lives INSIDE
	// subscribeHandler.Run(), sequenced before ConsumeMessage starts -- see that function's
	// doc comment for why doing it here (after Run() returns) is unsafe: Run() starts
	// ConsumeMessage on a separate goroutine and returns immediately, so a bind/unbind call
	// here would race the in-flight basic.consume RPC on the same AMQP channel and could
	// intermittently 503 the channel closed (reproduced in production 2026-07-14).
	if errRun := subHandler.Run(); errRun != nil {
		return errRun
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
		"password_reset_base_url":   cfg.PasswordResetBaseURL,
	}).Info("Starting agent-manager...")
}
