package streaminghandler

//go:generate mockgen -package streaminghandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"sync"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-tts-manager/internal/ttsconfig"
	"monorepo/bin-tts-manager/models/streaming"
)

// StreamingHandler define
type StreamingHandler interface {
	Run() error

	Start(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		referenceType streaming.ReferenceType,
		referenceID uuid.UUID,
		language string,
		gender streaming.Gender,
		direction streaming.Direction,
	) (*streaming.Streaming, error)
	StartWithID(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		referenceType streaming.ReferenceType,
		referenceID uuid.UUID,
		language string,
		provider string,
		voiceID string,
		direction streaming.Direction,
	) (*streaming.Streaming, error)
	Stop(ctx context.Context, id uuid.UUID) (*streaming.Streaming, error)

	// Release frees the media of a session that has ended and removes its streaming. It does
	// nothing without a streaming or while the websocket is not connected yet.
	Release(ctx context.Context, id uuid.UUID) error

	// ResolveProvider returns the provider that is really used for the request and whether the
	// request was changed (a fallback). The local provider piper is used only for en and es and
	// only when the local endpoint is configured; otherwise it is replaced by elevenlabs, what an
	// empty provider means. Any other provider is returned unchanged.
	ResolveProvider(provider string, language string) (effective string, fellBack bool)

	SayInit(ctx context.Context, id uuid.UUID, messageID uuid.UUID) (*streaming.Streaming, error)
	SayAdd(ctx context.Context, id uuid.UUID, messageID uuid.UUID, text string) error
	SayFlush(ctx context.Context, id uuid.UUID) error
	SayStop(ctx context.Context, id uuid.UUID) error
	SayFinish(ctx context.Context, id uuid.UUID, messageID uuid.UUID) (*streaming.Streaming, error)
}

// list of default external media channel options.
const (
	defaultEncapsulation  = string(cmexternalmedia.EncapsulationNone)
	defaultTransport      = string(cmexternalmedia.TransportWebsocket)
	defaultConnectionType = "server"
)

// Asterisk external media format strings and their corresponding
// WebSocket frame sizes for 20ms of audio.
const (
	formatUlaw   = "ulaw"   // 8kHz 8-bit µ-law (GCP native output)
	formatSlin   = "slin"   // 8kHz 16-bit signed linear PCM (AWS Polly native output)
	formatSlin16 = "slin16" // 16kHz 16-bit signed linear PCM (ElevenLabs native output, and the 16 kHz output of the local Piper sidecar)

	frameSizeUlaw   = 160 // 8000 * 1 * 0.020
	frameSizeSlin   = 320 // 8000 * 2 * 0.020
	frameSizeSlin16 = 640 // 16000 * 2 * 0.020
)

// formatForProvider returns the Asterisk external media format string
// matching the vendor's native audio output.
func formatForProvider(provider string) string {
	switch streaming.VendorName(provider) {
	case streaming.VendorNameGCP:
		return formatUlaw
	case streaming.VendorNameAWS:
		return formatSlin
	case streaming.VendorNameElevenlabs, streaming.VendorNamePiper:
		return formatSlin16
	default:
		// Empty provider defaults to ElevenLabs (see getStreamerByProvider).
		return formatSlin16
	}
}

const (
	variableElevenlabsVoiceID = "voipbin.tts.elevenlabs.voice_id"
	variableGCPVoiceID        = "voipbin.tts.gcp.voice_id"
	variableAWSVoiceID        = "voipbin.tts.aws.voice_id"
)

type streamer interface {
	Init(ctx context.Context, st *streaming.Streaming) (any, error)
	Run(vendorConfig any) error

	SayStop(vendorConfig any) error
	SayAdd(vendorConfig any, text string) error
	SayFlush(vendorConfig any) error
	SayFinish(vendorConfig any) error
}

