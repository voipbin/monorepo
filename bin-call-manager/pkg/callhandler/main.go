package callhandler

//go:generate mockgen -package callhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"net"
	"strings"
	"time"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/netguard"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	smcontainer "monorepo/bin-sentinel-manager/models/container"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	"github.com/prometheus/client_golang/prometheus"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/bridge"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/common"
	"monorepo/bin-call-manager/models/dialroutestat"
	"monorepo/bin-call-manager/models/dialspec"
	"monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/models/groupcall"
	outboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	"monorepo/bin-call-manager/models/recording"
	"monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-call-manager/pkg/bridgehandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/connecthandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/externalmediahandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/outboundconfighandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
	"monorepo/bin-call-manager/pkg/recordinghandler"
	"monorepo/bin-call-manager/pkg/streamrelay"
)

// CallHandler is interface for service handle
type CallHandler interface {
	// SetConnectHandler sets the handler which releases the caller of a connect whose legs have all ended.
	SetConnectHandler(connectHandler connecthandler.ConnectHandler)

	ARIChannelDestroyed(ctx context.Context, cn *channel.Channel) error
	ARIChannelDtmfReceived(ctx context.Context, cn *channel.Channel, digit string, duration int, pressed *time.Time) error
	ARIChannelLeftBridge(ctx context.Context, cn *channel.Channel, br *bridge.Bridge) error
	ARIChannelStateChange(ctx context.Context, cn *channel.Channel) error
	ARIPlaybackFinished(ctx context.Context, cn *channel.Channel, e *ari.PlaybackFinished) error
	ARIStasisStart(ctx context.Context, cn *channel.Channel) error

	HealthCheck(ctx context.Context, id uuid.UUID, retryCount int)

	DialPreview(ctx context.Context, providerID uuid.UUID, destination string) (*dialspec.DialSpec, error)
	DialrouteStats(ctx context.Context, ids []uuid.UUID, start, end time.Time) (*dialroutestat.Stats, error)
	RTPStats(ctx context.Context, callID uuid.UUID) (*rtpstat.Stats, error)

	DigitsGet(ctx context.Context, id uuid.UUID) (string, error)
	DigitsSet(ctx context.Context, id uuid.UUID, digits string) error

	List(ctx context.Context, size uint64, token string, filters map[call.Field]any) ([]*call.Call, error)
	Get(ctx context.Context, id uuid.UUID) (*call.Call, error)
	Delete(ctx context.Context, id uuid.UUID) (*call.Call, error)
	UpdateStatus(ctx context.Context, id uuid.UUID, status call.Status) (*call.Call, error)
	UpdateRecordingID(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) (*call.Call, error)
	UnsetRecordingID(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) error
	UpdateConfbridgeID(ctx context.Context, id uuid.UUID, confbridgeID uuid.UUID) (*call.Call, error)

	CreateCallsOutgoing(
		ctx context.Context,
		customerID uuid.UUID,
		flowID uuid.UUID,
		masterCallID uuid.UUID,
		source commonaddress.Address,
		destinations []commonaddress.Address,
		earlyExecution bool,
		connect bool,
		anonymous string,
		metadata map[string]interface{},
		variables map[string]string,
		dialTimeout int,
	) ([]*call.Call, []*groupcall.Groupcall, error)
	CreateCallOutgoing(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		activeflowID uuid.UUID,
		masterCallID uuid.UUID,
		groupcallID uuid.UUID,
		source commonaddress.Address,
		destination commonaddress.Address,
		earlyExecution bool,
		connect bool,
		anonymous string,
		metadata map[string]interface{},
		variables map[string]string,
		dialTimeout int,
	) (*call.Call, error)
	AddParticipant(ctx context.Context, id uuid.UUID, destination commonaddress.Address) (*groupcall.Groupcall, error)
	Start(ctx context.Context, cn *channel.Channel) error
	Hangup(ctx context.Context, cn *channel.Channel) (*call.Call, error)
	HangingUp(ctx context.Context, id uuid.UUID, reason call.HangupReason) (*call.Call, error)

	Play(ctx context.Context, callID uuid.UUID, runNext bool, urls []string) error
	RecordingStart(
		ctx context.Context,
		id uuid.UUID,
		format recording.Format,
		endOfSilence int,
		endOfKey string,
		duration int,
		onEndFlowID uuid.UUID,
	) (*call.Call, error)
	RecordingStop(ctx context.Context, id uuid.UUID) (*call.Call, error)
	Talk(ctx context.Context, callID uuid.UUID, runNext bool, text string, language string, provider string, voiceID string) error
	MediaStop(ctx context.Context, callID uuid.UUID) error
	HoldOn(ctx context.Context, id uuid.UUID) error
	HoldOff(ctx context.Context, id uuid.UUID) error
	MOHOn(ctx context.Context, id uuid.UUID) error
	MOHOff(ctx context.Context, id uuid.UUID) error
	MuteOn(ctx context.Context, id uuid.UUID, direction call.MuteDirection) error
	MuteOff(ctx context.Context, id uuid.UUID, direction call.MuteDirection) error
	VolumeSet(ctx context.Context, id uuid.UUID, rxGain float64) error
	VolumeSetJoin(ctx context.Context, id uuid.UUID, rxGain float64) error
	SilenceOn(ctx context.Context, id uuid.UUID) error
	SilenceOff(ctx context.Context, id uuid.UUID) error

	ActionNext(ctx context.Context, c *call.Call) error
	ActionNextForce(ctx context.Context, c *call.Call, targetActionID uuid.UUID) error
	ActionTimeout(ctx context.Context, callID uuid.UUID, a *fmaction.Action) error

	ChainedCallIDAdd(ctx context.Context, id, chainedCallID uuid.UUID) (*call.Call, error)
	ChainedCallIDRemove(ctx context.Context, id, chainedCallID uuid.UUID) (*call.Call, error)
	TransferMarkSet(ctx context.Context, id uuid.UUID, mark call.TransferMark) (*call.Call, error)

	RecoveryStart(ctx context.Context, asteriskID string) error

	ExternalMediaStart(
		ctx context.Context,
		id uuid.UUID,
		externalMediaID uuid.UUID,
		externalHost string,
		encapsulation externalmedia.Encapsulation,
		transport externalmedia.Transport,
		transportData string,
		connectionType string,
		format string,
		directionListen externalmedia.Direction,
		directionSpeak externalmedia.Direction,
	) (*call.Call, error)
	ExternalMediaStop(ctx context.Context, id uuid.UUID, externalMediaID uuid.UUID) (*call.Call, error)
	EventCUCustomerDeleted(ctx context.Context, cu *cucustomer.Customer) error
	EventCUCustomerFrozen(ctx context.Context, cu *cucustomer.Customer) error
	EventFMActiveflowUpdated(ctx context.Context, a *fmactiveflow.Activeflow) error
	EventSMContainerDied(ctx context.Context, c *smcontainer.Event) error

	ValidateDestination(ctx context.Context, customerID uuid.UUID, config *outboundconfig.OutboundConfig, destination commonaddress.Address) bool
}

