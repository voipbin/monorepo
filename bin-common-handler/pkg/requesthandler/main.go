package requesthandler

//go:generate mockgen -package requesthandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"
	"encoding/json"
	"time"

	"monorepo/bin-common-handler/pkg/circuitbreakerhandler"

	cmari "monorepo/bin-call-manager/models/ari"
	cmbridge "monorepo/bin-call-manager/models/bridge"
	cmcall "monorepo/bin-call-manager/models/call"
	cmchannel "monorepo/bin-call-manager/models/channel"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmdialroutestat "monorepo/bin-call-manager/models/dialroutestat"
	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	cmoutboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	cmpushring "monorepo/bin-call-manager/models/pushring"
	cmrecording "monorepo/bin-call-manager/models/recording"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	ememail "monorepo/bin-email-manager/models/email"

	bmaccount "monorepo/bin-billing-manager/models/account"
	bmbilling "monorepo/bin-billing-manager/models/billing"
	cacampaign "monorepo/bin-campaign-manager/models/campaign"
	cacampaigncall "monorepo/bin-campaign-manager/models/campaigncall"
	caoutplan "monorepo/bin-campaign-manager/models/outplan"
	csaccesskey "monorepo/bin-customer-manager/models/accesskey"
	cscustomer "monorepo/bin-customer-manager/models/customer"

	amai "monorepo/bin-ai-manager/models/ai"
	amaiaudit "monorepo/bin-ai-manager/models/aiaudit"
	amaicall "monorepo/bin-ai-manager/models/aicall"
	amaiprompthistory "monorepo/bin-ai-manager/models/aiprompthistory"
	amaipromptproposal "monorepo/bin-ai-manager/models/aipromptproposal"
	amanalysis "monorepo/bin-ai-manager/models/analysis"
	ambuilder "monorepo/bin-ai-manager/models/builder"
	amflowbuilder "monorepo/bin-ai-manager/models/flowbuilder"
	ammcpserver "monorepo/bin-ai-manager/models/mcpserver"
	ammessage "monorepo/bin-ai-manager/models/message"
	amparticipant "monorepo/bin-ai-manager/models/participant"
	amproviderhelper "monorepo/bin-ai-manager/models/providerhelper"
	amsummary "monorepo/bin-ai-manager/models/summary"
	amteam "monorepo/bin-ai-manager/models/team"
	amtool "monorepo/bin-ai-manager/models/tool"
	commonaddress "monorepo/bin-common-handler/models/address"

	"monorepo/bin-common-handler/models/service"

	dmdirect "monorepo/bin-direct-manager/models/direct"

	cfconference "monorepo/bin-conference-manager/models/conference"
	cfconferencecall "monorepo/bin-conference-manager/models/conferencecall"

	cmcasenote "monorepo/bin-contact-manager/models/casenote"
	cmcontact "monorepo/bin-contact-manager/models/contact"
	cmcontactstar "monorepo/bin-contact-manager/models/contactstar"
	cmkase "monorepo/bin-contact-manager/models/kase"

	cvaccount "monorepo/bin-conversation-manager/models/account"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmedia "monorepo/bin-conversation-manager/models/media"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"

	fmaction "monorepo/bin-flow-manager/models/action"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	fmflow "monorepo/bin-flow-manager/models/flow"
	fmvariable "monorepo/bin-flow-manager/models/variable"

	hmhook "monorepo/bin-hook-manager/models/hook"
	mmmessage "monorepo/bin-message-manager/models/message"
	nmavailablenumber "monorepo/bin-number-manager/models/availablenumber"
	nmnumber "monorepo/bin-number-manager/models/number"
	nmprovider "monorepo/bin-number-manager/models/provider"

	interpret "monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	omoutdial "monorepo/bin-outdial-manager/models/outdial"
	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"
	pmmessage "monorepo/bin-pipecat-manager/models/message"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
	pmdevice "monorepo/bin-push-manager/models/device"
	pmnotification "monorepo/bin-push-manager/models/notification"
	pmsettings "monorepo/bin-push-manager/models/settings"
	qmqueue "monorepo/bin-queue-manager/models/queue"
	qmqueuecall "monorepo/bin-queue-manager/models/queuecall"

	rmastcontact "monorepo/bin-registrar-manager/models/astcontact"
	rmcustomerdomain "monorepo/bin-registrar-manager/models/customerdomain"
	rmextension "monorepo/bin-registrar-manager/models/extension"
	rmsipauth "monorepo/bin-registrar-manager/models/sipauth"
	rmtrunk "monorepo/bin-registrar-manager/models/trunk"

	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
	rmprovider "monorepo/bin-route-manager/models/provider"
	rmprovidercall "monorepo/bin-route-manager/models/providercall"
	rmroute "monorepo/bin-route-manager/models/route"

	smexecution "monorepo/bin-schedule-manager/models/execution"
	smschedule "monorepo/bin-schedule-manager/models/schedule"

	smaccount "monorepo/bin-storage-manager/models/account"
	smbucketfile "monorepo/bin-storage-manager/models/bucketfile"
	smcompressfile "monorepo/bin-storage-manager/models/compressfile"
	smfile "monorepo/bin-storage-manager/models/file"
	smrecordingpeak "monorepo/bin-storage-manager/models/recordingpeak"

	tmtag "monorepo/bin-tag-manager/models/tag"

	tmanalysis "monorepo/bin-timeline-manager/models/analysis"
	tmcorrelation "monorepo/bin-timeline-manager/models/correlation"
	tmevent "monorepo/bin-timeline-manager/models/event"
	tmpeerevent "monorepo/bin-timeline-manager/models/peerevent"
	tmsipmessage "monorepo/bin-timeline-manager/models/sipmessage"

	tkchat "monorepo/bin-talk-manager/models/chat"
	talkmessage "monorepo/bin-talk-manager/models/message"
	talkparticipant "monorepo/bin-talk-manager/models/participant"
	tkpin "monorepo/bin-talk-manager/models/pin"

	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	tmtransfer "monorepo/bin-transfer-manager/models/transfer"

	pmpoppy "monorepo/bin-poppy-manager/models/poppy"
	pmsignin "monorepo/bin-poppy-manager/models/signin"
	wcmessage "monorepo/bin-webchat-manager/models/message"
	wcpoppy "monorepo/bin-webchat-manager/models/poppy"
	wcsession "monorepo/bin-webchat-manager/models/session"
	wcsignin "monorepo/bin-webchat-manager/models/signin"
	wcwidget "monorepo/bin-webchat-manager/models/widget"

	tmspeaking "monorepo/bin-tts-manager/models/speaking"
	tmstreaming "monorepo/bin-tts-manager/models/streaming"
	tmtts "monorepo/bin-tts-manager/models/tts"

	rmquery "monorepo/bin-rag-manager/models/query"
	rmrag "monorepo/bin-rag-manager/models/rag"

	wmwebhook "monorepo/bin-webhook-manager/models/webhook"

	amagent "monorepo/bin-agent-manager/models/agent"

	uuid "github.com/gofrs/uuid"
	"github.com/prometheus/client_golang/prometheus"

	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
)

// contents type
var (
	ContentTypeNone = ""
	ContentTypeText = "text/plain"
	ContentTypeJSON = "application/json"
)

// group asterisk id
var (
	AsteriskIDCall       = "call"       // asterisk-call
	AsteriskIDConference = "conference" // asterisk-conference
)

const requestTimeoutDefault int = 3000   // default request timeout(3 sec)
const requestTimeoutLong int = 30000     // long request timeout(30 sec) for operations involving external fetches (e.g., GCS + merge)
const requestTimeoutKamailio int = 10000 // kamailio RPC timeout(10 sec) — exceeds 5s SIP UDP read deadline

// requestTimeoutToolExecute is the timeout of the ai-manager tool_execute RPC. It has to outlast
// ai-manager's own bound on one tool call (mcp_tool_call_timeout_seconds, default 10 sec, plus the
// session close and the message writes), or the caller reports a failure while ai-manager is still
// running the tool and stores its result after the answer. The callers of the pipecat-manager
// /tools endpoint in bin-pipecat-manager/scripts/pipecat (tools.py, team_flow.py) wait longer
// still (20 sec). The 5 sec left over by a 10 sec MCP call covers the two message writes around
// it, which are not bounded by the MCP timeout, so keep mcp_tool_call_timeout_seconds at 10 or
// below, or raise all three limits together.
const requestTimeoutToolExecute int = 15000 // ai-manager tool execution timeout(15 sec)

// RequestTimeoutSummary is the timeout for AI summary generate/regenerate. The
// request is synchronous and waits for transcript fetch + LLM summarization, so
// it needs far more than the default. Exported so the create call site (in
// bin-api-manager) and the regenerate RPC share a single source of truth.
const RequestTimeoutSummary int = 50000 // ai summary generate/regenerate timeout(50 sec)

// delay units
const (
	DelayNow    int = 0
	DelaySecond int = 1000
	DelayMinute int = DelaySecond * 60
	DelayHour   int = DelayMinute * 60
)

// default stasis application name.
// normally, we don't need to use this, because proxy will set this automatically.
// but, some of Asterisk ARI required application name. this is for that.
const defaultAstStasisApp = "voipbin"

// list of prometheus metrics
var (
	promRequestProcessTime *prometheus.HistogramVec
	promEventCount         *prometheus.CounterVec
)

func initPrometheus(namespace string) {

	promRequestProcessTime = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "request_process_time",
			Help:      "Process time of send/receiv requests",
			Buckets: []float64{
				50, 100, 500, 1000, 3000,
			},
		},
		[]string{"target", "resource", "method"},
	)

	promEventCount = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "event_publish_total",
			Help:      "Total number of published event with event_type.",
		},
		[]string{"event_type"},
	)

	prometheus.MustRegister(
		promRequestProcessTime,
		promEventCount,
	)
}

