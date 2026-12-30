package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	_ "github.com/go-sql-driver/mysql"
	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	"github.com/spf13/cobra"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	// swagger embed files
	// gin-swagger middleware
	"monorepo/bin-api-manager/gens/openapi_server"
	"monorepo/bin-api-manager/internal/config"
	"monorepo/bin-api-manager/lib/logmask"
	"monorepo/bin-api-manager/lib/middleware"
	"monorepo/bin-api-manager/lib/service"
	"monorepo/bin-api-manager/models/common"
	"monorepo/bin-api-manager/pkg/cachehandler"
	"monorepo/bin-api-manager/pkg/dbhandler"
	"monorepo/bin-api-manager/pkg/pubsubhandler"
	"monorepo/bin-api-manager/pkg/ratelimithandler"
	"monorepo/bin-api-manager/pkg/servicehandler"
	"monorepo/bin-api-manager/pkg/streamhandler"
	"monorepo/bin-api-manager/pkg/subscribehandler"
	"monorepo/bin-api-manager/pkg/websockhandler"
	"monorepo/bin-api-manager/server"
)

const (
	constSSLPrivFilename = "/tmp/ssl_privkey.pem"
	constSSLCertFilename = "/tmp/ssl_cert.pem"

	// on termination the open event streams get this long to end, then this long for their last bytes
	streamStopTimeout = 2 * time.Second
	streamStopGrace   = 200 * time.Millisecond
)

//	@title			VoIPBIN project API
//	@version		3.1.0
//	@description	RESTful API documents for VoIPBIN project.
//	@termsOfService	http://swagger.io/terms/

//	@contact.name	VoIPBIN Project
//	@contact.email	pchero21@gmail.com

// @host	api.voipbin.net
// @BasePath
func main() {
	rootCmd := &cobra.Command{
		Use:   "api-manager",
		Short: "VoIPBIN API Manager - External REST API gateway",
		Long:  "External REST API gateway with JWT authentication, Swagger UI, and microservice orchestration",
		Run:   runDaemon,
	}

	if errBootstrap := config.Bootstrap(rootCmd); errBootstrap != nil {
		logrus.Fatalf("Could not bootstrap config. err: %v", errBootstrap)
	}

	config.LoadGlobalConfig()

	if errPostBootstrap := config.PostBootstrap(); errPostBootstrap != nil {
		logrus.Fatalf("Could not complete post-bootstrap. err: %v", errPostBootstrap)
	}

	if errExecute := rootCmd.Execute(); errExecute != nil {
		logrus.Fatalf("Could not execute command. err: %v", errExecute)
	}
}

func runDaemon(cmd *cobra.Command, args []string) {
	ctx := context.Background()

	log := logrus.WithField("func", "runDaemon")

	cfg := config.Get()

	// connect to database
	sqlDB, err := commondatabasehandler.Connect(cfg.DatabaseDSN)
	if err != nil {
		log.Errorf("Could not access to database. err: %v", err)
		return
	}
	defer commondatabasehandler.Close(sqlDB)

	// connect to cache
	cache := cachehandler.NewHandler(cfg.RedisAddress, cfg.RedisPassword, cfg.RedisDatabase)
	if err := cache.Connect(); err != nil {
		log.Errorf("Could not connect to cache server. err: %v", err)
		return
	}

	// dbhandler
	db := dbhandler.NewHandler(sqlDB, cache)

	// Dedicated Redis client for the customer rate limiter (VOIP-1302
	// §4-1). Deliberately separate from the cachehandler's Redis client:
	// pkg/cachehandler exposes only domain cache methods (no raw client
	// getter, matching the monorepo-wide CacheHandler convention), and
	// rate limiting is not a caching concern. See
	// pkg/ratelimithandler for the local wrapper interface.
	rateLimitRedisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.RedisAddress,
		Password: cfg.RedisPassword,
		DB:       cfg.RedisDatabase,
	})
	defer func() {
		if errClose := rateLimitRedisClient.Close(); errClose != nil {
			log.Errorf("Could not close rate limiter Redis client. err: %v", errClose)
		}
	}()
	rateLimiter := ratelimithandler.NewHandler(rateLimitRedisClient)

	// connect to rabbitmq
	sockHandler := sockhandler.NewSockHandler(sock.TypeRabbitMQ, cfg.RabbitMQAddress)
	sockHandler.Connect()

	stopStreams := run(ctx, sockHandler, db, cache, rateLimiter)

	// Wait for termination signal
	chSigs := make(chan os.Signal, 1)
	signal.Notify(chSigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)

	sig := <-chSigs
	log.Infof("Terminating api-manager. sig: %v", sig)

	stopCtx, cancel := context.WithTimeout(ctx, streamStopTimeout)
	defer cancel()
	stopStreams(stopCtx)
}