// callHandler structure for service handle
type callHandler struct {
	utilHandler           utilhandler.UtilHandler
	reqHandler            requesthandler.RequestHandler
	db                    dbhandler.DBHandler
	notifyHandler         notifyhandler.NotifyHandler
	confbridgeHandler     confbridgehandler.ConfbridgeHandler
	channelHandler        channelhandler.ChannelHandler
	bridgeHandler         bridgehandler.BridgeHandler
	recordingHandler      recordinghandler.RecordingHandler
	externalMediaHandler  externalmediahandler.ExternalMediaHandler
	groupcallHandler      groupcallhandler.GroupcallHandler
	recoveryHandler       RecoveryHandler
	outboundConfigHandler outboundconfighandler.OutboundConfigHandler
	pushRingHandler       pushringhandler.PushRingHandler
	connectHandler        connecthandler.ConnectHandler // nil: no connect is released early

	// dialrouteStatsLimiter bounds the concurrent DialrouteStats queries of this process. nil means no limit.
	dialrouteStatsLimiter chan struct{}

	// mediaStreamDialCustomer and mediaStreamDialAsterisk are the media_stream_start (push,
	// VOIP-1750) dial steps, factored out as fields so tests can substitute a fast, hermetic
	// fake instead of a real network dial. Production code always gets streamrelay.DialCustomer
	// / streamrelay.DialAsterisk from NewCallHandler.
	mediaStreamDialCustomer func(ctx context.Context, rawURL string) (*websocket.Conn, error)
	mediaStreamDialAsterisk func(ctx context.Context, mediaURI string) (*websocket.Conn, error)

	urlChecker   playURLChecker    // checks the urls of a play. nil uses the production checker.
	hostResolver netguard.Resolver // resolves the external host of a flow. nil uses net.DefaultResolver.
}