// RequestHandler intreface for ARI request handler
type RequestHandler interface {

	// send
	SendRequest(ctx context.Context, queue commonoutline.QueueName, uri string, method sock.RequestMethod, timeout int, delay int, dataType string, data json.RawMessage) (*sock.Response, error)

	// ai-manager ai
	AIV1AIModelList(ctx context.Context) ([]amai.ModelInfo, error)
	AIV1AIGet(ctx context.Context, aiID uuid.UUID) (*amai.AI, error)
	AIV1AIList(ctx context.Context, pageToken string, pageSize uint64, filters map[amai.Field]any) ([]amai.AI, error)
	AIV1AICreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		aiType amai.Type,
		engineModel amai.EngineModel,
		parameter map[string]any,
		engineKey string,
		engineBaseURL string,
		engineBaseKey *string,
		ragID uuid.UUID,
		initPrompt string,
		ttsType amai.TTSType,
		ttsVoiceID string,
		sttType amai.STTType,
		sttLanguage string,
		toolNames []amtool.ToolName,
		mcpServerIDs *[]uuid.UUID,
		autoAICallAuditEnabled bool,
	) (*amai.AI, error)
	AIV1BuilderChat(ctx context.Context, customerID uuid.UUID, req *ambuilder.ChatRequest) (*ambuilder.ChatResponse, error)
	AIV1BuilderStatus(ctx context.Context) (*ambuilder.StatusResponse, error)
	AIV1ProviderHelperInterpret(ctx context.Context, customerID uuid.UUID, req *amproviderhelper.InterpretRequest) (*amproviderhelper.InterpretResponse, error)
	AIV1ProviderHelperStatus(ctx context.Context) (*amproviderhelper.StatusResponse, error)
	AIV1FlowBuilderChat(ctx context.Context, customerID uuid.UUID, req *amflowbuilder.ChatRequest) (*amflowbuilder.ChatResponse, error)
	AIV1AIDelete(ctx context.Context, aiID uuid.UUID) (*amai.AI, error)
	AIV1AIActivateInsight(ctx context.Context, aiID uuid.UUID) (*amai.AI, error)
	AIV1AIDirectHashRegenerate(ctx context.Context, aiID uuid.UUID) (*amai.AI, error)
	AIV1AIUpdate(
		ctx context.Context,
		aiID uuid.UUID,
		name string,
		detail string,
		aiType amai.Type,
		engineModel amai.EngineModel,
		parameter map[string]any,
		engineKey *string,
		engineBaseURL string,
		engineBaseKey *string,
		ragID uuid.UUID,
		initPrompt string,
		ttsType amai.TTSType,
		ttsVoiceID string,
		sttType amai.STTType,
		sttLanguage string,
		toolNames []amtool.ToolName,
		mcpServerIDs *[]uuid.UUID,
		autoAICallAuditEnabled bool,
	) (*amai.AI, error)

	// ai-manager prompt histories
	AIV1AIPromptHistoryList(ctx context.Context, aiID uuid.UUID, pageToken string, pageSize uint64) ([]amaiprompthistory.AIPromptHistory, error)
	AIV1AIPromptHistoryGet(ctx context.Context, aiID uuid.UUID, historyID uuid.UUID) (*amaiprompthistory.AIPromptHistory, error)

	// ai-manager team
	AIV1TeamGet(ctx context.Context, teamID uuid.UUID) (*amteam.Team, error)
	AIV1TeamList(ctx context.Context, pageToken string, pageSize uint64, filters map[amteam.Field]any) ([]amteam.Team, error)
	AIV1TeamCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		startMemberID uuid.UUID,
		members []amteam.Member,
		parameter map[string]any,
	) (*amteam.Team, error)
	AIV1TeamDelete(ctx context.Context, teamID uuid.UUID) (*amteam.Team, error)
	AIV1TeamDirectHashRegenerate(ctx context.Context, teamID uuid.UUID) (*amteam.Team, error)
	AIV1TeamUpdate(
		ctx context.Context,
		teamID uuid.UUID,
		name *string,
		detail *string,
		startMemberID *uuid.UUID,
		members *[]amteam.Member,
		parameter *map[string]any,
	) (*amteam.Team, error)

	// ai-manager tools
	AIV1ToolList(ctx context.Context) ([]amtool.Tool, error)

	// ai-manager aicall
	AIV1AIcallStart(ctx context.Context, id uuid.UUID, assistanceType amaicall.AssistanceType, assistanceID uuid.UUID, activeflowID uuid.UUID, referenceType amaicall.ReferenceType, referenceID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallList(ctx context.Context, pageToken string, pageSize uint64, filters map[amaicall.Field]any) ([]amaicall.AIcall, error)
	AIV1AIcallGet(ctx context.Context, aicallID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallGetSkipCache(ctx context.Context, aicallID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallDelete(ctx context.Context, aicallID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallTerminate(ctx context.Context, aicallID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallListen(ctx context.Context, aicallID uuid.UUID) (*amaicall.AIcall, error)
	AIV1AIcallTerminateWithDelay(ctx context.Context, aicallID uuid.UUID, delay int) error
	AIV1AIcallToolExecute(
		ctx context.Context,
		aicallID uuid.UUID,
		toolID string,
		toolType ammessage.ToolType,
		function *ammessage.FunctionCall,
		pipecatcallID uuid.UUID,
	) (map[string]any, error)

	// AIV1AIcallToolList returns the given AIcall's MCP-derived tools ONLY
	// (design docs/plans/2026-09-29-mcp-tool-exposure-pr-b2-design.md §2.1,
	// B12) -- never VoIPBin's built-in tool set. bin-pipecat-manager's
	// runner.go calls this to supplement its own built-in resolution
	// (toolHandler.GetByNames); it must not repeat it.
	AIV1AIcallToolList(ctx context.Context, aicallID uuid.UUID) ([]amtool.Tool, error)

	// ai-manager message
	AIV1MessageGetsByAIcallID(ctx context.Context, aicallID uuid.UUID, pageToken string, pageSize uint64, filters map[ammessage.Field]any) ([]ammessage.Message, error)
	AIV1MessageSend(
		ctx context.Context,
		aicallID uuid.UUID,
		role ammessage.Role,
		content string,
		runImmediately bool,
		audioResponse bool,
		timeout int,
	) (*ammessage.Message, error)
	// AIV1MessageDraftDecision approves or rejects an SMS, email or call draft card (VOIP-1704, VOIP-1710, VOIP-1717).
	AIV1MessageDraftDecision(ctx context.Context, aicallID uuid.UUID, draftID uuid.UUID, decision ammessage.DraftDecision) (*ammessage.Message, error)
	AIV1MessageGet(ctx context.Context, messageID uuid.UUID) (*ammessage.Message, error)
	AIV1MessageDelete(ctx context.Context, messageID uuid.UUID) (*ammessage.Message, error)

	// ai-manager participant
	AIV1AIcallParticipantList(ctx context.Context, aicallID uuid.UUID, pageToken string, pageSize uint64) ([]*amparticipant.WebhookMessage, error)
	AIV1AIParticipantList(ctx context.Context, aiID uuid.UUID, pageToken string, pageSize uint64) ([]*amparticipant.WebhookMessage, error)

	// ai-manager service
	AIV1ServiceTypeAIcallStart(
		ctx context.Context,
		assistanceType amaicall.AssistanceType,
		assistanceID uuid.UUID,
		activeflowID uuid.UUID,
		referenceType amaicall.ReferenceType,
		referenceID uuid.UUID,
		durationSec int,
		requestTimeout int,
	) (*service.Service, error)
	AIV1ServiceTypeSummaryStart(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		onEndFlowID uuid.UUID,
		referenceType amsummary.ReferenceType,
		referenceID uuid.UUID,
		language string,
		requestTimeout int,
	) (*service.Service, error)
	AIV1ServiceTypeTaskStart(ctx context.Context, assistanceType amaicall.AssistanceType, assistanceID uuid.UUID, activeflowID uuid.UUID) (*service.Service, error)
	AIV1ServiceTypeAnalysisRun(ctx context.Context, req *amanalysis.Request, requestTimeout int) (*amanalysis.Response, error)

	// ai-manager summary
	AIV1SummaryList(ctx context.Context, pageToken string, pageSize uint64, filters map[amsummary.Field]any) ([]amsummary.Summary, error)
	AIV1SummaryCreate(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		onEndFlowID uuid.UUID,
		referenceType amsummary.ReferenceType,
		referenceID uuid.UUID,
		language string,
		timeout int,
	) (*amsummary.Summary, error)
	AIV1SummaryGet(ctx context.Context, summaryID uuid.UUID) (*amsummary.Summary, error)
	AIV1SummaryDelete(ctx context.Context, aiID uuid.UUID) (*amsummary.Summary, error)
	AIV1SummaryRegenerate(ctx context.Context, summaryID uuid.UUID, language string) (*amsummary.Summary, error)

	// ai-manager aiaudit
	AIV1AIAuditCreate(ctx context.Context, customerID uuid.UUID, aicallID uuid.UUID, language string) ([]*amaiaudit.AIAudit, error)
	AIV1AIAuditCreateWithDelay(ctx context.Context, customerID uuid.UUID, aicallID uuid.UUID, language string, delay int) error
	AIV1AIAuditList(ctx context.Context, pageToken string, pageSize uint64, filters map[amaiaudit.Field]any) ([]*amaiaudit.AIAudit, error)
	AIV1AIAuditGet(ctx context.Context, id uuid.UUID) (*amaiaudit.AIAudit, error)
	AIV1AIAuditDelete(ctx context.Context, id uuid.UUID) (*amaiaudit.AIAudit, error)

	// ai-manager mcpserver
	AIV1McpServerList(ctx context.Context, pageToken string, pageSize uint64, filters map[ammcpserver.Field]any) ([]*ammcpserver.McpServer, error)
	AIV1McpServerGet(ctx context.Context, id uuid.UUID) (*ammcpserver.McpServer, error)
	AIV1McpServerCreate(ctx context.Context, customerID uuid.UUID, name string, detail string, url string, authType ammcpserver.AuthType, apiKeyHeader string, secret string) (*ammcpserver.McpServer, error)
	AIV1McpServerUpdate(ctx context.Context, id uuid.UUID, name *string, detail *string, url *string, status *ammcpserver.Status, authType *ammcpserver.AuthType, apiKeyHeader *string, secret *string) (*ammcpserver.McpServer, error)
	AIV1McpServerDelete(ctx context.Context, id uuid.UUID) (*ammcpserver.McpServer, error)

	// ai-manager mcpserver oauth
	AIV1McpOAuthStart(ctx context.Context, customerID uuid.UUID, vendor string, mcpServerID *uuid.UUID) (authorizeURL string, linkToken string, err error)
	AIV1McpOAuthCallback(ctx context.Context, state string) (bool, error)
	AIV1McpOAuthComplete(ctx context.Context, customerID uuid.UUID, state string, code string) (*ammcpserver.McpServer, error)

	// ai-manager aipromptproposal
	AIV1AIPromptProposalCreate(ctx context.Context, customerID uuid.UUID, aiID uuid.UUID, auditIDs []uuid.UUID, language string) (*amaipromptproposal.AIPromptProposal, error)
	AIV1AIPromptProposalList(ctx context.Context, pageToken string, pageSize uint64, filters map[amaipromptproposal.Field]any) ([]*amaipromptproposal.AIPromptProposal, error)
	AIV1AIPromptProposalGet(ctx context.Context, id uuid.UUID) (*amaipromptproposal.AIPromptProposal, error)
	AIV1AIPromptProposalAccept(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*amaipromptproposal.AIPromptProposal, error)
	AIV1AIPromptProposalReject(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*amaipromptproposal.AIPromptProposal, error)
	AIV1AIPromptProposalDelete(ctx context.Context, id uuid.UUID) (*amaipromptproposal.AIPromptProposal, error)

	// asterisk AMI
	AstAMIRedirect(ctx context.Context, asteriskID, channelID, context, exten, priority string) error

	// asterisk bridges
	AstBridgeAddChannel(ctx context.Context, asteriskID, bridgeID, channelID, role string, absorbDTMF, mute bool) error
	AstBridgeCreate(ctx context.Context, asteriskID, bridgeID, bridgeName string, bridgeType []cmbridge.Type) error
	AstBridgeDelete(ctx context.Context, asteriskID, bridgeID string) error
	AstBridgeGet(ctx context.Context, asteriskID, bridgeID string) (*cmbridge.Bridge, error)
	AstBridgePlay(
		ctx context.Context,
		asteriskID string,
		bridgeID string,
		medias []string,
		language string,
		offsetms int,
		skipms int,
		playbackID string,
	) (*cmari.Playback, error)
	AstBridgeRemoveChannel(ctx context.Context, asteriskID, bridgeID, channelID string) error
	AstBridgeRecord(ctx context.Context, asteriskID string, bridgeID string, filename string, format string, duration int, silence int, beep bool, endKey string, ifExists string) error

	// asterisk channels
	AstChannelAnswer(ctx context.Context, asteriskID, channelID string) error
	AstChannelContinue(ctx context.Context, asteriskID, channelID, context, ext string, pri int, label string) error
	AstChannelCreate(ctx context.Context, asteriskID, channelID, appArgs, endpoint, otherChannelID, originator, formats string, variables map[string]string) (*cmchannel.Channel, error)
	AstChannelCreateSnoop(ctx context.Context, asteriskID, channelID, snoopID, appArgs string, spy, whisper cmchannel.SnoopDirection) (*cmchannel.Channel, error)
	AstChannelDial(ctx context.Context, asteriskID, channelID, caller string, timeout int) error
	AstChannelDTMF(ctx context.Context, asteriskID, channelID string, digit string, duration, before, between, after int) error
	AstChannelExternalMedia(ctx context.Context, asteriskID string, channelID string, externalHost string, encapsulation string, transport string, transportData string, connectionType string, format string, direction string, data string, variables map[string]string) (*cmchannel.Channel, error)
	AstChannelGet(ctx context.Context, asteriskID, channelID string) (*cmchannel.Channel, error)
	AstChannelHangup(ctx context.Context, asteriskID, channelID string, code cmari.ChannelCause, delay int) error
	AstChannelHoldOn(ctx context.Context, asteriskID string, channelID string) error
	AstChannelHoldOff(ctx context.Context, asteriskID string, channelID string) error
	AstChannelMusicOnHoldOn(ctx context.Context, asteriskID string, channelID string) error
	AstChannelMusicOnHoldOff(ctx context.Context, asteriskID string, channelID string) error
	AstChannelMuteOn(ctx context.Context, asteriskID string, channelID string, direction string) error
	AstChannelMuteOff(ctx context.Context, asteriskID string, channelID string, direction string) error
	AstChannelPlay(
		ctx context.Context,
		asteriskID string,
		channelID string,
		medias []string,
		language string,
		offsetms int,
		skipms int,
		playbackID string,
	) (*cmari.Playback, error)
	AstChannelRecord(ctx context.Context, asteriskID string, channelID string, filename string, format string, duration int, silence int, beep bool, endKey string, ifExists string) error
	AstChannelRing(ctx context.Context, asteriskID string, channelID string) error
	AstChannelSilenceOn(ctx context.Context, asteriskID string, channelID string) error
	AstChannelSilenceOff(ctx context.Context, asteriskID string, channelID string) error
	AstChannelVariableGet(ctx context.Context, asteriskID, channelID, variable string) (string, error)
	AstChannelVariableSet(ctx context.Context, asteriskID, channelID, variable, value string) error

	// asterisk playbacks
	AstPlaybackStop(ctx context.Context, asteriskID string, playabckID string) error

	// asterisk recordings
	AstRecordingStop(ctx context.Context, asteriskID, recordingName string) error
	AstRecordingPause(ctx context.Context, asteriskID, recordingName string) error
	AstRecordingUnpause(ctx context.Context, asteriskID, recordingName string) error
	AstRecordingMute(ctx context.Context, asteriskID, recordingName string) error
	AstRecordingUnmute(ctx context.Context, asteriskID, recordingName string) error

	// asterisk proxy
	AstProxyRecordingFileMove(ctx context.Context, asteriskID string, filenames []string, timeout int) error

	// RTPEngine
	RTPEngineV1CommandsSend(ctx context.Context, rtpengineID string, command map[string]interface{}) (map[string]interface{}, error)

	// kamailio-proxy
	KamailioV1ProviderHealthCheck(ctx context.Context, hostname string) (*KamailioProviderHealthResult, error)
	KamailioV1ProviderOptionsDiagnose(ctx context.Context, hostname string, count int, timeoutMS int) (*KamailioOptionsDiagnoseResult, error)
	KamailioV1ProviderInviteProbe(ctx context.Context, req *KamailioInviteProbeRequest) (*KamailioInviteProbeResult, error)
	KamailioV1ProviderPSTNAllowed(ctx context.Context, ip string) (bool, error)

	// agent-manager agent
	AgentV1AgentCreate(
		ctx context.Context,
		timeout int,
		customerID uuid.UUID,
		username string,
		password string,
		name string,
		detail string,
		ringMethod amagent.RingMethod,
		permission amagent.Permission,
		tagIDs []uuid.UUID,
		addresses []commonaddress.Address,
	) (*amagent.Agent, error)
	AgentV1AgentGet(ctx context.Context, agentID uuid.UUID) (*amagent.Agent, error)
	AgentV1AgentGetByCustomerIDAndAddress(ctx context.Context, timeout int, customerID uuid.UUID, addr commonaddress.Address) (*amagent.Agent, error)
	AgentV1AgentList(ctx context.Context, pageToken string, pageSize uint64, filters map[amagent.Field]any) ([]amagent.Agent, error)
	AgentV1AgentDelete(ctx context.Context, id uuid.UUID) (*amagent.Agent, error)
	AgentV1AgentUpdate(ctx context.Context, id uuid.UUID, name *string, detail *string, ringMethod *amagent.RingMethod) (*amagent.Agent, error)
	AgentV1AgentUpdateAddresses(ctx context.Context, id uuid.UUID, addresses []commonaddress.Address) (*amagent.Agent, error)
	AgentV1AgentUpdatePassword(ctx context.Context, timeout int, id uuid.UUID, password string) (*amagent.Agent, error)
	AgentV1AgentUpdatePermission(ctx context.Context, id uuid.UUID, permission amagent.Permission) (*amagent.Agent, error)
	AgentV1AgentUpdateStatus(ctx context.Context, id uuid.UUID, status amagent.Status) (*amagent.Agent, error)
	AgentV1AgentReserve(ctx context.Context, id uuid.UUID, referenceType string, referenceID uuid.UUID) (bool, error)
	AgentV1AgentReserveRelease(ctx context.Context, id uuid.UUID, referenceID uuid.UUID) error
	AgentV1AgentUpdateTagIDs(ctx context.Context, id uuid.UUID, tagIDs []uuid.UUID) (*amagent.Agent, error)
	AgentV1AgentCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)
	AgentV1AgentDirectHashRegenerate(ctx context.Context, agentID uuid.UUID) (*amagent.Agent, error)

	// agent-manager login
	AgentV1Login(ctx context.Context, timeout int, username string, password string) (*amagent.Agent, error)

	// agent-manager password reset
	AgentV1PasswordForgot(ctx context.Context, timeout int, username string) error
	AgentV1PasswordReset(ctx context.Context, timeout int, token string, password string) error

	// billing-manager account
	BillingV1AccountGet(ctx context.Context, accountID uuid.UUID) (*bmaccount.Account, error)
	BillingV1AccountAddBalanceForce(ctx context.Context, accountID uuid.UUID, balance int64) (*bmaccount.Account, error)
	BillingV1AccountSubtractBalanceForce(ctx context.Context, accountID uuid.UUID, balance int64) (*bmaccount.Account, error)
	BillingV1AccountIsValidBalance(ctx context.Context, accountID uuid.UUID, billingType bmbilling.ReferenceType, country string, count int) (bool, error)
	BillingV1AccountIsValidBalanceByCustomerID(ctx context.Context, customerID uuid.UUID, billingType bmbilling.ReferenceType, country string, count int) (bool, error)
	BillingV1AccountIsValidResourceLimit(ctx context.Context, accountID uuid.UUID, resourceType bmaccount.ResourceType) (bool, error)
	BillingV1AccountIsValidResourceLimitByCustomerID(ctx context.Context, customerID uuid.UUID, resourceType bmaccount.ResourceType) (bool, error)
	BillingV1AccountUpdateBasicInfo(ctx context.Context, accountID uuid.UUID, name string, detail string) (*bmaccount.Account, error)
	BillingV1AccountUpdatePaymentInfo(ctx context.Context, accountID uuid.UUID, paymentType bmaccount.PaymentType, paymentMethod bmaccount.PaymentMethod) (*bmaccount.Account, error)
	BillingV1AccountGets(ctx context.Context, pageToken string, pageSize uint64, filters map[bmaccount.Field]any) ([]bmaccount.Account, error)
	BillingV1AccountPaddlePortalSession(ctx context.Context, accountID uuid.UUID) (string, error)

	// billing-manager billing
	BillingV1BillingList(ctx context.Context, pageToken string, pageSize uint64, filters map[bmbilling.Field]any) ([]bmbilling.Billing, error)
	BillingV1BillingGet(ctx context.Context, billingID uuid.UUID) (*bmbilling.Billing, error)

	// billing-manager hooks
	BillingV1PaddleHook(ctx context.Context, hm *hmhook.Hook) error

	// call-manager event
	CallPublishEvent(ctx context.Context, eventType string, publisher string, dataType string, data []byte) error

	// call-manager call
	CallV1CallHealth(ctx context.Context, id uuid.UUID, delay, retryCount int) error
	CallV1CallAddChainedCall(ctx context.Context, callID uuid.UUID, chainedCallID uuid.UUID) (*cmcall.Call, error)
	CallV1CallRemoveChainedCall(ctx context.Context, callID uuid.UUID, chainedCallID uuid.UUID) (*cmcall.Call, error)
	CallV1CallExternalMediaStart(
		ctx context.Context,
		callID uuid.UUID,
		externalMediaID uuid.UUID,
		externalHost string,
		encapsulation string,
		transport string,
		transportData string,
		connectionType string,
		format string,
		directionListen cmexternalmedia.Direction,
		directionSpeak cmexternalmedia.Direction,
	) (*cmcall.Call, error)
	CallV1CallExternalMediaStop(ctx context.Context, callID uuid.UUID, externalMediaID uuid.UUID) (*cmcall.Call, error)
	CallV1CallActionNext(ctx context.Context, callID uuid.UUID, force bool) error
	CallV1CallActionTimeout(ctx context.Context, id uuid.UUID, delay int, a *fmaction.Action) error
	CallV1CallsCreate(
		ctx context.Context,
		customerID uuid.UUID,
		flowID uuid.UUID,
		masterCallID uuid.UUID,
		source *commonaddress.Address,
		destinations []commonaddress.Address,
		ealryExecution bool,
		connect bool,
		anonymous string,
		metadata map[string]interface{},
		variables map[string]string,
	) ([]*cmcall.Call, []*cmgroupcall.Groupcall, error)
	CallV1CallCreateWithID(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		activeflowID uuid.UUID,
		masterCallID uuid.UUID,
		source *commonaddress.Address,
		destination *commonaddress.Address,
		groupcallID uuid.UUID,
		ealryExecution bool,
		connect bool,
		anonymous string,
		metadata map[string]interface{},
		variables map[string]string,
	) (*cmcall.Call, error)
	CallV1CallDelete(ctx context.Context, callID uuid.UUID) (*cmcall.Call, error)
	CallV1CallGet(ctx context.Context, callID uuid.UUID) (*cmcall.Call, error)
	CallV1CallList(ctx context.Context, pageToken string, pageSize uint64, filters map[cmcall.Field]any) ([]cmcall.Call, error)
	CallV1DialPreview(ctx context.Context, providerID uuid.UUID, destination string) (*cmdialspec.DialSpec, error)
	CallV1CallRTPStats(ctx context.Context, callID uuid.UUID) (*cmrtpstat.Stats, error)
	CallV1CallDialrouteStats(ctx context.Context, dialrouteIDs []uuid.UUID, start, end time.Time) (*cmdialroutestat.Stats, error)
	CallV1CallGetDigits(ctx context.Context, callID uuid.UUID) (string, error)
	CallV1CallMediaStop(ctx context.Context, callID uuid.UUID) error
	CallV1CallPlay(ctx context.Context, callID uuid.UUID, mediaURLs []string) error
	CallV1CallRecordingStart(
		ctx context.Context,
		callID uuid.UUID,
		format cmrecording.Format,
		endOfSilence int,
		endOfKey string,
		duration int,
		onEndFlowID uuid.UUID,
	) (*cmcall.Call, error)
	CallV1CallRecordingStop(ctx context.Context, callID uuid.UUID) (*cmcall.Call, error)
	CallV1CallAddParticipant(ctx context.Context, callID uuid.UUID, address commonaddress.Address) (*cmgroupcall.Groupcall, error)
	CallV1CallSendDigits(ctx context.Context, callID uuid.UUID, digits string) error
	CallV1CallTalk(ctx context.Context, callID uuid.UUID, text string, language string, provider string, voiceID string, rqeuestTimeout int) error
	CallV1CallUpdateConfbridgeID(ctx context.Context, callID uuid.UUID, confbirdgeID uuid.UUID) (*cmcall.Call, error)
	CallV1CallHangup(ctx context.Context, callID uuid.UUID) (*cmcall.Call, error)
	CallV1CallHoldOn(ctx context.Context, callID uuid.UUID) error
	CallV1CallHoldOff(ctx context.Context, callID uuid.UUID) error
	CallV1CallMuteOn(ctx context.Context, callID uuid.UUID, direction cmcall.MuteDirection) error
	CallV1CallMuteOff(ctx context.Context, callID uuid.UUID, direction cmcall.MuteDirection) error
	CallV1CallMusicOnHoldOn(ctx context.Context, callID uuid.UUID) error
	CallV1CallMusicOnHoldOff(ctx context.Context, callID uuid.UUID) error
	CallV1CallSilenceOn(ctx context.Context, callID uuid.UUID) error
	CallV1CallSilenceOff(ctx context.Context, callID uuid.UUID) error

	// call-manager channel
	CallV1ChannelGet(ctx context.Context, channelID string) (*cmchannel.Channel, error)
	CallV1ChannelHealth(ctx context.Context, channelID string, delay, retryCount int) error

	// call-manager confbridge
	CallV1ConfbridgeCreate(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		referenceType cmconfbridge.ReferenceType,
		referenceID uuid.UUID,
		confbridgeType cmconfbridge.Type,
	) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeDelete(ctx context.Context, confbridgeID uuid.UUID) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeCallKick(ctx context.Context, confbridgeID uuid.UUID, callID uuid.UUID) error
	CallV1ConfbridgeCallAdd(ctx context.Context, confbridgeID uuid.UUID, callID uuid.UUID) error
	CallV1ConfbridgeFlagAdd(ctx context.Context, confbridgeID uuid.UUID, flag cmconfbridge.Flag) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeFlagRemove(ctx context.Context, confbridgeID uuid.UUID, flag cmconfbridge.Flag) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeGet(ctx context.Context, confbridgeID uuid.UUID) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeRecordingStart(
		ctx context.Context,
		confbridgeID uuid.UUID,
		format cmrecording.Format,
		endOfSilence int,
		endOfKey string,
		duration int,
		onEndFlowID uuid.UUID,
	) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeRecordingStop(ctx context.Context, confbridgeID uuid.UUID) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeTerminate(ctx context.Context, confbridgeID uuid.UUID) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeRing(ctx context.Context, confbridgeID uuid.UUID) error
	CallV1ConfbridgeAnswer(ctx context.Context, confbridgeID uuid.UUID) error
	CallV1ConfbridgeExternalMediaStart(
		ctx context.Context,
		confbridgeID uuid.UUID,
		externalMediaID uuid.UUID,
		externalHost string, // external host:port
		encapsulation string, // rtp
		transport string, // udp
		transportData string, // transport-specific data
		connectionType string, // client,server
		format string, // ulaw
	) (*cmconfbridge.Confbridge, error)
	CallV1ConfbridgeExternalMediaStop(ctx context.Context, confbridgeID uuid.UUID, externalMediaID uuid.UUID) (*cmconfbridge.Confbridge, error)

	// call-manager external-media
	CallV1ExternalMediaGet(ctx context.Context, externalMediaID uuid.UUID) (*cmexternalmedia.ExternalMedia, error)
	CallV1ExternalMediaList(ctx context.Context, pageToken string, pageSize uint64, filters map[cmexternalmedia.Field]any) ([]cmexternalmedia.ExternalMedia, error)
	CallV1ExternalMediaStart(
		ctx context.Context,
		externalMediaID uuid.UUID,
		referenceType cmexternalmedia.ReferenceType,
		referenceID uuid.UUID,
		externalHost string,
		encapsulation string,
		transport string,
		transportData string,
		connectionType string,
		format string,
		directionListen cmexternalmedia.Direction,
		directionSpeak cmexternalmedia.Direction,
	) (*cmexternalmedia.ExternalMedia, error)
	CallV1ExternalMediaStop(ctx context.Context, externalMediaID uuid.UUID) (*cmexternalmedia.ExternalMedia, error)

	// call-manager groupcall
	CallV1PushRingStart(
		ctx context.Context,
		customerID uuid.UUID,
		destination commonaddress.Address,
		confbridgeID uuid.UUID,
		masterCallID uuid.UUID,
		flowID uuid.UUID,
		source commonaddress.Address,
	) (*cmpushring.StartResult, error)
	CallV1PushRingExpire(ctx context.Context, sessionID uuid.UUID, delay int) error
	CallV1PushRingClose(ctx context.Context, sessionID uuid.UUID) error

	CallV1GroupcallCreate(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		source commonaddress.Address,
		destinations []commonaddress.Address,
		masterCallID uuid.UUID,
		masterGroupcallID uuid.UUID,
		ringMethod cmgroupcall.RingMethod,
		answerMethod cmgroupcall.AnswerMethod,
		anonymous string,
		variables map[string]string,
	) (*cmgroupcall.Groupcall, error)
	CallV1GroupcallList(ctx context.Context, pageToken string, pageSize uint64, filters map[cmgroupcall.Field]any) ([]cmgroupcall.Groupcall, error)
	CallV1GroupcallGet(ctx context.Context, groupcallID uuid.UUID) (*cmgroupcall.Groupcall, error)
	CallV1GroupcallDelete(ctx context.Context, groupcallID uuid.UUID) (*cmgroupcall.Groupcall, error)
	CallV1GroupcallHangup(ctx context.Context, groupcallID uuid.UUID) (*cmgroupcall.Groupcall, error)
	CallV1GroupcallUpdateAnswerGroupcallID(ctx context.Context, groupcallID uuid.UUID, answerGroupcallID uuid.UUID) (*cmgroupcall.Groupcall, error)
	CallV1GroupcallHangupOthers(ctx context.Context, groupcallID uuid.UUID) error
	CallV1GroupcallHangupCall(ctx context.Context, groupcallID uuid.UUID) error
	CallV1GroupcallHangupGroupcall(ctx context.Context, groupcallID uuid.UUID) error

	// call-manager recovery
	CallV1RecoveryStart(ctx context.Context, asteriskID string) error

	// call-manager recordings
	CallV1RecordingGet(ctx context.Context, id uuid.UUID) (*cmrecording.Recording, error)
	CallV1RecordingList(ctx context.Context, pageToken string, pageSize uint64, filters map[cmrecording.Field]any) ([]cmrecording.Recording, error)
	CallV1RecordingDelete(ctx context.Context, id uuid.UUID) (*cmrecording.Recording, error)
	CallV1RecordingStart(
		ctx context.Context,
		activeflowID uuid.UUID,
		referenceType cmrecording.ReferenceType,
		referenceID uuid.UUID,
		format cmrecording.Format,
		endOfSilence int,
		endOfKey string,
		duration int,
		onEndFlowID uuid.UUID,
	) (*cmrecording.Recording, error)
	CallV1RecordingStop(ctx context.Context, recordingID uuid.UUID) (*cmrecording.Recording, error)

	// call-manager outbound_configs
	CallV1OutboundConfigCreate(ctx context.Context, customerID uuid.UUID, req *cmoutboundconfig.UpdateRequest) (*cmoutboundconfig.OutboundConfig, error)
	CallV1OutboundConfigDelete(ctx context.Context, id uuid.UUID) (*cmoutboundconfig.OutboundConfig, error)
	CallV1OutboundConfigGet(ctx context.Context, id uuid.UUID) (*cmoutboundconfig.OutboundConfig, error)
	CallV1OutboundConfigList(ctx context.Context, customerID uuid.UUID, pageSize uint64, pageToken string) ([]cmoutboundconfig.OutboundConfig, error)
	CallV1OutboundConfigUpdate(ctx context.Context, id uuid.UUID, req *cmoutboundconfig.UpdateRequest) (*cmoutboundconfig.OutboundConfig, error)

	// campaign-manager campaigns
	CampaignV1CampaignCreate(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		campaignType cacampaign.Type,
		name string,
		detail string,
		serviceLevel int,
		endHandle cacampaign.EndHandle,
		actions []fmaction.Action,
		outplanID uuid.UUID,
		outdialID uuid.UUID,
		queueID uuid.UUID,
		nextCampaignID uuid.UUID,
	) (*cacampaign.Campaign, error)
	CampaignV1CampaignList(ctx context.Context, pageToken string, pageSize uint64, filters map[cacampaign.Field]any) ([]cacampaign.Campaign, error)
	CampaignV1CampaignGet(ctx context.Context, id uuid.UUID) (*cacampaign.Campaign, error)
	CampaignV1CampaignDelete(ctx context.Context, campaignID uuid.UUID) (*cacampaign.Campaign, error)
	CampaignV1CampaignExecute(ctx context.Context, id uuid.UUID, delay int) error
	CampaignV1CampaignUpdateBasicInfo(
		ctx context.Context,
		id uuid.UUID,
		name *string,
		detail *string,
		campaignType *cacampaign.Type,
		serviceLevel *int,
		endHandle *cacampaign.EndHandle,
	) (*cacampaign.Campaign, error)
	CampaignV1CampaignUpdateStatus(ctx context.Context, id uuid.UUID, status cacampaign.Status) (*cacampaign.Campaign, error)
	CampaignV1CampaignUpdateServiceLevel(ctx context.Context, id uuid.UUID, serviceLevel int) (*cacampaign.Campaign, error)
	CampaignV1CampaignUpdateActions(ctx context.Context, id uuid.UUID, actions []fmaction.Action) (*cacampaign.Campaign, error)
	CampaignV1CampaignUpdateResourceInfo(ctx context.Context, id uuid.UUID, outplanID uuid.UUID, outdialID uuid.UUID, queueID uuid.UUID, nextCampaignID uuid.UUID) (*cacampaign.Campaign, error)
	CampaignV1CampaignUpdateNextCampaignID(ctx context.Context, id uuid.UUID, nextCampaignID uuid.UUID) (*cacampaign.Campaign, error)

	// campaign-manager campaigncalls
	CampaignV1CampaigncallList(ctx context.Context, pageToken string, pageSize uint64, filters map[cacampaigncall.Field]any) ([]cacampaigncall.Campaigncall, error)
	CampaignV1CampaigncallGet(ctx context.Context, id uuid.UUID) (*cacampaigncall.Campaigncall, error)
	CampaignV1CampaigncallDelete(ctx context.Context, id uuid.UUID) (*cacampaigncall.Campaigncall, error)

	// campaign-manager outplans
	CampaignV1OutplanCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		source *commonaddress.Address,
		dialTimeout int,
		tryInterval int,
		maxTryCount0 int,
		maxTryCount1 int,
		maxTryCount2 int,
		maxTryCount3 int,
		maxTryCount4 int,
	) (*caoutplan.Outplan, error)
	CampaignV1OutplanList(ctx context.Context, pageToken string, pageSize uint64, filters map[caoutplan.Field]any) ([]caoutplan.Outplan, error)
	CampaignV1OutplanGet(ctx context.Context, id uuid.UUID) (*caoutplan.Outplan, error)
	CampaignV1OutplanDelete(ctx context.Context, outplanID uuid.UUID) (*caoutplan.Outplan, error)
	CampaignV1OutplanUpdateBasicInfo(ctx context.Context, id uuid.UUID, name, detail string) (*caoutplan.Outplan, error)
	CampaignV1OutplanUpdateDialInfo(
		ctx context.Context,
		id uuid.UUID,
		source *commonaddress.Address,
		dialTimeout *int,
		tryInterval *int,
		maxTryCount0 *int,
		maxTryCount1 *int,
		maxTryCount2 *int,
		maxTryCount3 *int,
		maxTryCount4 *int,
	) (*caoutplan.Outplan, error)

	// customer-manager accesskeys
	CustomerV1AccesskeyCreate(ctx context.Context, customerID uuid.UUID, name string, detail string, expire int32) (*csaccesskey.Accesskey, error)
	CustomerV1AccesskeyDelete(ctx context.Context, accesskeyID uuid.UUID) (*csaccesskey.Accesskey, error)
	CustomerV1AccesskeyGet(ctx context.Context, accesskeyID uuid.UUID) (*csaccesskey.Accesskey, error)
	CustomerV1AccesskeyList(ctx context.Context, pageToken string, pageSize uint64, filters map[csaccesskey.Field]any) ([]csaccesskey.Accesskey, error)
	CustomerV1AccesskeyUpdate(ctx context.Context, accesskeyID uuid.UUID, name string, detail string) (*csaccesskey.Accesskey, error)

	// customer-manager customer
	CustomerV1CustomerCreate(
		ctx context.Context,
		requestTimeout int,
		name string,
		detail string,
		email string,
		phoneNumber string,
		address string,
		webhookMethod cscustomer.WebhookMethod,
		webhookURI string,
	) (*cscustomer.Customer, error)
	CustomerV1CustomerDelete(ctx context.Context, id uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerFreeze(ctx context.Context, customerID uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerFreezeAndDelete(ctx context.Context, customerID uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerRecover(ctx context.Context, customerID uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerGet(ctx context.Context, customerID uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerList(ctx context.Context, pageToken string, pageSize uint64, filters map[cscustomer.Field]any) ([]cscustomer.Customer, error)
	CustomerV1CustomerUpdate(
		ctx context.Context,
		id uuid.UUID,
		name *string,
		detail *string,
		email *string,
		phoneNumber *string,
		address *string,
		webhookMethod *cscustomer.WebhookMethod,
		webhookURI *string,
	) (*cscustomer.Customer, error)
	CustomerV1CustomerUpdateBillingAccountID(ctx context.Context, customerID uuid.UUID, biillingAccountID uuid.UUID) (*cscustomer.Customer, error)
	CustomerV1CustomerUpdateMetadata(ctx context.Context, customerID uuid.UUID, metadata cscustomer.Metadata) (*cscustomer.Customer, error)
	CustomerV1CustomerSignup(
		ctx context.Context,
		name string,
		detail string,
		email string,
		phoneNumber string,
		address string,
		webhookMethod cscustomer.WebhookMethod,
		webhookURI string,
		clientIP string,
	) (*cscustomer.SignupResult, error)
	CustomerV1CustomerEmailVerify(ctx context.Context, token string) (*cscustomer.EmailVerifyResult, error)
	CustomerV1CustomerEmailVerifyResend(ctx context.Context, email string) error
	// conference-manager conference
	ConferenceV1ConferenceGet(ctx context.Context, conferenceID uuid.UUID) (*cfconference.Conference, error)
	ConferenceV1ConferenceList(ctx context.Context, pageToken string, pageSize uint64, filters map[cfconference.Field]any) ([]cfconference.Conference, error)
	ConferenceV1ConferenceCreate(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		conferenceType cfconference.Type,
		name string,
		detail string,
		data map[string]interface{},
		timeout int,
		preFlowID uuid.UUID,
		postFlowID uuid.UUID,
	) (*cfconference.Conference, error)
	ConferenceV1ConferenceDelete(ctx context.Context, conferenceID uuid.UUID) (*cfconference.Conference, error)
	ConferenceV1ConferenceDeleteDelay(ctx context.Context, conferenceID uuid.UUID, delay int) error
	ConferenceV1ConferenceUpdate(
		ctx context.Context,
		id uuid.UUID,
		name *string,
		detail *string,
		data *map[string]any,
		timeout *int,
		preFlowID *uuid.UUID,
		postFlowID *uuid.UUID,
	) (*cfconference.Conference, error)
	ConferenceV1ConferenceUpdateRecordingID(ctx context.Context, id uuid.UUID, recordingID uuid.UUID) (*cfconference.Conference, error)
	ConferenceV1ConferenceRecordingStart(
		ctx context.Context,
		conferenceID uuid.UUID,
		activeflowID uuid.UUID,
		format cmrecording.Format,
		duration int,
		onEndFlowID uuid.UUID,
	) (*cfconference.Conference, error)
	ConferenceV1ConferenceRecordingStop(ctx context.Context, conferenceID uuid.UUID) (*cfconference.Conference, error)
	ConferenceV1ConferenceStop(ctx context.Context, conferenceID uuid.UUID, delay int) (*cfconference.Conference, error)
	ConferenceV1ConferenceTranscribeStart(ctx context.Context, conferenceID uuid.UUID, language string) (*cfconference.Conference, error)
	ConferenceV1ConferenceTranscribeStop(ctx context.Context, conferenceID uuid.UUID) (*cfconference.Conference, error)
	ConferenceV1ConferenceCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)
	ConferenceV1ConferenceDirectHashRegenerate(ctx context.Context, conferenceID uuid.UUID) (*cfconference.Conference, error)

	// conference-manager conferencecall
	ConferenceV1ConferencecallGet(ctx context.Context, conferencecallID uuid.UUID) (*cfconferencecall.Conferencecall, error)
	ConferenceV1ConferencecallList(ctx context.Context, pageToken string, pageSize uint64, filters map[cfconferencecall.Field]any) ([]cfconferencecall.Conferencecall, error)
	ConferenceV1ConferencecallKick(ctx context.Context, conferencecallID uuid.UUID) (*cfconferencecall.Conferencecall, error)
	ConferenceV1ConferencecallHealthCheck(ctx context.Context, conferencecallID uuid.UUID, retryCount int, delay int) error

	// conference-manager service
	ConferenceV1ServiceTypeConferencecallStart(
		ctx context.Context,
		activeflowID uuid.UUID,
		conferenceID uuid.UUID,
		referenceType cfconferencecall.ReferenceType,
		referenceID uuid.UUID,
	) (*service.Service, error)

	// contact-manager contact
	ContactV1ContactCreate(
		ctx context.Context,
		customerID uuid.UUID,
		firstName string,
		lastName string,
		displayName string,
		company string,
		jobTitle string,
		source string,
		externalID string,
		notes string,
		addresses []cmcontact.AddressInput,
		tagIDs []uuid.UUID,
	) (*cmcontact.Contact, error)
	ContactV1ContactGet(ctx context.Context, contactID uuid.UUID) (*cmcontact.Contact, error)
	ContactV1ContactList(ctx context.Context, pageToken string, pageSize uint64, filters map[cmcontact.Field]any) ([]cmcontact.Contact, error)
	ContactV1ContactUpdate(
		ctx context.Context,
		contactID uuid.UUID,
		firstName *string,
		lastName *string,
		displayName *string,
		company *string,
		jobTitle *string,
		externalID *string,
		notes *string,
	) (*cmcontact.Contact, error)
	ContactV1ContactDelete(ctx context.Context, contactID uuid.UUID) (*cmcontact.Contact, error)
	ContactV1ContactLookup(ctx context.Context, customerID uuid.UUID, phoneE164 string, email string) (*cmcontact.Contact, error)

	// contact-manager addresses
	ContactV1AddressCreate(
		ctx context.Context,
		contactID uuid.UUID,
		addrType string,
		target string,
		isPrimary bool,
		name string,
		detail string,
	) (*cmcontact.Address, error)
	ContactV1AddressGet(ctx context.Context, contactID uuid.UUID) ([]cmcontact.Address, error)
	ContactV1AddressUpdate(ctx context.Context, contactID uuid.UUID, addressID uuid.UUID, fields map[string]any) (*cmcontact.Contact, error)
	ContactV1AddressDelete(ctx context.Context, contactID uuid.UUID, addressID uuid.UUID) (*cmcontact.Contact, error)

	// contact-manager contact_addresses (independent resource)
	ContactV1ContactAddressList(ctx context.Context, customerID uuid.UUID, filters map[string]any, pageToken string, pageSize uint64) ([]cmcontact.Address, error)
	ContactV1ContactAddressCreate(ctx context.Context, customerID uuid.UUID, contactID uuid.UUID, addrType string, target string, isPrimary bool, name string, detail string) (*cmcontact.Address, error)
	ContactV1ContactAddressGet(ctx context.Context, customerID uuid.UUID, addressID uuid.UUID) (*cmcontact.Address, error)
	ContactV1ContactAddressUpdate(ctx context.Context, customerID uuid.UUID, contactID uuid.UUID, addressID uuid.UUID, fields map[string]any) (*cmcontact.Address, error)
	ContactV1ContactAddressDelete(ctx context.Context, customerID uuid.UUID, contactID uuid.UUID, addressID uuid.UUID) (*cmcontact.Address, error)
	ContactV1ContactAddressClaim(ctx context.Context, customerID uuid.UUID, addressID uuid.UUID, contactID uuid.UUID, force bool) (*cmcontact.Address, error)

	// contact-manager tags
	ContactV1TagAdd(ctx context.Context, contactID uuid.UUID, tagID uuid.UUID) (*cmcontact.Contact, error)
	ContactV1TagRemove(ctx context.Context, contactID uuid.UUID, tagID uuid.UUID) (*cmcontact.Contact, error)

	// contact-manager interactions (CRM v1 read API, VOIP-1209; response shape
	// migrated to peerevent.PeerEvent, design doc 2026-07-25-contact-interaction-retire-to-peer-events §8.1/§9)
	ContactV1InteractionList(ctx context.Context, customerID uuid.UUID, size uint64, token string, peerType, peerTarget string, contactID, addressID uuid.UUID) ([]*tmpeerevent.PeerEvent, string, error)

	// contact-manager cases (Phase 5, NOJIRA-contact-case-management)
	ContactV1CaseCreate(ctx context.Context, customerID uuid.UUID, self, peer commonaddress.Address, referenceType, name, detail, referenceID string) (*cmkase.Case, error)
	ContactV1CaseList(ctx context.Context, customerID uuid.UUID, status, ownerType string, ownerID uuid.UUID, contactID uuid.UUID, size uint64, token string, referenceID string) ([]*cmkase.Case, string, error)
	ContactV1CaseListUnresolved(ctx context.Context, customerID uuid.UUID, size uint64, token string) ([]*cmkase.Case, string, error)
	ContactV1CaseGet(ctx context.Context, customerID, id uuid.UUID) (*cmkase.Case, error)
	ContactV1CaseClose(ctx context.Context, customerID, id uuid.UUID, closedByType string, closedByID uuid.UUID, disposition string) (*cmkase.Case, error)
	ContactV1CaseAssign(ctx context.Context, customerID, id, ownerID uuid.UUID) (*cmkase.Case, error)
	ContactV1CaseUnassign(ctx context.Context, customerID, id uuid.UUID) (*cmkase.Case, error)
	ContactV1CaseContinue(ctx context.Context, customerID, id uuid.UUID, callerType string, callerID uuid.UUID, callerIsAdmin bool) (*cmkase.Case, error)
	ContactV1CaseNoteList(ctx context.Context, customerID, caseID uuid.UUID) ([]*cmcasenote.CaseNote, error)
	ContactV1ContactCaseNoteList(ctx context.Context, customerID, contactID uuid.UUID, size uint64, token string) ([]*cmcasenote.CaseNote, string, error)
	ContactV1ContactStar(ctx context.Context, customerID, agentID, contactID uuid.UUID) (*cmcontactstar.ContactStar, error)
	ContactV1ContactUnstar(ctx context.Context, customerID, agentID, contactID uuid.UUID) error
	ContactV1ContactStarredList(ctx context.Context, customerID, agentID uuid.UUID, size uint64, token string) ([]cmcontact.Contact, string, error)
	ContactV1ContactStarList(ctx context.Context, customerID, agentID uuid.UUID, size uint64, token string) ([]*cmcontactstar.ContactStar, string, error)
	ContactV1CaseNoteCreate(ctx context.Context, customerID, caseID uuid.UUID, authorType string, authorID *uuid.UUID, text string) (*cmcasenote.CaseNote, error)
	ContactV1CaseNoteDelete(ctx context.Context, customerID, caseID, noteID uuid.UUID) error
	ContactV1CaseTagList(ctx context.Context, customerID, caseID uuid.UUID) ([]uuid.UUID, error)
	ContactV1CaseTagAdd(ctx context.Context, customerID, caseID, tagID uuid.UUID) error
	ContactV1CaseTagRemove(ctx context.Context, customerID, caseID, tagID uuid.UUID) error
	ContactV1CaseUpdateContact(ctx context.Context, customerID, caseID, contactID uuid.UUID) (*cmkase.Case, error)

	// direct-manager directs
	DirectV1DirectCreate(ctx context.Context, customerID uuid.UUID, resourceType string, resourceID uuid.UUID) (*dmdirect.Direct, error)
	DirectV1DirectGet(ctx context.Context, id uuid.UUID) (*dmdirect.Direct, error)
	DirectV1DirectGetByHash(ctx context.Context, hash string) (*dmdirect.Direct, error)
	DirectV1DirectGets(ctx context.Context, pageToken string, pageSize uint64, filters map[dmdirect.Field]any) ([]*dmdirect.Direct, error)
	DirectV1DirectDelete(ctx context.Context, id uuid.UUID) (*dmdirect.Direct, error)
	DirectV1DirectRegenerate(ctx context.Context, id uuid.UUID) (*dmdirect.Direct, error)

	// conversation-manager account
	ConversationV1AccountGet(ctx context.Context, accountID uuid.UUID) (*cvaccount.Account, error)
	ConversationV1AccountList(ctx context.Context, pageToken string, pageSize uint64, filters map[cvaccount.Field]any) ([]cvaccount.Account, error)
	ConversationV1AccountCreate(ctx context.Context, customerID uuid.UUID, accountType cvaccount.Type, name string, detail string, secret string, token string, messageFlowID uuid.UUID, providerData json.RawMessage) (*cvaccount.Account, error)
	ConversationV1AccountUpdate(ctx context.Context, accountID uuid.UUID, fields map[cvaccount.Field]any) (*cvaccount.Account, error)
	ConversationV1AccountDelete(ctx context.Context, accountID uuid.UUID) (*cvaccount.Account, error)

	// conversation-manager conversation
	ConversationV1ConversationCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		conversationType cvconversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
	) (*cvconversation.Conversation, error)
	ConversationV1ConversationGet(ctx context.Context, conversationID uuid.UUID) (*cvconversation.Conversation, error)
	// ConversationV1ConversationGetOrCreateBySelfAndPeer creates a
	// Conversation on a miss (round-12 correction, contact-case-management
	// design §4.5): creating a Conversation on a miss is correct here
	// because it is only called from the agent-send path, where a real
	// message is genuinely about to be sent.
	ConversationV1ConversationGetOrCreateBySelfAndPeer(
		ctx context.Context,
		customerID uuid.UUID,
		conversationType cvconversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
	) (*cvconversation.Conversation, error)
	ConversationV1ConversationList(ctx context.Context, pageToken string, pageSize uint64, fields map[cvconversation.Field]any) ([]cvconversation.Conversation, error)
	// ConversationV1ConversationCreateAndExecuteFlow creates a
	// brand-new conversation and immediately Create+Executes an
	// activeflow against it. Distinct from ConversationV1ConversationCreate
	// above: always fires a Flow trigger. Used by
	// bin-webchat-manager's sessionhandler.Create at webchat
	// session-create time to trigger Widget.SessionFlowID (design doc
	// 2026-07-17-webchat-widget-session-message-flow-split-design.md §3.3).
	ConversationV1ConversationCreateAndExecuteFlow(
		ctx context.Context,
		customerID uuid.UUID,
		flowID uuid.UUID,
		conversationType cvconversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
		onCompleteFlowID uuid.UUID,
	) (*cvconversation.Conversation, error)
	ConversationV1ConversationUpdate(ctx context.Context, conversationID uuid.UUID, fields map[cvconversation.Field]any) (*cvconversation.Conversation, error)
	// ConversationV1ConversationUpdateMetadata is a dedicated
	// whole-struct-replace metadata update, distinct from the general
	// ConversationV1ConversationUpdate above (contact-case-management
	// design §4.3/§4.4/§4.5).
	ConversationV1ConversationUpdateMetadata(ctx context.Context, conversationID uuid.UUID, metadata cvconversation.Metadata) (*cvconversation.Conversation, error)

	// ConversationV1PoppyConversation* are the poppy conversation operations of
	// conversation-manager. Every request carries a request id: a repeated request id with the same
	// request hash replays the first response, with a different hash it is a conflict.
	ConversationV1PoppyConversationCreate(ctx context.Context, owner cvpoppy.Owner, requestID string, requestHash string, flowID uuid.UUID, parentID uuid.UUID, userRequestedEventID string, msg *cvpoppy.Message) (*cvpoppy.Accepted, error)
	ConversationV1PoppyConversationMessageCreate(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string, flowID uuid.UUID, msg *cvpoppy.Message) (*cvpoppy.Accepted, error)
	ConversationV1PoppyConversationEventList(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, cursor string, size int) (*cvpoppy.EventList, error)
	ConversationV1PoppyConversationHandoff(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error)
	ConversationV1PoppyConversationHandoffCancel(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error)
	ConversationV1PoppyConversationAuthorizationRequest(ctx context.Context, conversationID uuid.UUID, customerID uuid.UUID, scope string) error
	ConversationV1PoppyConversationClose(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error)

	// conversation-manager hook
	ConversationV1Hook(ctx context.Context, hm *hmhook.Hook) error
	ConversationV1HookGet(ctx context.Context, hm *hmhook.Hook) (string, error)

	// conversation-manager message
	ConversationV1MessageGet(ctx context.Context, messageID uuid.UUID) (*cvmessage.Message, error)
	ConversationV1MessageList(ctx context.Context, pageToken string, pageSize uint64, filters map[cvmessage.Field]any) ([]cvmessage.Message, error)
	ConversationV1MessageCreate(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		conversationID uuid.UUID,
		direction cvmessage.Direction,
		status cvmessage.Status,
		referenceType cvmessage.ReferenceType,
		referenceID uuid.UUID,
		transactionID string,
		text string,
		medias []cvmedia.Media,
		source commonaddress.Address,
		destination commonaddress.Address,
	) (*cvmessage.Message, error)
	ConversationV1MessageSend(ctx context.Context, conversationID uuid.UUID, text string, medias []cvmedia.Media) (*cvmessage.Message, error)
	ConversationV1MessageSendByAgent(ctx context.Context, conversationID uuid.UUID, agentID uuid.UUID, text string, medias []cvmedia.Media) (*cvmessage.Message, error)

	// email-manager email
	EmailV1EmailList(ctx context.Context, pageToken string, pageSize uint64, filters map[ememail.Field]any) ([]ememail.Email, error)
	EmailV1EmailSend(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		destinations []commonaddress.Address,
		subject string,
		content string,
		attachments []ememail.Attachment,
	) (*ememail.Email, error)
	EmailV1EmailGet(ctx context.Context, emailID uuid.UUID) (*ememail.Email, error)
	EmailV1EmailDelete(ctx context.Context, id uuid.UUID) (*ememail.Email, error)

	// email-manager hooks
	EmailV1Hooks(ctx context.Context, hm *hmhook.Hook) error

	// flow-manager action
	FlowV1ActionGet(ctx context.Context, flowID, actionID uuid.UUID) (*fmaction.Action, error)

	// flow-manager activeflow
	FlowV1ActiveflowCreate(
		ctx context.Context,
		activeflowID uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		referenceType fmactiveflow.ReferenceType,
		referenceID uuid.UUID,
		referenceActiveflowID uuid.UUID,
		variables map[string]string,
		webhookURI string,
		webhookMethod fmactiveflow.WebhookMethod,
	) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowCreateWithOnCompleteFlow(
		ctx context.Context,
		activeflowID uuid.UUID,
		customerID uuid.UUID,
		flowID uuid.UUID,
		referenceType fmactiveflow.ReferenceType,
		referenceID uuid.UUID,
		referenceActiveflowID uuid.UUID,
		onCompleteFlowID uuid.UUID,
		variables map[string]string,
		webhookURI string,
		webhookMethod fmactiveflow.WebhookMethod,
	) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowDelete(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowGet(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowList(ctx context.Context, pageToken string, pageSize uint64, filters map[fmactiveflow.Field]any) ([]fmactiveflow.Activeflow, error)
	FlowV1ActiveflowGetNextAction(ctx context.Context, activeflowID, actionID uuid.UUID) (*fmaction.Action, error)
	FlowV1ActiveflowUpdateForwardActionID(ctx context.Context, activeflowID, forwardActionID uuid.UUID, forwardNow bool) error
	FlowV1ActiveflowExecute(ctx context.Context, activeflowID uuid.UUID) error
	FlowV1ActiveflowContinue(ctx context.Context, activeflowID uuid.UUID, currentActionID uuid.UUID) error
	FlowV1ActiveflowStop(ctx context.Context, activeflowID uuid.UUID) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowAddActions(ctx context.Context, activeflowID uuid.UUID, actions []fmaction.Action) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowPushActions(ctx context.Context, activeflowID uuid.UUID, actions []fmaction.Action) (*fmactiveflow.Activeflow, error)
	FlowV1ActiveflowServiceStop(ctx context.Context, activeflowID uuid.UUID, serviceID uuid.UUID, delay int) error

	// flow-manager flow
	FlowV1FlowCreate(
		ctx context.Context,
		customerID uuid.UUID,
		flowType fmflow.Type,
		name string,
		detail string,
		actions []fmaction.Action,
		onCompleteFlowID uuid.UUID,
		persist bool,
	) (*fmflow.Flow, error)
	FlowV1FlowDelete(ctx context.Context, flowID uuid.UUID) (*fmflow.Flow, error)
	FlowV1FlowGet(ctx context.Context, flowID uuid.UUID) (*fmflow.Flow, error)
	FlowV1FlowList(ctx context.Context, pageToken string, pageSize uint64, filters map[fmflow.Field]any) ([]fmflow.Flow, error)
	FlowV1FlowUpdate(
		ctx context.Context,
		flowID uuid.UUID,
		name *string,
		detail *string,
		actions []fmaction.Action,
		onCompleteFlowID *uuid.UUID,
	) (*fmflow.Flow, error)
	FlowV1FlowUpdateActions(ctx context.Context, flowID uuid.UUID, actions []fmaction.Action) (*fmflow.Flow, error)
	FlowV1FlowCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)
	FlowV1FlowDirectHashRegenerate(ctx context.Context, flowID uuid.UUID) (*fmflow.Flow, error)

	// flow-manager variables
	FlowV1VariableGet(ctx context.Context, variableID uuid.UUID) (*fmvariable.Variable, error)
	FlowV1VariableDeleteVariable(ctx context.Context, variableID uuid.UUID, key string) error
	FlowV1VariableSetVariable(ctx context.Context, variableID uuid.UUID, variables map[string]string) error
	FlowV1VariableSetPoppyVariables(ctx context.Context, variableID uuid.UUID, variables map[string]string) error
	FlowV1VariableSubstitute(ctx context.Context, variableID uuid.UUID, dataString string) (string, error)

	// message-manager hook
	MessageV1Hook(ctx context.Context, hm *hmhook.Hook) error

	// message-manager message
	MessageV1MessageList(ctx context.Context, pageToken string, pageSize uint64, filters map[mmmessage.Field]any) ([]mmmessage.Message, error)
	MessageV1MessageGet(ctx context.Context, id uuid.UUID) (*mmmessage.Message, error)
	MessageV1MessageDelete(ctx context.Context, id uuid.UUID) (*mmmessage.Message, error)
	MessageV1MessageSend(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *commonaddress.Address, destinations []commonaddress.Address, text string) (*mmmessage.Message, error)
	MessageV1MessageSendRedacted(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *commonaddress.Address, destinations []commonaddress.Address, text string) (*mmmessage.Message, error)
	MessageV1MessageSendMMS(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *commonaddress.Address, destinations []commonaddress.Address, text string, medias []uuid.UUID) (*mmmessage.Message, error)

	// number-manager available-number
	NumberV1AvailableNumberList(ctx context.Context, pageSize uint64, filters map[string]any) ([]nmavailablenumber.AvailableNumber, error)

	// number-manager number
	NumberV1NumberCreate(ctx context.Context, customerID uuid.UUID, num string, numType nmnumber.Type, callFlowID uuid.UUID, messageFlowID uuid.UUID, name string, detail string) (*nmnumber.Number, error)
	NumberV1NumberDelete(ctx context.Context, id uuid.UUID) (*nmnumber.Number, error)
	NumberV1NumberGet(ctx context.Context, numberID uuid.UUID) (*nmnumber.Number, error)
	NumberV1NumberList(ctx context.Context, pageToken string, pageSize uint64, filters map[nmnumber.Field]any) ([]nmnumber.Number, error)
	NumberV1NumberUpdate(ctx context.Context, id uuid.UUID, callFlowID *uuid.UUID, messageFlowID *uuid.UUID, name *string, detail *string) (*nmnumber.Number, error)
	NumberV1NumberUpdateFlowID(ctx context.Context, id uuid.UUID, callFlowID *uuid.UUID, messageFlowID *uuid.UUID) (*nmnumber.Number, error)
	NumberV1NumberUpdateMetadata(ctx context.Context, id uuid.UUID, metadata nmnumber.Metadata) (*nmnumber.Number, error)
	NumberV1NumberRenewByTmRenew(ctx context.Context, tmRenew string) ([]nmnumber.Number, error)
	NumberV1NumberRenewByDays(ctx context.Context, days int) ([]nmnumber.Number, error)
	NumberV1NumberRenewByHours(ctx context.Context, hours int) ([]nmnumber.Number, error)
	NumberV1VirtualNumberCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)

	// number-manager number provider (admin)
	NumberV1NumberProviderList(ctx context.Context) ([]*nmprovider.Info, error)
	NumberV1NumberProviderGet(ctx context.Context, name nmnumber.ProviderName) (*nmprovider.Info, error)
	NumberV1NumberProviderUpdate(ctx context.Context, name nmnumber.ProviderName, actorID uuid.UUID, enabled *bool, priority *int, config map[string]string) (*nmprovider.Info, error)

	// outdial-manager outdial
	OutdialV1OutdialCreate(ctx context.Context, customerID, campaignID uuid.UUID, name, detail, data string) (*omoutdial.Outdial, error)
	OutdialV1OutdialDelete(ctx context.Context, outdialID uuid.UUID) (*omoutdial.Outdial, error)
	OutdialV1OutdialGet(ctx context.Context, id uuid.UUID) (*omoutdial.Outdial, error)
	OutdialV1OutdialList(ctx context.Context, pageToken string, pageSize uint64, filters map[omoutdial.Field]any) ([]omoutdial.Outdial, error)
	OutdialV1OutdialUpdateBasicInfo(ctx context.Context, outdialID uuid.UUID, name, detail string) (*omoutdial.Outdial, error)
	OutdialV1OutdialUpdateCampaignID(ctx context.Context, outdialID, campaignID uuid.UUID) (*omoutdial.Outdial, error)
	OutdialV1OutdialUpdateData(ctx context.Context, outdialID uuid.UUID, data string) (*omoutdial.Outdial, error)

	// outdial-manager outdialtarget
	OutdialV1OutdialtargetCreate(
		ctx context.Context,
		outdialID uuid.UUID,
		name string,
		detail string,
		data string,
		destination0 *commonaddress.Address,
		destination1 *commonaddress.Address,
		destination2 *commonaddress.Address,
		destination3 *commonaddress.Address,
		destination4 *commonaddress.Address,
	) (*omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetDelete(ctx context.Context, outdialtargetID uuid.UUID) (*omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetGet(ctx context.Context, outdialtargetID uuid.UUID) (*omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetGetsByOutdialID(ctx context.Context, outdialID uuid.UUID, pageToken string, pageSize uint64) ([]omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetGetsAvailable(
		ctx context.Context,
		outdialID uuid.UUID,
		tryCount0 int,
		tryCount1 int,
		tryCount2 int,
		tryCount3 int,
		tryCount4 int,
		limit int,
	) ([]omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetUpdateStatusProgressing(ctx context.Context, outdialtargetID uuid.UUID, destinationIndex int) (*omoutdialtarget.OutdialTarget, error)
	OutdialV1OutdialtargetUpdateStatus(ctx context.Context, outdialtargetID uuid.UUID, status omoutdialtarget.Status) (*omoutdialtarget.OutdialTarget, error)

	// pipecat-manager message
	PipecatV1MessageSend(
		ctx context.Context,
		hostID string,
		pipecatcallID uuid.UUID,
		messageID string,
		messageText string,
		runImmediately bool,
		audioResponse bool,
	) (*pmmessage.Message, error)

	// pipecat-manager pipecatcall
	PipecatV1PipecatcallStart(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		referenceType pmpipecatcall.ReferenceType,
		referenceID uuid.UUID,
		llmType pmpipecatcall.LLMType,
		llmMessages []map[string]any,
		sttType pmpipecatcall.STTType,
		sttLanguage string,
		ttsType pmpipecatcall.TTSType,
		ttsLanguage string,
		ttsVoiceID string,
	) (*pmpipecatcall.Pipecatcall, error)
	PipecatV1PipecatcallGet(ctx context.Context, pipecatcallID uuid.UUID) (*pmpipecatcall.Pipecatcall, error)
	PipecatV1PipecatcallTerminate(ctx context.Context, hostID string, pipecatcallID uuid.UUID) (*pmpipecatcall.Pipecatcall, error)
	PipecatV1PipecatcallTerminateWithDelay(ctx context.Context, hostID string, pipecatcallID uuid.UUID, delay int) error

	// pipecat-manager ping
	PipecatV1Ping(ctx context.Context, hostID string) error

	// queue-manager queue
	QueueV1QueueList(ctx context.Context, pageToken string, pageSize uint64, filters map[qmqueue.Field]any) ([]qmqueue.Queue, error)
	QueueV1QueueGet(ctx context.Context, queueID uuid.UUID) (*qmqueue.Queue, error)
	QueueV1QueueGetAgents(ctx context.Context, queueID uuid.UUID, filters map[amagent.Field]any) ([]amagent.Agent, error)
	QueueV1QueueCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		routingMethod qmqueue.RoutingMethod,
		tagIDs []uuid.UUID,
		waitFlowID uuid.UUID,
		timeoutWait int,
		timeoutService int,
	) (*qmqueue.Queue, error)
	QueueV1QueueDelete(ctx context.Context, queueID uuid.UUID) (*qmqueue.Queue, error)
	QueueV1QueueUpdate(
		ctx context.Context,
		queueID uuid.UUID,
		name *string,
		detail *string,
		routingMethod *qmqueue.RoutingMethod,
		tagIDs *[]uuid.UUID,
		waitFlowID *uuid.UUID,
		waitTimeout *int,
		serviceTimeout *int,
	) (*qmqueue.Queue, error)
	QueueV1QueueUpdateTagIDs(ctx context.Context, queueID uuid.UUID, tagIDs []uuid.UUID) (*qmqueue.Queue, error)
	QueueV1QueueUpdateRoutingMethod(ctx context.Context, queueID uuid.UUID, routingMethod qmqueue.RoutingMethod) (*qmqueue.Queue, error)
	QueueV1QueueDirectHashRegenerate(ctx context.Context, queueID uuid.UUID) (*qmqueue.Queue, error)
	QueueV1QueueCreateQueuecall(ctx context.Context, queueID uuid.UUID, referenceType qmqueuecall.ReferenceType, referenceID, referenceActiveflowID, exitActionID uuid.UUID) (*qmqueuecall.Queuecall, error)

	// queue-manager queuecall
	QueueV1QueuecallList(ctx context.Context, pageToken string, pageSize uint64, filters map[qmqueuecall.Field]any) ([]qmqueuecall.Queuecall, error)
	QueueV1QueuecallGet(ctx context.Context, queuecallID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallGetByReferenceID(ctx context.Context, referenceID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallDelete(ctx context.Context, queuecallID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallExecute(ctx context.Context, queuecallID uuid.UUID, agentID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallHealthCheck(ctx context.Context, id uuid.UUID, delay int, retryCount int) error
	QueueV1QueuecallKick(ctx context.Context, queuecallID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallKickByReferenceID(ctx context.Context, referenceID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueuecallTimeoutWait(ctx context.Context, queuecallID uuid.UUID, delay int) error
	QueueV1QueuecallTimeoutService(ctx context.Context, queuecallID uuid.UUID, delay int) error
	QueueV1QueuecallUpdateStatusWaiting(ctx context.Context, queuecallID uuid.UUID) (*qmqueuecall.Queuecall, error)
	QueueV1QueueCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)

	// queue-manager service
	QueueV1ServiceTypeQueuecallStart(ctx context.Context, queueID uuid.UUID, activeflowID uuid.UUID, referenceType qmqueuecall.ReferenceType, referenceID uuid.UUID) (*service.Service, error)

	// registrar-manager contact
	RegistrarV1ContactList(ctx context.Context, filters map[string]any) ([]rmastcontact.AstContact, error)
	RegistrarV1ContactRefresh(ctx context.Context, filters map[string]any) error

	// registrar-manager customer domain
	RegistrarV1CustomerDomainGetByRealm(ctx context.Context, realm string) (*rmcustomerdomain.CustomerDomain, error)

	// registrar-manager extension
	RegistrarV1ExtensionCreate(ctx context.Context, customerID uuid.UUID, ext string, password string, name string, detail string) (*rmextension.Extension, error)
	RegistrarV1ExtensionDelete(ctx context.Context, extensionID uuid.UUID) (*rmextension.Extension, error)
	RegistrarV1ExtensionGet(ctx context.Context, extensionID uuid.UUID) (*rmextension.Extension, error)
	RegistrarV1ExtensionList(ctx context.Context, pageToken string, pageSize uint64, filters map[rmextension.Field]any) ([]rmextension.Extension, error)
	RegistrarV1ExtensionUpdate(ctx context.Context, id uuid.UUID, name, detail, password *string) (*rmextension.Extension, error)
	RegistrarV1ExtensionCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)
	RegistrarV1ExtensionDirectHashRegenerate(ctx context.Context, extensionID uuid.UUID) (*rmextension.Extension, error)

	// registrar-manager trunk
	RegistrarV1TrunkCreate(ctx context.Context, customerID uuid.UUID, name string, detail string, domainName string, authTypes []rmsipauth.AuthType, username string, password string, allowedIPs []string) (*rmtrunk.Trunk, error)
	RegistrarV1TrunkList(ctx context.Context, pageToken string, pageSize uint64, filters map[rmtrunk.Field]any) ([]rmtrunk.Trunk, error)
	RegistrarV1TrunkGet(ctx context.Context, trunkID uuid.UUID) (*rmtrunk.Trunk, error)
	RegistrarV1TrunkGetByDomainName(ctx context.Context, domainName string) (*rmtrunk.Trunk, error)
	RegistrarV1TrunkDelete(ctx context.Context, trunkID uuid.UUID) (*rmtrunk.Trunk, error)
	RegistrarV1TrunkUpdateBasicInfo(ctx context.Context, trunkID uuid.UUID, name *string, detail *string, authTypes *[]rmsipauth.AuthType, username *string, password *string, allowedIPs *[]string) (*rmtrunk.Trunk, error)
	RegistrarV1TrunkCountByCustomerID(ctx context.Context, customerID uuid.UUID) (int, error)

	// route-manager dialroutes
	RouteV1DialrouteList(ctx context.Context, filters map[rmroute.Field]any, targetProviderIDs []uuid.UUID) ([]rmroute.Route, error)

	// route-manager providers
	RouteV1ProviderCreate(ctx context.Context, provierType rmprovider.Type, hostname string, techPrefix string, techPostfix string, techHeaders map[string]string, name string, detail string, codecs string) (*rmprovider.Provider, error)
	RouteV1ProviderGet(ctx context.Context, providerID uuid.UUID) (*rmprovider.Provider, error)
	RouteV1ProviderDelete(ctx context.Context, providerID uuid.UUID) (*rmprovider.Provider, error)
	RouteV1ProviderUpdate(
		ctx context.Context,
		providerID uuid.UUID,
		providerType *rmprovider.Type,
		hostname *string,
		techPrefix *string,
		techPostfix *string,
		techHeaders *map[string]string,
		name *string,
		detail *string,
		codecs *string,
	) (*rmprovider.Provider, error)
	RouteV1ProviderList(ctx context.Context, pageToken string, pageSize uint64) ([]rmprovider.Provider, error)
	RouteV1ProviderSetup(
		ctx context.Context,
		carrier string,
		name string,
		detail string,
		apiKey string,
	) (*rmprovider.Provider, error)

	// route-manager providercalls
	RouteV1ProviderCallCreate(
		ctx context.Context,
		customerID uuid.UUID,
		providerID uuid.UUID,
		flowID uuid.UUID,
		actions []fmaction.Action,
		source *commonaddress.Address,
		destinations []commonaddress.Address,
		anonymous string,
	) (*rmprovidercall.ProviderCall, error)
	RouteV1ProviderCallGet(ctx context.Context, providerCallID uuid.UUID) (*rmprovidercall.ProviderCall, error)
	RouteV1ProviderCallGets(ctx context.Context, pageToken string, pageSize uint64, filters map[rmprovidercall.Field]any) ([]rmprovidercall.ProviderCall, error)
	RouteV1ProviderCallDelete(ctx context.Context, providerCallID uuid.UUID) (*rmprovidercall.ProviderCall, error)
	RouteV1ProviderDiagnosisCreate(ctx context.Context, providerID uuid.UUID, customerID uuid.UUID, scenarios []rmdiagnosis.Scenario, destination string, source string, inboundNumberID uuid.UUID, observeInbound bool) (*rmdiagnosis.Diagnosis, error)
	RouteV1ProviderDiagnosisGet(ctx context.Context, providerID uuid.UUID, diagnosisID uuid.UUID) (*rmdiagnosis.Diagnosis, error)
	RouteV1ProviderDiagnosisGetLatest(ctx context.Context, providerID uuid.UUID) (*rmdiagnosis.Diagnosis, error)

	// route-manager routes
	RouteV1RouteCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		providerID uuid.UUID,
		priority int,
		target string,
	) (*rmroute.Route, error)
	RouteV1RouteGet(ctx context.Context, routeID uuid.UUID) (*rmroute.Route, error)
	RouteV1RouteDelete(ctx context.Context, routeID uuid.UUID) (*rmroute.Route, error)
	RouteV1RouteUpdate(
		ctx context.Context,
		routeID uuid.UUID,
		name *string,
		detail *string,
		providerID *uuid.UUID,
		priority *int,
		target *string,
	) (*rmroute.Route, error)
	RouteV1RouteList(ctx context.Context, pageToken string, pageSize uint64, filters map[rmroute.Field]any) ([]rmroute.Route, error)

	// schedule-manager schedule
	ScheduleV1ScheduleCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		cronExpr string,
		targetQueue string,
		targetURI string,
		targetMethod string,
		targetDataType string,
		targetData []byte,
		timeoutMS int,
		retryMax int,
		enabled bool,
	) (*smschedule.Schedule, error)
	ScheduleV1ScheduleGet(ctx context.Context, id uuid.UUID) (*smschedule.Schedule, error)
	ScheduleV1ScheduleGets(ctx context.Context, pageToken string, pageSize uint64, filters map[smschedule.Field]any) ([]smschedule.Schedule, error)
	ScheduleV1ScheduleUpdate(ctx context.Context, id uuid.UUID, fields map[smschedule.Field]any) (*smschedule.Schedule, error)
	ScheduleV1ScheduleDelete(ctx context.Context, id uuid.UUID) (*smschedule.Schedule, error)
	ScheduleV1ScheduleExecute(ctx context.Context, id uuid.UUID) (*smexecution.Execution, error)

	// schedule-manager execution
	ScheduleV1ExecutionGets(ctx context.Context, pageToken string, pageSize uint64, filters map[smexecution.Field]any) ([]smexecution.Execution, error)

	// storage-manager account
	StorageV1AccountCreate(ctx context.Context, customerID uuid.UUID) (*smaccount.Account, error)
	StorageV1AccountList(ctx context.Context, pageToken string, pageSize uint64, filters map[smaccount.Field]any) ([]smaccount.Account, error)
	StorageV1AccountGet(ctx context.Context, accountID uuid.UUID) (*smaccount.Account, error)
	StorageV1AccountDelete(ctx context.Context, fileID uuid.UUID, requestTimeout int) (*smaccount.Account, error)

	// storage-manager compressfile
	StorageV1CompressfileCreate(ctx context.Context, referenceIDs []uuid.UUID, fileIDs []uuid.UUID, requestTimeout int) (*smcompressfile.CompressFile, error)

	// storage-manager recording
	StorageV1RecordingGet(ctx context.Context, id uuid.UUID, requestTimeout int) (*smbucketfile.BucketFile, error)
	StorageV1RecordingPeaks(ctx context.Context, id uuid.UUID, requestTimeout int) (map[string]smrecordingpeak.RecordingFilePeak, error)
	StorageV1RecordingDelete(ctx context.Context, recordingID uuid.UUID) error

	// storage-manager file
	StorageV1FileCreate(
		ctx context.Context,
		customerID uuid.UUID,
		ownerID uuid.UUID,
		referenceType smfile.ReferenceType,
		referenceID uuid.UUID,
		fileType smfile.Type,
		name string,
		detail string,
		filename string,
		bucketName string,
		filepath string,
		requestTimeout int, // milliseconds
	) (*smfile.File, error)
	StorageV1FileCreateContent(
		ctx context.Context,
		customerID uuid.UUID,
		ownerID uuid.UUID,
		fileType smfile.Type,
		name string,
		detail string,
		filename string,
		contentType string,
		content []byte,
		requestTimeout int, // milliseconds
	) (*smfile.File, error)
	StorageV1FileCreateWithDelay(
		ctx context.Context,
		customerID uuid.UUID,
		ownerID uuid.UUID,
		referenceType smfile.ReferenceType,
		referenceID uuid.UUID,
		fileType smfile.Type,
		name string,
		detail string,
		filename string,
		bucketName string,
		filepath string,
		delay int, // milliseconds
	) error
	StorageV1FileGet(ctx context.Context, fileID uuid.UUID) (*smfile.File, error)
	StorageV1FileList(ctx context.Context, pageToken string, pageSize uint64, filters map[smfile.Field]any) ([]smfile.File, error)
	StorageV1FileDelete(ctx context.Context, fileID uuid.UUID, requestTimeout int) (*smfile.File, error)
	StorageV1FileDownloadURIRefresh(ctx context.Context, fileID uuid.UUID) (string, error)

	// tag-manager
	TagV1TagCreate(ctx context.Context, customerID uuid.UUID, name string, detail string) (*tmtag.Tag, error)
	TagV1TagUpdate(ctx context.Context, tagID uuid.UUID, name string, detail string) (*tmtag.Tag, error)
	TagV1TagDelete(ctx context.Context, tagID uuid.UUID) (*tmtag.Tag, error)
	TagV1TagGet(ctx context.Context, tagID uuid.UUID) (*tmtag.Tag, error)
	TagV1TagList(ctx context.Context, pageToken string, pageSize uint64, filters map[tmtag.Field]any) ([]tmtag.Tag, error)

	// talk-manager chat
	TalkV1ChatGet(ctx context.Context, chatID uuid.UUID) (*tkchat.Chat, error)
	TalkV1ChatCreate(ctx context.Context, customerID uuid.UUID, chatType tkchat.Type, name string, detail string, creatorType string, creatorID uuid.UUID, participants []talkparticipant.ParticipantInput) (*tkchat.Chat, error)
	TalkV1ChatDelete(ctx context.Context, chatID uuid.UUID) (*tkchat.Chat, error)
	TalkV1ChatUpdate(ctx context.Context, chatID uuid.UUID, name *string, detail *string) (*tkchat.Chat, error)
	TalkV1ChatList(ctx context.Context, filters map[string]any, pageToken string, pageSize uint64) ([]*tkchat.Chat, error)

	// talk-manager participant
	TalkV1ParticipantList(ctx context.Context, talkID uuid.UUID) ([]*talkparticipant.Participant, error)
	TalkV1ParticipantListWithFilters(ctx context.Context, filters map[string]any, pageToken string, pageSize uint64) ([]*talkparticipant.Participant, error)
	TalkV1ParticipantCreate(ctx context.Context, talkID uuid.UUID, ownerType string, ownerID uuid.UUID) (*talkparticipant.Participant, error)
	TalkV1ParticipantDelete(ctx context.Context, talkID uuid.UUID, participantID uuid.UUID) (*talkparticipant.Participant, error)

	// talk-manager message
	TalkV1MessageGet(ctx context.Context, messageID uuid.UUID) (*talkmessage.Message, error)
	TalkV1MessageCreate(ctx context.Context, chatID uuid.UUID, parentID *uuid.UUID, ownerType string, ownerID uuid.UUID, msgType talkmessage.Type, text string, medias []talkmessage.Media) (*talkmessage.Message, error)
	TalkV1MessageDelete(ctx context.Context, messageID uuid.UUID) (*talkmessage.Message, error)
	TalkV1MessageList(ctx context.Context, pageToken string, pageSize uint64) ([]*talkmessage.Message, error)
	TalkV1MessageListWithFilters(ctx context.Context, filters map[string]any, pageToken string, pageSize uint64) ([]*talkmessage.Message, error)
	TalkV1MentionList(ctx context.Context, customerID uuid.UUID, agentID uuid.UUID, pageToken string, pageSize uint64) ([]*talkmessage.Message, error)
	TalkV1MessageReactionCreate(ctx context.Context, messageID uuid.UUID, ownerType string, ownerID uuid.UUID, emoji string) (*talkmessage.Message, error)

	// talk-manager pin
	TalkV1PinCreate(ctx context.Context, customerID uuid.UUID, ownerType string, ownerID uuid.UUID, targetType tkpin.TargetType, targetID uuid.UUID) (*tkpin.Pin, error)
	TalkV1PinList(ctx context.Context, customerID uuid.UUID, ownerType string, ownerID uuid.UUID, targetType tkpin.TargetType, chatID uuid.UUID, pageToken string, pageSize uint64) ([]*tkpin.Pin, error)
	TalkV1PinDelete(ctx context.Context, pinID, customerID uuid.UUID, ownerType string, ownerID uuid.UUID) (*tkpin.Pin, error)

	// tts-manager speeches
	TTSV1SpeecheCreate(ctx context.Context, callID uuid.UUID, text string, language string, provider tmtts.Provider, voiceID string, timeout int) (*tmtts.TTS, error)

	// tts-manager streamings
	TTSV1StreamingCreate(
		ctx context.Context,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		referenceType tmstreaming.ReferenceType,
		referenceID uuid.UUID,
		language string,
		gender tmstreaming.Gender,
		direction tmstreaming.Direction,
	) (*tmstreaming.Streaming, error)
	TTSV1StreamingDelete(ctx context.Context, streamingID uuid.UUID) (*tmstreaming.Streaming, error)
	TTSV1StreamingSayInit(ctx context.Context, podID string, streamingID uuid.UUID, messageID uuid.UUID) (*tmstreaming.Streaming, error)
	TTSV1StreamingSayAdd(ctx context.Context, podID string, streamingID uuid.UUID, messageID uuid.UUID, text string) error
	TTSV1StreamingSayFinish(ctx context.Context, podID string, streamingID uuid.UUID, messageID uuid.UUID) (*tmstreaming.Streaming, error)
	TTSV1StreamingSayStop(ctx context.Context, podID string, streamingID uuid.UUID) error

	// tts-manager speakings
	TTSV1SpeakingCreate(ctx context.Context, customerID uuid.UUID, referenceType tmstreaming.ReferenceType, referenceID uuid.UUID, language string, provider string, voiceID string, direction tmstreaming.Direction) (*tmspeaking.Speaking, error)
	TTSV1SpeakingGet(ctx context.Context, speakingID uuid.UUID) (*tmspeaking.Speaking, error)
	TTSV1SpeakingGets(ctx context.Context, pageToken string, pageSize uint64, filters map[tmspeaking.Field]any) ([]*tmspeaking.Speaking, error)
	TTSV1SpeakingSay(ctx context.Context, podID string, speakingID uuid.UUID, text string) (*tmspeaking.Speaking, error)
	TTSV1SpeakingFlush(ctx context.Context, podID string, speakingID uuid.UUID) (*tmspeaking.Speaking, error)
	TTSV1SpeakingStop(ctx context.Context, podID string, speakingID uuid.UUID) (*tmspeaking.Speaking, error)
	TTSV1SpeakingDelete(ctx context.Context, speakingID uuid.UUID) (*tmspeaking.Speaking, error)

	// transcribe-manager
	TranscribeV1TranscribeGet(ctx context.Context, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error)
	TranscribeV1TranscribeList(ctx context.Context, pageToken string, pageSize uint64, filters map[tmtranscribe.Field]any) ([]tmtranscribe.Transcribe, error)
	TranscribeV1TranscribeHealthCheck(ctx context.Context, hostID uuid.UUID, id uuid.UUID, delay int, retryCount int) error
	TranscribeV1TranscribeStart(
		ctx context.Context,
		id uuid.UUID,
		customerID uuid.UUID,
		activeflowID uuid.UUID,
		onEndFlowID uuid.UUID,
		referenceType tmtranscribe.ReferenceType,
		referenceID uuid.UUID,
		language string,
		direction tmtranscribe.Direction,
		provider tmtranscribe.Provider,
		timeout int,
	) (*tmtranscribe.Transcribe, error)
	TranscribeV1TranscribeStop(ctx context.Context, hostID uuid.UUID, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error)
	TranscribeV1TranscribeDelete(ctx context.Context, transcribeID uuid.UUID) (*tmtranscribe.Transcribe, error)
	TranscribeV1TranscriptList(ctx context.Context, pageToken string, pageSize uint64, filters map[tmtranscript.Field]any) ([]tmtranscript.Transcript, error)

	// transfer-manager
	TransferV1TransferStart(ctx context.Context, transferType tmtransfer.Type, transfererCallID uuid.UUID, transfereeAddresses []commonaddress.Address) (*tmtransfer.Transfer, error)

	// timeline-manager events
	TimelineV1EventList(ctx context.Context, req *tmevent.EventListRequest) (*tmevent.EventListResponse, error)
	TimelineV1AggregatedEventList(ctx context.Context, req *tmevent.AggregatedEventListRequest) (*tmevent.AggregatedEventListResponse, error)
	TimelineV1CorrelationGet(ctx context.Context, resourceID uuid.UUID) (*tmcorrelation.Correlation, error)

	// timeline-manager peer_events
	TimelineV1PeerEventList(ctx context.Context, req *tmpeerevent.PeerEventListRequest) (*tmpeerevent.PeerEventListResponse, error)

	// timeline-manager analyses
	TimelineV1AnalysisCreate(ctx context.Context, customerID uuid.UUID, activeflowID uuid.UUID, reanalyze bool) (*tmanalysis.Analysis, error)
	TimelineV1AnalysisGet(ctx context.Context, customerID uuid.UUID, analysisID uuid.UUID) (*tmanalysis.Analysis, error)
	TimelineV1AnalysisList(ctx context.Context, customerID uuid.UUID, pageToken string, pageSize uint64, filters map[tmanalysis.Field]any) ([]tmanalysis.Analysis, error)
	TimelineV1AnalysisDelete(ctx context.Context, customerID uuid.UUID, analysisID uuid.UUID) (*tmanalysis.Analysis, error)

	// timeline-manager sip
	TimelineV1SIPAnalysisGet(ctx context.Context, callID uuid.UUID, sipCallID string, fromTime, toTime string) (*tmsipmessage.SIPAnalysisResponse, error)
	TimelineV1SIPPcapGet(ctx context.Context, callID uuid.UUID, sipCallID string, fromTime, toTime string) ([]byte, error)

	// rag-manager query
	RagV1RagQuery(ctx context.Context, ragID uuid.UUID, queryText string, topK int) (*rmquery.Response, error)

	// rag-manager rags
	RagV1RagCreate(ctx context.Context, customerID uuid.UUID, name, description string, storageFileIDs []uuid.UUID, sourceURLs []string) (*rmrag.Rag, error)
	RagV1RagGet(ctx context.Context, id uuid.UUID) (*rmrag.Rag, error)
	RagV1RagGets(ctx context.Context, pageToken string, pageSize uint64, filters map[rmrag.Field]any) ([]*rmrag.Rag, error)
	RagV1RagUpdate(ctx context.Context, id uuid.UUID, fields map[rmrag.Field]any) (*rmrag.Rag, error)
	RagV1RagDelete(ctx context.Context, id uuid.UUID) error
	RagV1RagAddSources(ctx context.Context, ragID uuid.UUID, storageFileIDs []uuid.UUID, sourceURLs []string) (*rmrag.Rag, error)
	RagV1RagRemoveSource(ctx context.Context, ragID, sourceID uuid.UUID) (*rmrag.Rag, error)

	// webhook-manager webhooks
	WebhookV1WebhookSend(ctx context.Context, customerID uuid.UUID, dataType wmwebhook.DataType, messageType string, messageData []byte) error
	WebhookV1WebhookSendToDestination(ctx context.Context, customerID uuid.UUID, destination string, method wmwebhook.MethodType, dataType wmwebhook.DataType, messageData []byte) error

	// push-manager devices
	PushV1DeviceCreate(ctx context.Context, customerID, agentID uuid.UUID, platform pmdevice.Platform, token string) (*pmdevice.Device, error)
	PushV1DeviceGet(ctx context.Context, id uuid.UUID) (*pmdevice.Device, error)
	PushV1DeviceDelete(ctx context.Context, id uuid.UUID) (*pmdevice.Device, error)
	PushV1DeviceList(ctx context.Context, customerID, agentID uuid.UUID) ([]pmdevice.Device, error)

	// push-manager notification settings
	PushV1SettingsGet(ctx context.Context, customerID, agentID uuid.UUID) (*pmsettings.Settings, error)
	PushV1SettingsUpdate(ctx context.Context, customerID, agentID uuid.UUID, kinds map[pmnotification.Kind]bool) (*pmsettings.Settings, error)
	PushV1MuteAdd(ctx context.Context, customerID, agentID, chatID uuid.UUID) (*pmsettings.Settings, error)
	PushV1MuteRemove(ctx context.Context, customerID, agentID, chatID uuid.UUID) (*pmsettings.Settings, error)

	// push-manager notifications
	PushV1NotificationSend(ctx context.Context, customerID, agentID, deviceID uuid.UUID, kind pmnotification.Kind, data map[string]string) (*pmnotification.SendResult, error)

	// interpret-manager interprets
	InterpretV1InterpretCreate(ctx context.Context, customerID, activeflowID, callID uuid.UUID, opts interpret.Options) (*interpret.Interpret, error)
	InterpretV1InterpretCreateForConfbridge(ctx context.Context, customerID, activeflowID, confbridgeID, originCallID uuid.UUID, originOpts *interpret.Options, peerOpts *interpret.Options) ([]*interpret.Interpret, error)
	InterpretV1InterpretGet(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	InterpretV1InterpretList(ctx context.Context, pageToken string, pageSize uint64, filters map[interpret.Field]any) ([]interpret.Interpret, error)
	InterpretV1InterpretStop(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	InterpretV1InterpretStopByCall(ctx context.Context, callID uuid.UUID) (*interpret.Interpret, error)
	InterpretV1InterpretStopByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error)
	InterpretV1InterpretDelete(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error)
	InterpretV1UtteranceList(ctx context.Context, interpretID uuid.UUID, pageToken string, pageSize uint64) ([]utterance.Utterance, error)

	// call-manager volume
	CallV1CallVolumeSet(ctx context.Context, callID uuid.UUID, rxGain float64) error
	CallV1CallJoinVolumeSet(ctx context.Context, callID uuid.UUID, rxGain float64) error

	// webchat-manager widgets
	WebchatV1WidgetCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		sessionIdleTimeout int,
		runMessageFlowAfterSessionFlow bool,
		themeConfig *wcwidget.ThemeConfig,
	) (*wcwidget.Widget, error)
	WebchatV1WidgetGet(ctx context.Context, id uuid.UUID) (*wcwidget.Widget, error)
	WebchatV1WidgetList(ctx context.Context, pageToken string, pageSize uint64, filters map[wcwidget.Field]any) ([]*wcwidget.Widget, error)
	WebchatV1WidgetUpdate(
		ctx context.Context,
		id uuid.UUID,
		name string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		sessionIdleTimeout int,
		runMessageFlowAfterSessionFlow *bool,
		themeConfig *wcwidget.ThemeConfig,
	) (*wcwidget.Widget, error)
	WebchatV1WidgetDelete(ctx context.Context, id uuid.UUID) (*wcwidget.Widget, error)
	WebchatV1WidgetDirectHashRegenerate(ctx context.Context, id uuid.UUID) (*wcwidget.Widget, error)

	// poppy-manager poppies
	PoppyV1PoppyCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
	) (*pmpoppy.Poppy, error)
	PoppyV1PoppyGet(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error)
	PoppyV1PoppyGetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error)
	PoppyV1PoppyList(ctx context.Context, pageToken string, pageSize uint64, filters map[pmpoppy.Field]any) ([]*pmpoppy.Poppy, error)
	PoppyV1PoppyUpdate(
		ctx context.Context,
		customerID uuid.UUID,
		id uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		status *pmpoppy.Status,
		blockedClientIDs *[]string,
		signIn pmpoppy.SignInChange,
	) (*pmpoppy.Poppy, error)
	PoppyV1PoppyDelete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.Poppy, error)
	PoppyV1PoppyDocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*pmpoppy.Documents, error)
	PoppyV1PoppyDomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*pmpoppy.DomainCheckResult, error)
	PoppyV1PoppySigningKeyRotate(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID, revokePrevious bool) (*pmsignin.KeyRotation, error)
	PoppyV1PoppyGrantsRevoke(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID) (*pmsignin.GrantsRevocation, error)
	PoppyV1PoppyPublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*pmpoppy.Documents, error)
	PoppyV1PoppyPublicState(ctx context.Context, id uuid.UUID) (*pmpoppy.PublicState, error)

	// poppy-manager sign-in
	PoppyV1PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*pmsignin.PublicKey, error)
	PoppyV1PoppyTokenSign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*pmsignin.SignedToken, error)
	PoppyV1PoppyAuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, scopes []string, redirectURI string, codeChallenge string) (*pmsignin.IssuedCode, error)
	PoppyV1PoppyAuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*pmsignin.TokenGrant, error)
	PoppyV1PoppyDeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*pmsignin.DeviceAuthorization, error)
	PoppyV1PoppyDeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*pmsignin.DeviceRequest, error)
	PoppyV1PoppyDeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, scopes []string) (*pmsignin.DeviceRequest, error)
	PoppyV1PoppyDeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*pmsignin.DeviceRequest, error)
	PoppyV1PoppyDeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*pmsignin.TokenGrant, error)
	PoppyV1PoppyRefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*pmsignin.TokenGrant, error)
	PoppyV1PoppyRefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error
	PoppyV1PoppyGrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*pmsignin.Grant, error)

	// webchat-manager poppies
	WebchatV1PoppyCreate(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
	) (*wcpoppy.Poppy, error)
	WebchatV1PoppyGet(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error)
	WebchatV1PoppyGetFresh(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error)
	WebchatV1PoppyList(ctx context.Context, pageToken string, pageSize uint64, filters map[wcpoppy.Field]any) ([]*wcpoppy.Poppy, error)
	WebchatV1PoppyUpdate(
		ctx context.Context,
		customerID uuid.UUID,
		id uuid.UUID,
		name string,
		organizationName string,
		agentDescription string,
		domains []string,
		sessionFlowID uuid.UUID,
		messageFlowID uuid.UUID,
		status *wcpoppy.Status,
		blockedClientIDs *[]string,
		signIn wcpoppy.SignInChange,
	) (*wcpoppy.Poppy, error)
	WebchatV1PoppyDelete(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.Poppy, error)
	WebchatV1PoppyDocumentsGenerate(ctx context.Context, customerID uuid.UUID, id uuid.UUID, domain string) (*wcpoppy.Documents, error)
	WebchatV1PoppyDomainCheck(ctx context.Context, customerID uuid.UUID, id uuid.UUID) (*wcpoppy.DomainCheckResult, error)
	WebchatV1PoppySigningKeyRotate(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID, revokePrevious bool) (*wcsignin.KeyRotation, error)
	WebchatV1PoppyGrantsRevoke(ctx context.Context, customerID uuid.UUID, poppyID uuid.UUID) (*wcsignin.GrantsRevocation, error)
	WebchatV1PoppyPublicDocuments(ctx context.Context, id uuid.UUID, domain string) (*wcpoppy.Documents, error)
	WebchatV1PoppyPublicState(ctx context.Context, id uuid.UUID) (*wcpoppy.PublicState, error)

	// webchat-manager poppy sign-in
	WebchatV1PoppyKeyList(ctx context.Context, poppyID uuid.UUID) ([]*wcsignin.PublicKey, error)
	WebchatV1PoppyTokenSign(ctx context.Context, poppyID uuid.UUID, claims map[string]any) (*wcsignin.SignedToken, error)
	WebchatV1PoppyAuthorizationCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, phoneNumber string, scopes []string, redirectURI string, codeChallenge string) (*wcsignin.IssuedCode, error)
	WebchatV1PoppyAuthorizationCodeRedeem(ctx context.Context, poppyID uuid.UUID, code string, clientID string, redirectURI string, codeVerifier string) (*wcsignin.TokenGrant, error)
	WebchatV1PoppyDeviceCodeCreate(ctx context.Context, poppyID uuid.UUID, clientID string, scopes []string) (*wcsignin.DeviceAuthorization, error)
	WebchatV1PoppyDeviceCodeLookup(ctx context.Context, poppyID uuid.UUID, userCode string) (*wcsignin.DeviceRequest, error)
	WebchatV1PoppyDeviceCodeApprove(ctx context.Context, poppyID uuid.UUID, userCode string, phoneNumber string, scopes []string) (*wcsignin.DeviceRequest, error)
	WebchatV1PoppyDeviceCodeDeny(ctx context.Context, poppyID uuid.UUID, userCode string) (*wcsignin.DeviceRequest, error)
	WebchatV1PoppyDeviceCodePoll(ctx context.Context, poppyID uuid.UUID, deviceCode string, clientID string) (*wcsignin.TokenGrant, error)
	WebchatV1PoppyRefreshTokenRotate(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string, scopes []string) (*wcsignin.TokenGrant, error)
	WebchatV1PoppyRefreshTokenRevoke(ctx context.Context, poppyID uuid.UUID, refreshToken string, clientID string) error
	WebchatV1PoppyGrantGet(ctx context.Context, poppyID uuid.UUID, grantID uuid.UUID) (*wcsignin.Grant, error)

	// webchat-manager sessions
	WebchatV1SessionCreate(ctx context.Context, id uuid.UUID, customerID uuid.UUID, widgetID uuid.UUID, pageURL string, referrer string) (*wcsession.Session, error)
	WebchatV1SessionGet(ctx context.Context, id uuid.UUID) (*wcsession.Session, error)
	WebchatV1SessionList(ctx context.Context, pageToken string, pageSize uint64, filters map[wcsession.Field]any) ([]*wcsession.Session, error)
	WebchatV1SessionDelete(ctx context.Context, id uuid.UUID) (*wcsession.Session, error)
	WebchatV1SessionEnd(ctx context.Context, id uuid.UUID) (*wcsession.Session, error)

	// webchat-manager messages
	WebchatV1MessageCreate(
		ctx context.Context,
		customerID uuid.UUID,
		sessionID uuid.UUID,
		direction wcmessage.Direction,
		senderID uuid.UUID,
		text string,
	) (*wcmessage.Message, error)
	WebchatV1MessageGet(ctx context.Context, id uuid.UUID) (*wcmessage.Message, error)
	WebchatV1MessageList(ctx context.Context, pageToken string, pageSize uint64, filters map[wcmessage.Field]any) ([]*wcmessage.Message, error)
	WebchatV1MessageDelete(ctx context.Context, id uuid.UUID) (*wcmessage.Message, error)
}

type requestHandler struct {
	sock sockhandler.SockHandler

	publisher commonoutline.ServiceName

	utilHandler utilhandler.UtilHandler

	cb circuitbreakerhandler.CircuitBreakerHandler
}

// NewRequestHandler create RequesterHandler
func NewRequestHandler(sock sockhandler.SockHandler, publisher commonoutline.ServiceName) RequestHandler {
	namespace := commonoutline.GetMetricNameSpace(publisher)
	initPrometheus(namespace)

	h := &requestHandler{
		sock: sock,

		publisher:   publisher,
		utilHandler: utilhandler.NewUtilHandler(),
		cb:          circuitbreakerhandler.NewCircuitBreakerHandler(namespace),
	}

	return h
}
