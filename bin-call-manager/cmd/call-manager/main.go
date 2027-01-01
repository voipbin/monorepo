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

	_ "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/runtimemetrics"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/internal/config"
	"monorepo/bin-call-manager/migrations"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/pkg/arieventhandler"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/listenhandler"
	"monorepo/bin-call-manager/pkg/outboundconfighandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
	"monorepo/bin-call-manager/pkg/recordinghandler"
	"monorepo/bin-call-manager/pkg/subscribehandler"
)

// channels
var chSigs = make(chan os.Signal, 1)
var chDone = make(chan bool, 1)

func main() {
	rootCmd := &cobra.Command{
		Use:   "call-manager",
		Short: "VoIPbin call-manager service",
		Long:  "The call-manager service handles VoIP call management, including inbound/outbound routing and media control.",
		RunE:  runCommand,
	}

	if errBind := config.Bootstrap(rootCmd); errBind != nil {
		logrus.Fatalf("Could not bootstrap config. err: %v", errBind)
	}

	if errExec := rootCmd.Execute(); errExec != nil {
		logrus.Fatalf("Could not execute command. err: %v", errExec)
	}
}

// databasePool is the connection pool setting of one call-manager instance.
// The open limit stays above the worst case use of subscribe workers (one connection each) plus RPC
// workers that hold a transaction (two connections each), so that a transaction waiting for a
// second connection cannot deadlock, and the idle limit covers both worker counts plus a spare so
// that connections are not closed and reopened under load. Test_databasePool_sizing pins these
// relations; change the worker counts and the pool together.
var databasePool = commondatabasehandler.PoolConfig{
	MaxOpenConns:    48,
	MaxIdleConns:    36,
	ConnMaxLifetime: 30 * time.Minute,
	ConnMaxIdleTime: 10 * time.Minute,
}

// registerDBStats exposes the connection pool statistics of the database (in use, idle, wait count
// and wait duration, closed by the limits) as go_sql_* metrics with the db_name label.
func registerDBStats(reg prometheus.Registerer, db *sql.DB) {
	reg.MustRegister(collectors.NewDBStatsCollector(db, "call-manager"))
}

func runCommand(cmd *cobra.Command, args []string) error {
	config.LoadGlobalConfig()
	cfg := config.Get()

	log := logrus.WithField("func", "runCommand")

	// init signal handler
	initSignal()

	// init prometheus setting
	initProm(cfg.PrometheusEndpoint, cfg.PrometheusListenAddress)

	// connect to database
	sqlDB, err := commondatabasehandler.ConnectWithPool(cfg.DatabaseDSN, databasePool)
	if err != nil {
		log.Errorf("Could not access to database. err: %v", err)
		return errors.Wrapf(err, "could not connect to database")
	}
	defer commondatabasehandler.Close(sqlDB)
	registerDBStats(prometheus.DefaultRegisterer, sqlDB)

	// apply the schema migrations of the owned tables before the cache and anything else use them
	if errMigrate := migrationhandler.Run(cfg.DatabaseDSN, migrations.FS, migrations.VersionTable); errMigrate != nil {
		log.Errorf("Could not apply the database migrations. err: %v", errMigrate)
		return errors.Wrapf(errMigrate, "could not apply the database migrations")
	}

	// connect to cache
	cache := cachehandler.NewHandler(cfg.RedisAddress, cfg.RedisPassword, cfg.RedisDatabase)
	if err := cache.Connect(); err != nil {
		log.Errorf("Could not connect to cache server. err: %v", err)
		return errors.Wrapf(err, "could not connect to cache")
	}

	// run
	if errRun := run(sqlDB, cache); errRun != nil {
		log.Errorf("Could not run the process correctly. err: %v", errRun)
		return errRun
	}

	<-chDone
	return nil
}

// signalHandler catches signals and set the done
func signalHandler() {
	sig := <-chSigs
	logrus.Debugf("Received signal. sig: %v", sig)
	chDone <- true
}

