package interprethandler

//go:generate mockgen -package interprethandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"regexp"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/dbhandler"
	"monorepo/bin-interpret-manager/pkg/translatehandler"
)

// InterpretHandler is the interface of the interpretation orchestration.
//
// It takes and returns domain values only. The wire DTOs stay in pkg/listenhandler.
type InterpretHandler interface {
	// Create starts the interpretation session of one call (the API and interpret_start). It returns the
	// progressing session. The session touches only its own call. opts.Direction (in, out or both, empty is out)
	// tells which voice flows of the call run, and a both session uses two slots of the limit.
	Create(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, callID uuid.UUID, opts interpret.Options) (*interpret.Interpret, error)
	// CreateForConfbridge creates the sessions of a connect that is just being set up: the origin session
	// (call_id = originCallID) from originOpts and the peer session (bound to the answering call later)
	// from peerOpts. A nil options pointer creates no session for that side, both nil returns an empty
	// list. The sessions are returned in the status they have after the first promotion attempt. The direction of
	// the options of a side is the direction of its row, so one origin row with the direction both replaces the two
	// rows of an origin and a peer side. An
	// invalid option or a missing translation key never fails: a failed session is returned instead.
	CreateForConfbridge(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, confbridgeID uuid.UUID, originCallID uuid.UUID, originOpts *interpret.Options, peerOpts *interpret.Options) ([]*interpret.Interpret, error)
	// Get returns the session.
	Get(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	// List returns the sessions.
	List(ctx context.Context, size uint64, token string, filters map[interpret.Field]any) ([]*interpret.Interpret, error)
	// Stop ends the session with the reason api_stop.
	Stop(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	// StopByCall ends the session of the call with the reason flow_stop.
	StopByCall(ctx context.Context, callID uuid.UUID) (*interpret.Interpret, error)
	// StopByConfbridge ends every active session of the confbridge with the reason flow_stop and returns
	// them. A confbridge without a session returns an empty list.
	StopByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error)
	// Delete soft deletes the ended session and its utterances.
	Delete(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	// UtteranceList returns the utterances of the session.
	UtteranceList(ctx context.Context, interpretID uuid.UUID, size uint64, token string) ([]*utterance.Utterance, error)

	// EventCMCallProgressing handles call_progressing of call-manager.
	EventCMCallProgressing(ctx context.Context, c *cmcall.Call) error
	// EventCMCallHangup handles call_hangup of call-manager.
	EventCMCallHangup(ctx context.Context, c *cmcall.Call) error
	// EventCMConfbridgeJoined handles confbridge_joined of call-manager.
	EventCMConfbridgeJoined(ctx context.Context, e *cmconfbridge.EventConfbridgeJoined) error
	// EventCMConfbridgeLeaved handles confbridge_leaved of call-manager.
	EventCMConfbridgeLeaved(ctx context.Context, e *cmconfbridge.EventConfbridgeLeaved) error
	// EventCMConfbridgeTerminated handles confbridge_terminated of call-manager.
	EventCMConfbridgeTerminated(ctx context.Context, c *cmconfbridge.Confbridge) error
	// EventTMTranscriptCreated handles transcript_created of transcribe-manager.
	EventTMTranscriptCreated(ctx context.Context, t *tmtranscript.Transcript) error
	// EventTMSpeechStarted handles transcribe_speech_started of transcribe-manager.
	EventTMSpeechStarted(ctx context.Context, s *tmstreaming.Speech) error
	// EventTMSpeechEnded handles transcribe_speech_ended of transcribe-manager.
	EventTMSpeechEnded(ctx context.Context, s *tmstreaming.Speech) error
	// EventTMTranscribeDone handles transcribe_done of transcribe-manager.
	EventTMTranscribeDone(ctx context.Context, t *tmtranscribe.Transcribe) error
	// EventTMStreamingStopped handles streaming_stopped of transcribe-manager.
	EventTMStreamingStopped(ctx context.Context, s *tmstreaming.Streaming) error
	// EventCUCustomerDeleted handles customer_deleted of customer-manager.
	EventCUCustomerDeleted(ctx context.Context, c *cucustomer.Customer) error

	// Run starts the reaper loop. It returns when the context is done.
	Run(ctx context.Context)
}

// list of the tuning values
const (
	// rotationAge is how long a transcribe stream lives before it is replaced. The Google v1 streaming
	// API ends a stream after about 5 minutes without notice.
	rotationAge = 240 * time.Second
	// rotationRetry is the lease of a rotation and the retry interval after a failure.
	rotationRetry = 15 * time.Second
	// rotationGiveUp is the age of the active transcribe at which a session whose rotation keeps failing ends.
	rotationGiveUp = 290 * time.Second
	// rotationOverlap is the time between the start of the successor and the switch of the final transcripts (H).
	rotationOverlap = 3 * time.Second
	// rotationRetireDelay is the time after H that the old transcribe is kept to receive its late finals.
	rotationRetireDelay = 5 * time.Second

	pendingTimeout = 120 * time.Second // an initiating session older than this ends with start_failed
	stuckTimeout   = 150 * time.Second // a starting or ending session not touched for this long is taken over
	reapInterval   = 10 * time.Second
	reconcileEvery = 3 // reconcile the progressing sessions every N reaper ticks
	sweepInterval  = 5 * time.Minute
	sweepOrphanAge = 10 * time.Minute
	maxFailures    = 5                // consecutive utterance failures that end the session
	maxQueueDelay  = 20 * time.Second // queued audio above this discards the new utterance
	playStartDelay = 400 * time.Millisecond
	maxTTSChars    = 5000
	lockWait       = 10 * time.Second
	lockPoll       = 100 * time.Millisecond

	echoSimilarity = 0.8

	defaultAttenuationDB = 12
	minAttenuationDB     = 6
	maxAttenuationDB     = 40
	// deleteDivisor silences the original voice: a divisor of 10000 is -80 dB.
	deleteDivisor = 10000.0

	charsPerSecondAlpha = 14.0
	charsPerSecondCJK   = 5.0
)

// reVoice is the allowed shape of a voice id.
var reVoice = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)

// supportedProviders are the realtime streaming TTS providers. The empty provider is the default of tts-manager.
// piper is the local provider (en and es only); tts-manager replaces it for another language.
var supportedProviders = map[string]bool{"": true, "elevenlabs": true, "gcp": true, "aws": true, "piper": true}

// supportedSTTProviders are the realtime streaming STT providers. The empty provider is the default
// order of transcribe-manager. moonshine is the local provider (en and es only); transcribe-manager
// goes on to its default order for another language.
var supportedSTTProviders = map[string]bool{"": true, "gcp": true, "aws": true, "moonshine": true}

var (
	metricsNamespace = commonoutline.GetMetricNameSpace(commonoutline.ServiceNameInterpretManager)

	promSessionTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricsNamespace, Name: "interpret_session_total", Help: "Total number of ended interpretation sessions by result.",
	}, []string{"result"})
	promSessionActive = prometheus.NewGauge(prometheus.GaugeOpts{
		Namespace: metricsNamespace, Name: "interpret_session_active", Help: "Number of progressing interpretation sessions started by this process.",
	})
	promUtteranceTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: metricsNamespace, Name: "interpret_utterance_total", Help: "Total number of utterances by result.",
	}, []string{"result"})
	promLatency = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: metricsNamespace, Name: "interpret_latency_seconds", Help: "Latency of the interpretation by stage.",
		Buckets: []float64{0.25, 0.5, 1, 1.5, 2, 3, 4, 6, 10},
	}, []string{"stage"})
	promEchoDropped = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricsNamespace, Name: "interpret_echo_dropped_total", Help: "Total number of transcripts dropped by the echo filter.",
	})
	promStoreError = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricsNamespace, Name: "interpret_store_error_total", Help: "Total number of utterances that could not be stored.",
	})
	promOutOfOrder = prometheus.NewCounter(prometheus.CounterOpts{
		Namespace: metricsNamespace, Name: "interpret_out_of_order_total", Help: "Total number of utterances said while an earlier one of the direction was still translating.",
	})
)

