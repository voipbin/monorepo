package transcribehandler

//go:generate mockgen -package transcribehandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"golang.org/x/text/language"

	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/pkg/dbhandler"
	"monorepo/bin-transcribe-manager/pkg/streaminghandler"
	"monorepo/bin-transcribe-manager/pkg/transcripthandler"
)

// TranscribeHandler is interface for service handle
type TranscribeHandler interface {
	Delete(ctx context.Context, id uuid.UUID) (*transcribe.Transcribe, error)
	Get(ctx context.Context, id uuid.UUID) (*transcribe.Transcribe, error)
	GetByReferenceIDAndLanguage(ctx context.Context, referenceID uuid.UUID, language string) (*transcribe.Transcribe, error)
	List(ctx context.Context, size uint64, token string, filters map[transcribe.Field]any) ([]*transcribe.Transcribe, error)

	HealthCheck(ctx context.Context, id uuid.UUID, retryCount int)

	Start(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		onEndFlowID uuid.UUID,
		referenceType transcribe.ReferenceType,
		referenceID uuid.UUID,
		language string,
		direction transcribe.Direction,
		provider transcribe.Provider,
		async bool,
	) (*transcribe.Transcribe, error)
	RunRecordingSweep(ctx context.Context)
	Stop(ctx context.Context, id uuid.UUID) (*transcribe.Transcribe, error)

	EventCUCustomerDeleted(ctx context.Context, cu *cucustomer.Customer) error
	EventCMCallHangup(ctx context.Context, c *cmcall.Call) error
	EventCMConfbridgeTerminated(ctx context.Context, c *cmconfbridge.Confbridge) error
}

// transcribeHandler structure for service handle
type transcribeHandler struct {
	utilHandler   utilhandler.UtilHandler
	reqHandler    requesthandler.RequestHandler
	db            dbhandler.DBHandler
	notifyHandler notifyhandler.NotifyHandler

	hostID            uuid.UUID
	transcriptHandler transcripthandler.TranscriptHandler
	streamingHandler  streaminghandler.StreamingHandler

	recordingSlots chan struct{} // one entry for each running recording transcription
}

// prometheus
var (
	metricsNamespace = "transcribe_manager"

	promNumberCreateTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "transcribe_create_total",
			Help:      "Total number of created transcribe type.",
		},
		[]string{"type"},
	)
)

// List of default variables
const (
	defaultHealthMaxRetryCount = 2
	defaultHealthDelay         = 10000 // 10 seconds

	// defaultStopRescheduleMaxRetryCount bounds how many times
	// health.go's stopOrReschedule will requeue itself after Stop() keeps
	// failing with the one specific retryable error
	// (reasonStreamingStopFailed). It is independent of
	// defaultHealthMaxRetryCount, which only gates how long the
	// reference-liveness loop runs before HealthCheck ever reaches
	// stopOrReschedule. This bound exists purely so a persistent stop
	// failure (e.g. call-manager unreachable indefinitely) eventually stops
	// rescheduling instead of retrying forever.
	defaultStopRescheduleMaxRetryCount = defaultHealthMaxRetryCount + 5
)

const (
	variableTranscribeID        = "voipbin.transcribe.id"
	variableTranscribeLanguage  = "voipbin.transcribe.language"
	variableTranscribeDirection = "voipbin.transcribe.direction"
)

func init() {
	prometheus.MustRegister(
		promNumberCreateTotal,
	)
}

// NewTranscribeHandler returns new service handler
func NewTranscribeHandler(
	reqHandler requesthandler.RequestHandler,
	db dbhandler.DBHandler,
	notifyHandler notifyhandler.NotifyHandler,
	transcriptHandler transcripthandler.TranscriptHandler,
	streamingHandler streaminghandler.StreamingHandler,
	hostID uuid.UUID,
) TranscribeHandler {
	h := &transcribeHandler{
		utilHandler:   utilhandler.NewUtilHandler(),
		reqHandler:    reqHandler,
		db:            db,
		notifyHandler: notifyHandler,

		hostID:            hostID,
		transcriptHandler: transcriptHandler,
		streamingHandler:  streamingHandler,

		recordingSlots: make(chan struct{}, recordingMaxConcurrent),
	}

	return h
}

// getBCP47LanguageCode returns BCP47 type of language code
func getBCP47LanguageCode(lang string) string {
	res := language.BCP47.Make(lang)

	if res.String() == "und" {
		// failed. use the default
		return "en-US"
	}

	return res.String()
}