// contextType
type contextType string

// List of contextType types.
const (
	contextTypeConference contextType = "conf"
	contextTypeCall       contextType = "call"
)

// List of default variables
const (
	defaultDialTimeout         = 60      // default outgoing dial timeout
	defaultTimeoutCallDuration = 3600000 // default call duration timeout. 1h

	defaultHealthMaxRetryCount = 2
	defaultHealthDelay         = 10000 // 10 seconds

	defaultRecoveryChannelLimit = uint64(10000) // default limit of channels for recovery
)

// list of variables
const (
	variableCallID = "voipbin.call.id"

	variableCallSourceName       = "voipbin.call.source.name"
	variableCallSourceDetail     = "voipbin.call.source.detail"
	variableCallSourceTarget     = "voipbin.call.source.target"
	variableCallSourceTargetName = "voipbin.call.source.target_name"
	variableCallSourceType       = "voipbin.call.source.type"

	variableCallDestinationName       = "voipbin.call.destination.name"
	variableCallDestinationDetail     = "voipbin.call.destination.detail"
	variableCallDestinationTarget     = "voipbin.call.destination.target"
	variableCallDestinationTargetName = "voipbin.call.destination.target_name"
	variableCallDestinationType       = "voipbin.call.destination.type"

	variableCallDirection    = "voipbin.call.direction"
	variableCallMasterCallID = "voipbin.call.master_call_id"
	variableCallDigits       = "voipbin.call.digits" // digit
)

const (
	channelVariableRecoveryFromDisplay  = "PJSIP_RECOVERY_FROM_DISPLAY"
	channelVariableRecoveryFromURI      = "PJSIP_RECOVERY_FROM_URI"
	channelVariableRecoveryFromTag      = "PJSIP_RECOVERY_FROM_TAG"
	channelVariableRecoveryToDisplay    = "PJSIP_RECOVERY_TO_DISPLAY"
	channelVariableRecoveryToURI        = "PJSIP_RECOVERY_TO_URI"
	channelVariableRecoveryToTag        = "PJSIP_RECOVERY_TO_TAG"
	channelVariableRecoveryCallID       = "PJSIP_RECOVERY_CALL-ID"
	channelVariableRecoveryCSeq         = "PJSIP_RECOVERY_CSEQ"
	channelVariableRecoveryRoutes       = "PJSIP_RECOVERY_ROUTES"
	channelVariableRecoveryRecordRoutes = "PJSIP_RECOVERY_RECORD-ROUTES"
	channelVariableRecoveryRequestURI   = "PJSIP_RECOVERY_REQUEST_URI"
)