func run(
	ctx context.Context,
	sockHandler sockhandler.SockHandler,
	db dbhandler.DBHandler,
	cache cachehandler.CacheHandler,
	rateLimiter ratelimithandler.RateLimiter,
) func(context.Context) {
	log := logrus.WithField("func", "run")

	cfg := config.Get()

	// create handlers
	requestHandler := requesthandler.NewRequestHandler(sockHandler, "api_manager")
	pubsubBroker := pubsubhandler.NewBrokerHandler()
	streamHandler := streamhandler.NewStreamHandler(requestHandler)

	// per-pod subscribe queue name -- constructed here (before websockHandler) so it can be
	// shared with websockhandler's scopeRefCount for dynamic AMQP bind/unbind (VOIP-1258 §9).
	queueNamePod := fmt.Sprintf("%s-%s", commonoutline.QueueNameAPISubscribe, uuid.Must(uuid.NewV4()))

	websockHandler := websockhandler.NewWebsockHandler(requestHandler, streamHandler, sockHandler, pubsubBroker, queueNamePod)
	serviceHandler, err := servicehandler.NewServiceHandler(ctx, requestHandler, db, cache, websockHandler, cfg.GCPProjectID, cfg.GCPBucketName, cfg.JWTKey, cfg.PublicBaseURL)
	if err != nil {
		log.Fatalf("Could not create service handler. err: %v", err)
	}

	go runSubscribe(sockHandler, requestHandler, pubsubBroker, queueNamePod)
	go runListenHTTP(serviceHandler, rateLimiter) //nolint:contextcheck // request contexts come from the gin request; this goroutine has no lifecycle ctx

	// ends the open event streams before the process exits
	return func(stopCtx context.Context) {
		serviceHandler.PoppyStreamShutdown(stopCtx)
		time.Sleep(streamStopGrace)
	}
}

func runSubscribe(
	sockHandler sockhandler.SockHandler,
	reqHandler requesthandler.RequestHandler,
	pubHandler pubsubhandler.PubHandler,
	queueNamePod string,
) {
	log := logrus.WithFields(logrus.Fields{
		"func": "runSubscribe",
	})

	subHandler := subscribehandler.NewSubscribeHandler(
		sockHandler,
		reqHandler,
		queueNamePod,
		pubHandler,
	)

	if errRun := subHandler.Run(); errRun != nil {
		log.Errorf("Could not run the subscribe handler. err: %v", errRun)
		return
	}
}

func runListenHTTP(serviceHandler servicehandler.ServiceHandler, rateLimiter ratelimithandler.RateLimiter) {
	log := logrus.WithFields(logrus.Fields{
		"func": "runListenHTTP",
	})

	app := newRouter(serviceHandler, rateLimiter)

	logrus.Debug("Starting the api service.")
	if errAppRun := server.NewHTTPServer(":443", app.Handler()).ListenAndServeTLS(constSSLCertFilename, constSSLPrivFilename); errAppRun != nil {
		log.Errorf("The api service ended with error. err: %v", errAppRun)
	}
}

