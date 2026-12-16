package main

import (
	"context"
	"database/sql"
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

	"github.com/go-redis/redis/v8"
	"github.com/go-redsync/redsync/v4"
	goredisv8 "github.com/go-redsync/redsync/v4/redis/goredis/v8"
	_ "github.com/go-sql-driver/mysql"
	joonix "github.com/joonix/log"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-route-manager/internal/config"
	"monorepo/bin-route-manager/migrations"
	"monorepo/bin-route-manager/pkg/cachehandler"
	"monorepo/bin-route-manager/pkg/dbhandler"
	"monorepo/bin-route-manager/pkg/diagnosishandler"
	"monorepo/bin-route-manager/pkg/healthcheckhandler"
	"monorepo/bin-route-manager/pkg/listenhandler"
	"monorepo/bin-route-manager/pkg/providercallhandler"
	"monorepo/bin-route-manager/pkg/providerhandler"
	"monorepo/bin-route-manager/pkg/routehandler"
)

const (
	serviceName = commonoutline.ServiceNameRouteManager
)

// channels
var chSigs = make(chan os.Signal, 1)
var chDone = make(chan bool, 1)

var rootCmd = &cobra.Command{
	Use:   "route-manager",
	Short: "Route Manager Service",
	Long:  `Route Manager is a microservice that manages call routing in the VoIP system.`,
	RunE:  run,
}

func init() {
	// Initialize logging
	logrus.SetFormatter(joonix.NewFormatter())
	logrus.SetLevel(logrus.DebugLevel)

	// Initialize signal handler
	signal.Notify(chSigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go signalHandler()

	// Bootstrap configuration
	if err := config.Bootstrap(rootCmd); err != nil {
		logrus.Fatalf("Failed to bootstrap config: %v", err)
	}
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		logrus.Errorf("Failed to execute command: %v", err)
		os.Exit(1)
	}
}

func run(cmd *cobra.Command, args []string) error {
	log := logrus.WithField("func", "run")

	// Load global configuration
	config.LoadGlobalConfig()

	cfg := config.Get()

	// Initialize Prometheus
	initProm(cfg.PrometheusEndpoint, cfg.PrometheusListenAddress)

	// connect to database
	sqlDB, err := commondatabasehandler.Connect(cfg.DatabaseDSN)
	if err != nil {
		log.Errorf("Could not access to database. err: %v", err)
		return err
	}
	defer commondatabasehandler.Close(sqlDB)

	// apply the schema migrations of the owned tables before the cache and anything else use them
	if errMigrate := migrationhandler.Run(cfg.DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		log.Errorf("Could not apply the database migrations. err: %v", errMigrate)
		return errMigrate
	}

	// connect to cache
	cache := cachehandler.NewHandler(cfg.RedisAddress, cfg.RedisPassword, cfg.RedisDatabase)
	if err := cache.Connect(); err != nil {
		log.Errorf("Could not connect to cache server. err: %v", err)
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())

	waitRunners, err := runService(ctx, sqlDB, cache)
	if err != nil {
		cancel()
		log.Errorf("Run func has finished. err: %v", err)
		return err
	}
	<-chDone
	cancel()
	stopRunners(waitRunners)
	return nil
}

// signalHandler catches signals and set the done
func signalHandler() {
	sig := <-chSigs
	logrus.Debugf("Received signal. sig: %v", sig)
	chDone <- true
}

// shutdownWait is how long the shutdown waits for the diagnosis runners to hang up their calls and delete their flows.
const shutdownWait = 8 * time.Second

// stopRunners waits for the diagnosis runners after the service context was cancelled, with an upper bound.
func stopRunners(wait func(context.Context)) {
	if wait == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownWait)
	defer cancel()
	wait(ctx)
}

// runService runs the route-manager. It returns the function that waits for the diagnosis runners.
func runService(ctx context.Context, sqlDB *sql.DB, cache cachehandler.CacheHandler) (func(context.Context), error) {
	cfg := config.Get()

	// dbhandler
	db := dbhandler.NewHandler(sqlDB, cache)

	// rabbitmq sock connect
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, cfg.RabbitMQAddress)
	sockHandler.Connect()

	// create handlers
	reqHandler := requesthandler.NewRequestHandler(sockHandler, serviceName)
	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameRouteEvent, serviceName, notifyhandler.WithGlobalTopicPublish())

	routeHandler := routehandler.NewRouteHandler(db, reqHandler, notifyHandler)
	providerHandler := providerhandler.NewProviderHandler(db, reqHandler, notifyHandler, cfg.SipGatewayFQDNForPSTN)
	providerCallHandler := providercallhandler.NewProviderCallHandler(db, reqHandler, notifyHandler)

	// the diagnosis runners derive from ctx, so a shutdown stops them and their cleanup runs
	diagnosisHandler := diagnosishandler.NewDiagnosisHandler(ctx, db, cache, reqHandler, providerCallHandler, routeHandler, cfg.SignalingPublicAddress, cfg.HealthCheckInterval)

	// start background provider health check loop, guarded by a redsync
	// lock so only one replica probes providers per cycle. This uses its
	// own independent Redis client rather than the cachehandler-owned
	// connection above - CacheHandler's interface does not expose the
	// underlying *redis.Client, and keeping the healthcheck leader-lock
	// concern out of the provider/route cache package is intentional.
	healthLockClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddress,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDatabase,
	})
	healthLocker := redsync.New(goredisv8.NewPool(healthLockClient))
	healthChecker := healthcheckhandler.NewHealthCheckHandler(db, reqHandler, healthcheckhandler.NewRedsyncLocker(healthLocker))
	go healthChecker.Run(ctx, cfg.HealthCheckInterval)

	// run request listener
	if err := runRequestListen(sockHandler, providerHandler, providerCallHandler, routeHandler, diagnosisHandler); err != nil {
		return nil, err
	}

	return diagnosisHandler.Wait, nil
}

// runRequestListen runs the request listen service
func runRequestListen(sockHandler sockhandler.SockHandler, providerHandler providerhandler.ProviderHandler, providerCallHandler providercallhandler.ProviderCallHandler, routeHandler routehandler.RouteHandler, diagnosisHandler diagnosishandler.DiagnosisHandler) error {
	listenHandler := listenhandler.NewListenHandler(sockHandler, providerHandler, providerCallHandler, routeHandler, diagnosisHandler)

	// run
	if err := listenHandler.Run(string(commonoutline.QueueNameRouteRequest), string(commonoutline.QueueNameDelay)); err != nil {
		logrus.Errorf("Could not run the listenhandler correctly. err: %v", err)
	}

	return nil
}

// promReadHeaderTimeout bounds how long the metrics server waits for request headers.
const promReadHeaderTimeout = 10 * time.Second

// newPromServer returns the metrics http server. It serves http.DefaultServeMux and
// only limits the request header read time, so scrape responses are not affected.
func newPromServer(listen string) *http.Server {
	return &http.Server{
		Addr:              listen,
		ReadHeaderTimeout: promReadHeaderTimeout,
	}
}

// initProm inits prometheus settings
func initProm(endpoint, listen string) {
	runtimemetrics.Register()
	http.Handle(endpoint, promhttp.Handler())
	go func() {
		for {
			err := newPromServer(listen).ListenAndServe()
			if err != nil {
				logrus.Errorf("Could not start prometheus listener")
				time.Sleep(time.Second * 1)
				continue
			}
			break
		}
	}()
}