// initSignal inits signal settings.
func initSignal() {
	signal.Notify(chSigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	go signalHandler()
}

// initProm inits prometheus settings
func initProm(endpoint, listen string) {
	runtimemetrics.Register()
	http.Handle(endpoint, promhttp.Handler())
	go func() {
		for {
			err := http.ListenAndServe(listen, nil) //nolint:gosec // G114: metrics-only listener, a server timeout is deliberately not added here because it would change behavior
			if err != nil {
				logrus.Errorf("Could not start prometheus listener")
				time.Sleep(time.Second * 1)
				continue
			}
			break
		}
	}()
}

// wireConnectHandler gives the connect handler the signals it judges from: a connect is released when its legs have all
// ended, which the call, groupcall and push ring handlers tell.
func wireConnectHandler(connectHandler connecthandler.ConnectHandler, callHandler callhandler.CallHandler, groupcallHandler groupcallhandler.GroupcallHandler, pushRingHandler pushringhandler.PushRingHandler) {
	callHandler.SetConnectHandler(connectHandler)
	groupcallHandler.SetConnectHandler(connectHandler)
	pushRingHandler.SetPushFailed(connectHandler.LegEnded)
}

// run runs the call-manager
func run(sqlDB *sql.DB, cache cachehandler.CacheHandler) error {
	cfg := config.Get()

	// dbhandler
	db := dbhandler.NewHandler(sqlDB, cache)

	// rabbitmq sock connect
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, cfg.RabbitMQAddress)
	// reuse the channels of the RPC requests, the event publishes and the RPC responses (VOIP-1783)
	sockHandler = sockhandler.WithChannelReuse(sockHandler)
	sockHandler.Connect()

	// create handlers
	reqHandler := requesthandler.NewRequestHandler(sockHandler, common.Servicename)
	notifyHandler := notifyhandler.NewNotifyHandler(sockHandler, reqHandler, commonoutline.QueueNameCallEvent, common.Servicename, notifyhandler.WithGlobalTopicPublish())
	channelHandler := channelhandler.NewChannelHandler(reqHandler, notifyHandler, db, cache)
	bridgeHandler := bridgehandler.NewBridgeHandler(reqHandler, notifyHandler, db)
	externalMediaHandler := externalmediahandler.NewExternalMediaHandler(reqHandler, notifyHandler, db, channelHandler, bridgeHandler, cache, cfg.AsteriskWSPort)
	recordingHandler := recordinghandler.NewRecordingHandler(reqHandler, notifyHandler, db, channelHandler, bridgeHandler)
	pushRingHandler := pushringhandler.NewPushRingHandler(reqHandler, db, cache)
	confbridgeHandler := confbridgehandler.NewConfbridgeHandler(reqHandler, notifyHandler, db, cache, channelHandler, bridgeHandler, recordingHandler, externalMediaHandler, pushRingHandler)
	groupcallHandler := groupcallhandler.NewGroupcallHandler(reqHandler, notifyHandler, db)
	recoveryHandler := callhandler.NewRecoveryHandler(reqHandler, cfg.HomerAPIAddress, cfg.HomerAuthToken, cfg.HomerWhitelist)
	outboundConfigHandler := outboundconfighandler.NewOutboundConfigHandler(utilhandler.NewUtilHandler(), db, cache, reqHandler)
	callHandler := callhandler.NewCallHandler(reqHandler, notifyHandler, db, confbridgeHandler, channelHandler, bridgeHandler, recordingHandler, externalMediaHandler, groupcallHandler, recoveryHandler, outboundConfigHandler, pushRingHandler)
	// group calls ring the Talk app by push, and are evaluated again when a ring ends.
	groupcallHandler.SetPushRingHandler(pushRingHandler)
	pushRingHandler.SetGroupEnded(groupcallHandler.PushRingEnded)
	// the call handler is built after the push ring handler, which needs it to hang up calls.
	pushRingHandler.SetHangup(func(ctx context.Context, id uuid.UUID, reason call.HangupReason) error {
		_, errHangup := callHandler.HangingUp(ctx, id, reason)
		return errHangup
	})
	wireConnectHandler(connecthandler.NewConnectHandler(reqHandler, db, cache, channelHandler, confbridgeHandler, pushRingHandler), callHandler, groupcallHandler, pushRingHandler)
	ariEventHandler := arieventhandler.NewEventHandler(sockHandler, db, cache, reqHandler, notifyHandler, callHandler, confbridgeHandler, channelHandler, bridgeHandler, recordingHandler, externalMediaHandler)

	// run subscribe listener
	if errSubscribe := runSubscribe(sockHandler, ariEventHandler, callHandler, groupcallHandler, confbridgeHandler); errSubscribe != nil {
		return errors.Wrapf(errSubscribe, "could not run subscribe listener correctly")
	}

	// run request listener
	if errListen := runRequestListen(sockHandler, callHandler, confbridgeHandler, channelHandler, recordingHandler, externalMediaHandler, groupcallHandler, outboundConfigHandler, pushRingHandler); errListen != nil {
		return errors.Wrapf(errListen, "could not start request listener correctly")
	}

	return nil
}

// runSubscribe runs the subscribe handler, which receives the ARI events of asterisk-proxy and the events of
// customer-manager, flow-manager and sentinel-manager
func runSubscribe(
	sockHandler sockhandler.SockHandler,
	ariEventHandler arieventhandler.ARIEventHandler,
	callHandler callhandler.CallHandler,
	groupcallHandler groupcallhandler.GroupcallHandler,
	confbridgeHandler confbridgehandler.ConfbridgeHandler,
) error {
	ariEventListenHandler := subscribehandler.NewSubscribeHandler(
		sockHandler,
		commonoutline.QueueNameCallSubscribe,
		ariEventHandler,
		callHandler,
		groupcallHandler,
		confbridgeHandler,
	)

	// run
	if err := ariEventListenHandler.Run(); err != nil {
		return errors.Wrapf(err, "could not run the ari event listen handler correctly")
	}

	return nil
}

// runRequestListen runs the request listen service
func runRequestListen(
	sockHandler sockhandler.SockHandler,
	callHandler callhandler.CallHandler,
	confbridgeHandler confbridgehandler.ConfbridgeHandler,
	channelHandler channelhandler.ChannelHandler,
	recordingHandler recordinghandler.RecordingHandler,
	externalMediaHandler externalmediahandler.ExternalMediaHandler,
	groupcallHandler groupcallhandler.GroupcallHandler,
	outboundConfigHandler outboundconfighandler.OutboundConfigHandler,
	pushRingHandler pushringhandler.PushRingHandler,
) error {
	listenHandler := listenhandler.NewListenHandler(sockHandler, callHandler, confbridgeHandler, channelHandler, recordingHandler, externalMediaHandler, groupcallHandler, outboundConfigHandler, pushRingHandler)

	// run
	if errRun := listenHandler.Run(string(commonoutline.QueueNameCallRequest), string(commonoutline.QueueNameDelay)); errRun != nil {
		return errors.Wrapf(errRun, "could not run the listenhandler correctly")
	}

	return nil
}