// newRouter returns the router of the API with every route registered.
func newRouter(serviceHandler servicehandler.ServiceHandler, rateLimiter ratelimithandler.RateLimiter) *gin.Engine {
	// Same log format as gin.Default() (Logger + Recovery) via
	// logmask.Middlewares, except the access logger skips the provisioning
	// paths: their token query parameter is a short-lived SIP credential-fetch
	// secret and must never reach stdout. Both sinks also mask accesskey and
	// token values (see below).
	// The public handler (lib/service.GetProvisioningExtension) emits its own
	// structured log line to preserve observability for the skipped paths.
	app := gin.New()
	// The access logger and the recovery dump print the raw request query and
	// the Cookie header, which can carry the accesskey or the JWT
	// (lib/middleware/authenticate.go reads both from the query and cookies).
	// logmask masks their values in both sinks (VOIP-1568).
	app.Use(logmask.Middlewares(
		[]string{
			"/provisioning/extension", "/v1.0/provisioning/extension",
			// MCP server OAuth vendor callback relay: the query string
			// carries the vendor's one-time authorization `code` and
			// our `state` token (design
			// docs/plans/2026-09-12-mcp-server-oauth-support-design.md
			// §12) -- must never reach stdout. /start and /complete
			// pass their equivalents in the JSON body (never logged by
			// gin's access logger regardless), but are skipped too for
			// defense-in-depth and consistency with the design doc.
			"/mcpservers/oauth/callback", "/v1.0/mcpservers/oauth/callback",
			"/v1.0/mcpservers/oauth/start", "/v1.0/mcpservers/oauth/complete",
		},
		nil, nil,
	)...)
	app.Use(middleware.RequestID()) // NEW — tag every request with a correlation ID first.
	app.NoRoute(server.NoRoute())   // Emit the canonical error envelope for unrouted paths.

	// Use Cloudflare's CF-Connecting-IP header to get the real client IP.
	// This is required because the service runs behind Cloudflare (L7 proxy) + GKE L4 LB.
	// TrustedPlatform takes priority over TrustedProxies in Gin's ClientIP().
	// SetTrustedProxies(nil) is a safety fallback: if CF header is absent (direct access
	// bypassing Cloudflare), c.ClientIP() returns the connection IP instead of trusting XFF.
	app.TrustedPlatform = "CF-Connecting-IP"
	_ = app.SetTrustedProxies(nil)

	// documents
	app.Static("/docs", "docsdev/build/html")
	app.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
	app.GET("/redoc/*any", func(c *gin.Context) {
		c.File("gens/openapi_redoc/api.html")
	})
	app.GET("/openapi.json", func(c *gin.Context) {
		c.File("gens/openapi_redoc/openapi.json")
	})

	// CORS setting
	// CORS for every origin, without credentials (cookies). Browser clients send the
	// token in the Authorization header or the query string. Preflight requests are
	// cached for 12 hours.
	app.Use(cors.New(cors.Config{
		AllowOrigins:     []string{"*"},
		AllowMethods:     []string{"POST", "GET", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "X-Requested-With", "Content-Type", "Accept", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: false,
		MaxAge:           12 * time.Hour,
	}))

	// inject servicehandler
	app.Use(func(c *gin.Context) {
		c.Set(common.OBJServiceHandler, serviceHandler)
		c.Next()
	})

	cfg := config.Get()

	// Public (unauthenticated) SIP softphone provisioning. Registered after
	// the global servicehandler-injection app.Use above, which already covers
	// this group — do not add a duplicate injection middleware here.
	provisioning := app.Group("/provisioning")
	provisioning.Use(middleware.RateLimit("provisioning_public", cfg.RateLimitProvisioningPublicRPS, cfg.RateLimitProvisioningPublicBurst))
	provisioning.GET("/extension", service.GetProvisioningExtension)

	appServer := server.NewServer(serviceHandler)

	// Public (unauthenticated) MCP server OAuth vendor callback relay.
	// GET /mcpservers/oauth/callback is the redirect_uri registered with
	// the vendors' OAuth apps -- the vendor's authorization server
	// redirects the user's browser here, unauthenticated, after consent
	// (design docs/plans/2026-09-12-mcp-server-oauth-support-design.md
	// §7a Layer 1, §10). It is registered in its own rate-limit group,
	// same public-with-token-security pattern as /provisioning/extension
	// and /auth/password-reset above.
	mcpOAuth := app.Group("/mcpservers/oauth")
	mcpOAuth.Use(middleware.RateLimit("mcp_oauth_public", cfg.RateLimitMcpOAuthPublicRPS, cfg.RateLimitMcpOAuthPublicBurst))
	mcpOAuth.GET("/callback", func(c *gin.Context) {
		var codePtr *string
		if code := c.Query("code"); code != "" {
			codePtr = &code
		}
		appServer.GetMcpserversOauthCallback(c, openapi_server.GetMcpserversOauthCallbackParams{
			Code:  codePtr,
			State: c.Query("state"),
		})
	})

	// Public (unauthenticated) Poppy issuer routes. Both route groups share one
	// per-IP rate limiter instance.
	poppyPublicServer := server.NewPoppyPublicServer(serviceHandler)
	poppyPublicServer.RegisterRoutes(app, middleware.RateLimit("poppy_public", cfg.RateLimitPoppyPublicRPS, cfg.RateLimitPoppyPublicBurst))
	poppyPublicServer.RegisterSignInRoutes(app, middleware.RateLimit("poppy_sign_in", cfg.RateLimitPoppyPublicRPS, cfg.RateLimitPoppyPublicBurst))
	// The public Poppy document route, which a proxy of the customer domain fetches, has a limiter of its own.
	poppyPublicServer.RegisterDocumentRoutes(app, middleware.RateLimit("poppy_documents", cfg.RateLimitPoppyDocumentsRPS, cfg.RateLimitPoppyDocumentsBurst))
	// The six Poppy conversation routes share one per-IP limiter of their own.
	poppyPublicServer.RegisterConversationRoutes(app, middleware.RateLimit("poppy_conversation", cfg.RateLimitPoppyConversationRPS, cfg.RateLimitPoppyConversationBurst))

	// register basic services
	app.GET("/ping", service.GetPing)
	auth := app.Group("/auth")
	auth.Use(middleware.RateLimit("auth_public", cfg.RateLimitAuthPublicRPS, cfg.RateLimitAuthPublicBurst))
	auth.POST("/login", service.PostLogin)
	auth.POST("/password-forgot", service.PostPasswordForgot)
	auth.GET("/password-reset", service.GetPasswordReset)
	auth.POST("/password-reset", service.PostPasswordReset)
	auth.POST("/signup", service.PostCustomerSignup)
	auth.GET("/email-verify", service.GetCustomerEmailVerify)
	auth.POST("/email-verify", service.PostCustomerEmailVerify)
	auth.POST("/email-verify-resend", service.PostCustomerEmailVerifyResend)
	auth.POST("/boot", service.PostBoot)
	// Authenticated auth routes (require middleware). This group's order
	// (Authenticate -> EnforceAccountStatus) is unchanged by VOIP-1302 and
	// deliberately does NOT include CustomerRateLimit -- customer-tier
	// rate limiting is scoped to the v1.0 group only (design doc §3/§4-14).
	// Keeping this order intact preserves the existing behavior that a
	// frozen account cannot call POST /auth/delegate.
	authProtected := app.Group("/auth")
	authProtected.Use(middleware.RateLimit("auth_protected", cfg.RateLimitAuthProtectedRPS, cfg.RateLimitAuthProtectedBurst))
	authProtected.Use(middleware.Authenticate())
	authProtected.Use(middleware.EnforceAccountStatus())
	authProtected.POST("/unregister", service.PostAuthUnregister)
	authProtected.DELETE("/unregister", service.DeleteAuthUnregister)
	authProtected.POST("/delegate", service.PostDelegate)
	// Direct token refresh. Deliberately on authProtected, not the public auth
	// group: it copies the resource assignment out of the presented token, so
	// it must have one. DirectResourceScope is registered on v1.0 only and does
	// not apply here, which is intended -- this route has no path parameter.
	authProtected.POST("/boot/refresh", service.PostBootRefresh)

	customerRateLimitConfig := middleware.CustomerRateLimitConfig{
		CustomerRPS:   cfg.RateLimitCustomerV1RPS,
		CustomerBurst: cfg.RateLimitCustomerV1Burst,
		DirectRPS:     cfg.RateLimitCustomerV1DirectRPS,
		DirectBurst:   cfg.RateLimitCustomerV1DirectBurst,
		DelegateRPS:   cfg.RateLimitCustomerV1DelegateRPS,
		DelegateBurst: cfg.RateLimitCustomerV1DelegateBurst,
		RedisTimeout:  time.Duration(cfg.RateLimitCustomerRedisTimeoutMs) * time.Millisecond,
	}

	v1 := app.Group("v1.0")
	v1.Use(middleware.RateLimit("v1", cfg.RateLimitV1RPS, cfg.RateLimitV1Burst))
	// Order is deliberate (VOIP-1302 §4-6): Authenticate() populates
	// auth_identity, CustomerRateLimit consumes it and can reject before
	// the frozen-account check runs -- saving a CustomerRawSelfGet RPC on
	// requests that are about to be rate-limited anyway. This ordering is
	// unique to the v1.0 group; authProtected keeps the original order.
	v1.Use(middleware.Authenticate())
	v1.Use(middleware.CustomerRateLimit(rateLimiter, customerRateLimitConfig))
	v1.Use(middleware.EnforceAccountStatus())
	// Must be registered BEFORE RegisterHandlersWithOptions below: gin
	// snapshots the group's handler chain at route-registration time, so a
	// Use() after it applies to nothing and fails silently.
	v1.Use(middleware.DirectResourceScope())
	openapi_server.RegisterHandlersWithOptions(v1, appServer, openapi_server.GinServerOptions{
		ErrorHandler: server.BindingErrorHandler,
	})

	// // inject servicehandler
	// app.Use(func(c *gin.Context) {
	// 	c.Set(common.OBJServiceHandler, serviceHandler)
	// 	c.Next()
	// })

	// // apply api router
	// api.ApplyRoutes(app)

	return app
}
