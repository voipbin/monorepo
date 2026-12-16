package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/go-redis/redis/v8"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	commondb "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/migrationhandler"
	commonnotify "monorepo/bin-common-handler/pkg/notifyhandler"
	commonreq "monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/runtimemetrics"
	commonsock "monorepo/bin-common-handler/pkg/sockhandler"
	commonutil "monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-talk-manager/internal/config"
	"monorepo/bin-talk-manager/migrations"
	"monorepo/bin-talk-manager/pkg/chathandler"
	"monorepo/bin-talk-manager/pkg/dbhandler"
	"monorepo/bin-talk-manager/pkg/listenhandler"
	"monorepo/bin-talk-manager/pkg/messagehandler"
	"monorepo/bin-talk-manager/pkg/participanthandler"
	"monorepo/bin-talk-manager/pkg/pinhandler"
	"monorepo/bin-talk-manager/pkg/reactionhandler"
)

var (
	chSigs = make(chan os.Signal, 1)
	chDone = make(chan bool, 1)
)

func main() {
	rootCmd := &cobra.Command{
		Use:   "talk-manager",
		Short: "Voipbin *Chat Manager Daemon",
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

	logger := logrus.WithField("func", "runDaemon")
	cfg := config.Get()
	logStartup(logger, cfg)

	// Initialize database
	db, err := commondb.Connect(cfg.DatabaseDSN)
	if err != nil {
		logrus.Fatalf("Could not connect to the database: %v", err)
	}
	defer commondb.Close(db)

	// apply the schema migrations before anything else uses the database
	if errMigrate := migrationhandler.Run(cfg.DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		logrus.Fatalf("Could not apply the database migrations: %v", errMigrate)
	}

	// Initialize RabbitMQ
	sockHandler := commonsock.NewSockHandler(sock.TypeRabbitMQ, cfg.RabbitMQAddress)
	sockHandler.Connect()
	defer sockHandler.Close()
	logger.Info("RabbitMQ initialized")

	// Initialize request and notify handlers
	reqHandler := commonreq.NewRequestHandler(sockHandler, commonoutline.ServiceNameTalkManager)
	notifyHandler := commonnotify.NewNotifyHandler(
		sockHandler,
		reqHandler,
		commonoutline.QueueNameTalkEvent,
		commonoutline.ServiceNameTalkManager,
		commonnotify.WithGlobalTopicPublish(),
	)

	// Initialize Redis
	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddress,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDatabase,
	})
	defer func() {
		if err := redisClient.Close(); err != nil {
			logger.Errorf("Failed to close Redis client: %v", err)
		}
	}()
	logger.Info("Redis initialized")

	// Initialize utility handler
	utilHandler := commonutil.NewUtilHandler()

	// Initialize database handler
	dbHandler := dbhandler.New(db, redisClient, utilHandler)

	// Initialize business logic handlers
	participantHandler := participanthandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)
	chatHandler := chathandler.New(dbHandler, participantHandler, notifyHandler, utilHandler)
	messageHandler := messagehandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)
	reactionHandler := reactionhandler.New(dbHandler, sockHandler, notifyHandler, utilHandler)
	pinHandler := pinhandler.New(dbHandler, utilHandler)

	// Initialize listen handler
	listenHandler := listenhandler.New(
		sockHandler,
		chatHandler,
		messageHandler,
		participantHandler,
		reactionHandler,
		pinHandler,
		utilHandler,
	)

	// Start listening for RabbitMQ messages
	ctx := context.Background()
	go func() {
		if err := listenHandler.Listen(ctx); err != nil {
			logger.Fatalf("Listen failed: %v", err)
		}
	}()
	logger.Infof("Listening for RabbitMQ messages on queue: %s", commonoutline.QueueNameTalkRequest)

	<-chDone
	logger.Info("*Chat-manager stopped safely.")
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
			// Prometheus server error is logged but not treated as fatal to avoid unsafe exit from a goroutine.
			logrus.Errorf("Prometheus server error: %v", err)
		}
	}()
}

// logStartup logs the settings at startup. The credentials of the config are left out on purpose.
func logStartup(log *logrus.Entry, cfg *config.Config) {
	log.WithFields(logrus.Fields{
		"prometheus_endpoint":       cfg.PrometheusEndpoint,
		"prometheus_listen_address": cfg.PrometheusListenAddress,
		"redis_address":             cfg.RedisAddress,
		"redis_database":            cfg.RedisDatabase,
	}).Info("Starting talk-manager...")
}