var (
	metricsNamespace = commonoutline.GetMetricNameSpace(common.Servicename)

	promCallCreateTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "call_create_total",
			Help:      "Total number of created call direction with type.",
		},
		[]string{"direction", "type"},
	)

	promCallHangupTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "call_hangup_total",
			Help:      "Total number of hungup call direction with type and reason.",
		},
		[]string{"direction", "type", "reason"},
	)

	promCallActionTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "call_action_total",
			Help:      "Total number of executed actions.",
		},
		[]string{"type"},
	)

	promCallActionProcessTime = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "call_action_process_time",
			Help:      "Process time of action execution",
			Buckets: []float64{
				50, 100, 500, 1000, 3000,
			},
		},
		[]string{"type"},
	)

	promConferenceLeaveTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "conference_leave_total",
			Help:      "Total number of leaved calls from the conference with type.",
		},
		[]string{"type"},
	)

	// call_duration_seconds measures total call duration from creation to hangup.
	promCallDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: metricsNamespace,
			Name:      "call_duration_seconds",
			Help:      "Duration of calls in seconds from creation to hangup.",
			Buckets:   []float64{1, 5, 10, 30, 60, 300, 600, 1800, 3600},
		},
		[]string{"direction", "type"},
	)

	// promCallOutboundWhitelistRejectedTotal counts outbound PSTN calls rejected by destination whitelist.
	promCallOutboundWhitelistRejectedTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "call_outbound_whitelist_rejected_total",
			Help:      "Total outbound PSTN calls rejected by destination whitelist.",
		},
		[]string{"destination_country"},
	)

	// promMediaStreamPushTotal counts the outcome of a media_stream_start (push) setup
	// (VOIP-1750). It is an aggregate metric; the per-call reason lives in the call-manager
	// log only, because a customer must never see why their own push target failed.
	promMediaStreamPushTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: metricsNamespace,
			Name:      "media_stream_push_total",
			Help:      "Total number of media_stream_start (push) setups by result.",
		},
		[]string{"result"},
	)
)

func init() {
	prometheus.MustRegister(
		promCallCreateTotal,
		promCallHangupTotal,
		promCallActionTotal,
		promCallActionProcessTime,
		promConferenceLeaveTotal,
		promCallDurationSeconds,
		promCallOutboundWhitelistRejectedTotal,
		promMediaStreamPushTotal,
	)
}

// NewCallHandler returns new service handler
func NewCallHandler(
	requestHandler requesthandler.RequestHandler,
	notifyHandler notifyhandler.NotifyHandler,
	db dbhandler.DBHandler,
	confbridgeHandler confbridgehandler.ConfbridgeHandler,
	channelHandler channelhandler.ChannelHandler,
	bridgeHandler bridgehandler.BridgeHandler,
	recordingHandler recordinghandler.RecordingHandler,
	externalMediaHandler externalmediahandler.ExternalMediaHandler,
	groupcallHandler groupcallhandler.GroupcallHandler,
	recoveryHandler RecoveryHandler,
	outboundConfigHandler outboundconfighandler.OutboundConfigHandler,
	pushRingHandler pushringhandler.PushRingHandler,
) CallHandler {

	h := &callHandler{
		utilHandler:           utilhandler.NewUtilHandler(),
		reqHandler:            requestHandler,
		notifyHandler:         notifyHandler,
		db:                    db,
		confbridgeHandler:     confbridgeHandler,
		channelHandler:        channelHandler,
		bridgeHandler:         bridgeHandler,
		recordingHandler:      recordingHandler,
		externalMediaHandler:  externalMediaHandler,
		groupcallHandler:      groupcallHandler,
		recoveryHandler:       recoveryHandler,
		outboundConfigHandler: outboundConfigHandler,
		pushRingHandler:       pushRingHandler,

		dialrouteStatsLimiter: newDialrouteStatsLimiter(),

		urlChecker:   newPlayChecker(),
		hostResolver: net.DefaultResolver,

		mediaStreamDialCustomer: streamrelay.DialCustomer,
		mediaStreamDialAsterisk: streamrelay.DialAsterisk,
	}

	return h
}

// getContextType returns CONTEXT's type
func getContextType(message interface{}) contextType {
	if message == nil {
		return contextTypeCall
	}

	tmp := strings.Split(message.(string), "-")[0]
	switch tmp {
	case string(contextTypeConference):
		return contextTypeConference
	default:
		return contextTypeCall
	}
}