var (
	metricsNamespace = "tts_manager"

	// streaming_created_total counts new streaming sessions by vendor.
	promStreamingCreatedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_created_total",
			Help:      "Total number of streaming sessions created by vendor.",
		},
		[]string{"vendor"},
	)

	// streaming_ended_total counts ended streaming sessions by vendor.
	promStreamingEndedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_ended_total",
			Help:      "Total number of streaming sessions ended by vendor.",
		},
		[]string{"vendor"},
	)

	// streaming_active tracks currently active streaming sessions by vendor.
	// This resets to 0 on service restart and does not reflect persistent state.
	promStreamingActive = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_active",
			Help:      "Number of currently active streaming sessions by vendor.",
		},
		[]string{"vendor"},
	)

	// streaming_duration_seconds measures the duration of streaming sessions by vendor.
	promStreamingDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_duration_seconds",
			Help:      "Duration of streaming sessions in seconds by vendor.",
			Buckets:   []float64{1, 5, 10, 30, 60, 120, 300},
		},
		[]string{"vendor"},
	)

	// streaming_message_total counts Say messages (SayInit calls).
	promStreamingMessageTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_message_total",
			Help:      "Total number of streaming Say messages initiated.",
		},
	)

	// streaming_error_total counts streaming errors by vendor.
	promStreamingErrorTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_error_total",
			Help:      "Total number of streaming errors by vendor.",
		},
		[]string{"vendor"},
	)

	// provider_fallback_total counts the requests of the local provider that were changed to the
	// default provider (reason: language, no_endpoint).
	promProviderFallbackTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "provider_fallback_total",
			Help:      "Total number of streaming requests that fell back from a local provider to the default provider.",
		},
		[]string{"from", "reason"},
	)

	// streaming_language_total counts streaming sessions by language and gender.
	promStreamingLanguageTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "streaming_language_total",
			Help:      "Total number of streaming sessions by language and gender.",
		},
		[]string{"language", "gender"},
	)
)

func init() {
	prometheus.MustRegister(
		promStreamingCreatedTotal,
		promStreamingEndedTotal,
		promStreamingActive,
		promStreamingDurationSeconds,
		promStreamingMessageTotal,
		promStreamingErrorTotal,
		promStreamingLanguageTotal,
		promProviderFallbackTotal,
		promSayFailureTotal,
	)
	initSayFailureSeries()
}

type streamingHandler struct {
	utilHandler    utilhandler.UtilHandler
	requestHandler requesthandler.RequestHandler
	notifyHandler  notifyhandler.NotifyHandler

	podID string

	mapStreaming map[uuid.UUID]*streaming.Streaming
	muStreaming  sync.Mutex

	elevenlabsHandler streamer
	gcpHandler        streamer
	awsHandler        streamer
	piperHandler      streamer

	// localEndpoint is the base address of the local TTS sidecar (LOCAL_TTS_ENDPOINT); empty means
	// there is no local provider.
	localEndpoint string
}

// NewStreamingHandler define
func NewStreamingHandler(
	reqHandler requesthandler.RequestHandler,
	notifyHandler notifyhandler.NotifyHandler,

	podID string,
	elevenlabsKey ttsconfig.KeyFunc,
	awsCreds ttsconfig.AWSCredentialsFunc,
) StreamingHandler {

	elevenlabsHandler := NewElevenlabsHandler(reqHandler, notifyHandler, elevenlabsKey)
	gcpHandler := NewGCPHandler(reqHandler, notifyHandler)
	awsHandler := NewAWSHandler(reqHandler, notifyHandler, awsCreds)
	localEndpoint := localTTSEndpointFromEnv()
	piperHandler := NewPiperHandler(reqHandler, notifyHandler, localEndpoint)

	return &streamingHandler{
		utilHandler:    utilhandler.NewUtilHandler(),
		requestHandler: reqHandler,
		notifyHandler:  notifyHandler,

		podID: podID,

		mapStreaming: make(map[uuid.UUID]*streaming.Streaming),
		muStreaming:  sync.Mutex{},

		elevenlabsHandler: elevenlabsHandler,
		gcpHandler:        gcpHandler,
		awsHandler:        awsHandler,
		piperHandler:      piperHandler,

		localEndpoint: localEndpoint,
	}
}
