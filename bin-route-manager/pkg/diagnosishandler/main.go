package diagnosishandler

//go:generate mockgen -package diagnosishandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"net"
	"sync"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-route-manager/models/diagnosis"
	"monorepo/bin-route-manager/pkg/cachehandler"
	"monorepo/bin-route-manager/pkg/dbhandler"
	"monorepo/bin-route-manager/pkg/providercallhandler"
	"monorepo/bin-route-manager/pkg/routehandler"
)

// DiagnosisHandler runs the deep diagnosis of a provider. A run is asynchronous: Start returns the running report
// at once and the runner goroutine fills it step by step.
type DiagnosisHandler interface {
	// Start validates the request, takes the lock and the counters, stores a running report and starts the runner.
	// It takes unwrapped arguments: the transport request type is the business of the listenhandler.
	Start(
		ctx context.Context,
		customerID uuid.UUID,
		providerID uuid.UUID,
		scenarios []diagnosis.Scenario,
		destination string,
		source string,
		inboundNumberID uuid.UUID,
		observe bool,
	) (*diagnosis.Diagnosis, error)

	// Get returns a report of the provider. A report of another provider is not found.
	Get(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) (*diagnosis.Diagnosis, error)

	// GetLatest returns the latest report of the provider.
	GetLatest(ctx context.Context, providerID uuid.UUID) (*diagnosis.Diagnosis, error)

	// Wait blocks until every runner has finished its cleanup or ctx is done. The service calls it after the service
	// context was cancelled, so a real call is hung up before the process exits.
	Wait(ctx context.Context)
}

// ipResolver is the lookup the allow list step uses. *net.Resolver satisfies it.
type ipResolver interface {
	LookupIP(ctx context.Context, network, host string) ([]net.IP, error)
}

// timing holds every duration of the runner, so a test can shorten them.
type timing struct {
	deadline time.Duration // the whole run
	cleanup  time.Duration // the fresh context of the cleanup
	stale    time.Duration // a running report without an update this long is shown as lost
	lockTTL  time.Duration

	// minimum remaining budget to start the steps of a scenario
	budgetStatic      time.Duration
	budgetSignal      time.Duration
	budgetInbound     time.Duration
	budgetInviteProbe time.Duration
	budgetRealCall    time.Duration
	budgetObserve     time.Duration
	budgetHistory     time.Duration

	observeWindow time.Duration
	observePoll   time.Duration

	callPoll          time.Duration // poll of the real call
	statsAfterAnswer  time.Duration // statistics are read from this long after the answer
	hangupAfterAnswer time.Duration
	hangupAfterCreate time.Duration
	hangupWait        time.Duration // how long to wait for the hangup after our request
}

var defaultTiming = timing{
	deadline: 420 * time.Second,
	cleanup:  5 * time.Second,
	stale:    8 * time.Minute,
	lockTTL:  480 * time.Second,

	budgetStatic:      5 * time.Second,
	budgetSignal:      40 * time.Second,
	budgetInbound:     45 * time.Second,
	budgetInviteProbe: 40 * time.Second,
	budgetRealCall:    100 * time.Second,
	budgetObserve:     125 * time.Second,
	budgetHistory:     15 * time.Second,

	observeWindow: 120 * time.Second,
	observePoll:   3 * time.Second,

	callPoll:          2 * time.Second,
	statsAfterAnswer:  8 * time.Second,
	hangupAfterAnswer: 60 * time.Second,
	hangupAfterCreate: 90 * time.Second,
	hangupWait:        10 * time.Second,
}

// limits (initial defaults, no measured basis)
const (
	limitPerHour  = 5
	limitWindow   = time.Hour
	maxIPsChecked = 4

	// historyQueryTimeout bounds the RPC to call-manager of the history step.
	historyQueryTimeout = 10 * time.Second
)

type diagnosisHandler struct {
	baseCtx context.Context

	db                  dbhandler.DBHandler
	cache               cachehandler.CacheHandler
	reqHandler          requesthandler.RequestHandler
	providerCallHandler providercallhandler.ProviderCallHandler
	routeHandler        routehandler.RouteHandler

	signalingAddress string
	healthInterval   time.Duration // the interval of the health check loop: the age from which a check is stale follows it
	resolver         ipResolver
	t                timing
	now              func() time.Time

	wg sync.WaitGroup // the runners, for tests and a clean stop
}

var (
	metricsNamespace = "route_manager"

	promDiagnosisTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "diagnosis_total",
			Help:      "Total number of finished provider diagnosis steps groups by scenario and result.",
		},
		[]string{"scenario", "result"},
	)

	promDiagnosisRefusedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "diagnosis_refused_total",
			Help:      "Total number of provider diagnosis requests that were refused, by reason.",
		},
		[]string{"reason"},
	)
)

func init() {
	prometheus.MustRegister(
		promDiagnosisTotal,
		promDiagnosisRefusedTotal,
	)
}

// NewDiagnosisHandler returns a DiagnosisHandler. baseCtx is the context of the service: the runners derive from it,
// so a shutdown stops them. signalingAddress is the optional public signaling address shown in hints. healthInterval is the
// interval of the provider health check loop.
func NewDiagnosisHandler(
	baseCtx context.Context,
	db dbhandler.DBHandler,
	cache cachehandler.CacheHandler,
	reqHandler requesthandler.RequestHandler,
	providerCallHandler providercallhandler.ProviderCallHandler,
	routeHandler routehandler.RouteHandler,
	signalingAddress string,
	healthInterval time.Duration,
) DiagnosisHandler {
	return &diagnosisHandler{
		baseCtx: baseCtx,

		db:                  db,
		cache:               cache,
		reqHandler:          reqHandler,
		providerCallHandler: providerCallHandler,
		routeHandler:        routeHandler,

		signalingAddress: signalingAddress,
		healthInterval:   healthInterval,
		resolver:         net.DefaultResolver,
		t:                defaultTiming,
		now:              time.Now,
	}
}

// healthStaleAfter returns the age from which the last health check of a provider is shown as stale: the larger of a fixed
// minimum and a number of health check intervals, so a longer configured interval does not make every provider stale.
func (h *diagnosisHandler) healthStaleAfter() time.Duration {
	res := healthStaleMin
	if byInterval := h.healthInterval * healthStaleCycles; byInterval > res {
		res = byInterval
	}
	return res
}
