package providerhelperhandler

//go:generate mockgen -package providerhelperhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-ai-manager/models/providerhelper"
	"monorepo/bin-ai-manager/pkg/builderhandler"
	"monorepo/bin-ai-manager/pkg/cachehandler"
)

// ProviderHelperHandler interprets a provider diagnosis report (VOIP-1746). It is stateless: api-manager sends
// the allowlisted view of the report and nothing is stored. One model call is made per request.
type ProviderHelperHandler interface {
	// Interpret explains the report and suggests fixes. The error is always a *VoipbinError the caller can
	// return as is; it never carries the request, the model output or the provider's error text.
	Interpret(ctx context.Context, customerID uuid.UUID, req *providerhelper.InterpretRequest) (*providerhelper.InterpretResponse, error)
	// Status reports whether the helper is usable. The key is read at the time of the call; a key that can
	// not be read is reported as available=false.
	Status(ctx context.Context) *providerhelper.StatusResponse
}

// keyCheckTimeout bounds the key check that runs before anything else, as in the builder.
const keyCheckTimeout = 2 * time.Second

// dailyWindow is the fixed window of the daily counter: 24 hours from the first call.
const dailyWindow = 24 * time.Hour

type providerHelperHandler struct {
	sender builderhandler.Sender
	cache  cachehandler.CacheHandler
	cfg    builderhandler.Config
	opts   builderhandler.Options

	// sem is the per-process concurrency cap. Acquisition never blocks: a full semaphore is an immediate
	// PROVIDER_HELPER_BUSY.
	sem chan struct{}
}

var (
	metricsNamespace = "ai_manager"

	// promProviderHelperTotal counts Interpret results. The label values are fixed strings; neither the
	// customer id nor any report text is ever a label.
	promProviderHelperTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "provider_helper_total",
			Help:      "Total number of provider helper interpretations by result.",
		},
		[]string{"result"},
	)

	promProviderHelperDuration = prometheus.NewHistogram(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "provider_helper_duration_seconds",
			Help:      "Duration of provider helper interpretations.",
			Buckets:   []float64{0.5, 1, 2, 5, 10, 20, 30, 40, 60},
		},
	)
)

func init() {
	prometheus.MustRegister(promProviderHelperTotal, promProviderHelperDuration)
}

// Result label values of ai_manager_provider_helper_total.
const (
	resultOK              = "ok"
	resultDailyLimit      = "daily_limit"
	resultBusy            = "busy"
	resultUnavailable     = "unavailable"
	resultKeyError        = "key_error"
	resultInvalidResponse = "invalid_response"
	resultLLMError        = "llm_error"
	resultTimeout         = "timeout"
	resultInvalidArgument = "invalid_argument"
	resultInternal        = "internal"
)

// RecordPanic counts a request whose handling panicked. It is for the listen handler's recover, which cannot
// see this package's metrics. The panic value is not an argument on purpose: it can carry the input.
func RecordPanic() {
	promProviderHelperTotal.WithLabelValues(resultInternal).Inc()
}

// NewProviderHelperHandler creates the handler. It reuses the builder's model settings, key check, daily limit
// and concurrency cap (its own semaphore of the same size). MaxConcurrent below one is raised to one.
func NewProviderHelperHandler(sender builderhandler.Sender, cache cachehandler.CacheHandler, cfg builderhandler.Config, opts builderhandler.Options) ProviderHelperHandler {
	if opts.MaxConcurrent < 1 {
		opts.MaxConcurrent = 1
	}
	return &providerHelperHandler{
		sender: sender,
		cache:  cache,
		cfg:    cfg,
		opts:   opts,
		sem:    make(chan struct{}, opts.MaxConcurrent),
	}
}

// keyConfigured runs the key check of the options within keyCheckTimeout. A nil function means "not configured".
func (h *providerHelperHandler) keyConfigured(ctx context.Context) (bool, error) {
	if h.opts.KeyConfigured == nil {
		return false, nil
	}
	cctx, cancel := context.WithTimeout(ctx, keyCheckTimeout)
	defer cancel()
	return h.opts.KeyConfigured(cctx)
}