func init() {
	prometheus.MustRegister(
		promSessionTotal,
		promSessionActive,
		promUtteranceTotal,
		promLatency,
		promEchoDropped,
		promStoreError,
		promOutOfOrder,
	)
}

type interpretHandler struct {
	reqHandler       requesthandler.RequestHandler
	notifyHandler    notifyhandler.NotifyHandler
	utilHandler      utilhandler.UtilHandler
	db               dbhandler.DBHandler
	cache            cachehandler.CacheHandler
	translateHandler translatehandler.TranslateHandler

	maxSessions   int
	keyConfigured func() bool
	now           func() time.Time
}

// NewInterpretHandler creates the InterpretHandler.
func NewInterpretHandler(
	reqHandler requesthandler.RequestHandler,
	notifyHandler notifyhandler.NotifyHandler,
	db dbhandler.DBHandler,
	cache cachehandler.CacheHandler,
	translateHandler translatehandler.TranslateHandler,
	maxSessions int,
	keyConfigured func() bool,
) InterpretHandler {
	return &interpretHandler{
		reqHandler:       reqHandler,
		notifyHandler:    notifyHandler,
		utilHandler:      utilhandler.NewUtilHandler(),
		db:               db,
		cache:            cache,
		translateHandler: translateHandler,

		maxSessions:   maxSessions,
		keyConfigured: keyConfigured,
		now:           time.Now,
	}
}

// typed errors. The domain is the service name so that the API edge can map them.
func errInvalid(reason string, message string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameInterpretManager, reason, message)
}

func errNotFound(reason string, message string) error {
	return cerrors.NotFound(commonoutline.ServiceNameInterpretManager, reason, message)
}

func errPrecondition(reason string, message string) error {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameInterpretManager, reason, message)
}

func errConflict(reason string, message string) error {
	return cerrors.AlreadyExists(commonoutline.ServiceNameInterpretManager, reason, message)
}

func errExhausted(reason string, message string) error {
	return cerrors.ResourceExhausted(commonoutline.ServiceNameInterpretManager, reason, message)
}

func errUnavailable(reason string, message string) error {
	return cerrors.Unavailable(commonoutline.ServiceNameInterpretManager, reason, message)
}
