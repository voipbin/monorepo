package outline

import "strings"

// ServiceName type define
type ServiceName string

// list of service names
// this will be used to event publisher name as well.
const (
	ServiceNameAsteriskProxy ServiceName = "asterisk-proxy"

	ServiceNameAgentManager        ServiceName = "agent-manager"
	ServiceNameAIManager           ServiceName = "ai-manager"
	ServiceNameAPIManager          ServiceName = "api-manager"
	ServiceNameBillingManager      ServiceName = "billing-manager"
	ServiceNameCallManager         ServiceName = "call-manager"
	ServiceNameCampaignManager     ServiceName = "campaign-manager"
	ServiceNameContactManager      ServiceName = "contact-manager"
	ServiceNameConferenceManager   ServiceName = "conference-manager"
	ServiceNameConversationManager ServiceName = "conversation-manager"
	ServiceNameCustomerManager     ServiceName = "customer-manager"
	ServiceNameDirectManager       ServiceName = "direct-manager"
	ServiceNameEmailManager        ServiceName = "email-manager"
	ServiceNameFlowManager         ServiceName = "flow-manager"
	ServiceNameHookManager         ServiceName = "hook-manager"
	ServiceNameInterpretManager    ServiceName = "interpret-manager"
	ServiceNameMessageManager      ServiceName = "message-manager"
	ServiceNameNumberManager       ServiceName = "number-manager"
	ServiceNameOutdialManager      ServiceName = "outdial-manager"
	ServiceNamePipecatManager      ServiceName = "pipecat-manager"
	ServiceNamePoppyManager        ServiceName = "poppy-manager"
	ServiceNamePushManager         ServiceName = "push-manager"
	ServiceNameQueueManager        ServiceName = "queue-manager"
	ServiceNameRagManager          ServiceName = "rag-manager"
	ServiceNameRegistrarManager    ServiceName = "registrar-manager"
	ServiceNameRouteManager        ServiceName = "route-manager"
	ServiceNameScheduleManager     ServiceName = "schedule-manager"
	ServiceNameSentinelManager     ServiceName = "sentinel-manager"
	ServiceNameStorageManager      ServiceName = "storage-manager"
	ServiceNameTagManager          ServiceName = "tag-manager"
	ServiceNameTalkManager         ServiceName = "talk-manager"
	ServiceNameTimelineManager     ServiceName = "timeline-manager"
	ServiceNameTranscribeManager   ServiceName = "transcribe-manager"
	ServiceNameTransferManager     ServiceName = "transfer-manager"
	ServiceNameTTSManager          ServiceName = "tts-manager"
	ServiceNameWebchatManager      ServiceName = "webchat-manager"
	ServiceNameWebhookManager      ServiceName = "webhook-manager"
)

// GetMetricNameSpace returns the metric namespace of the given service name for the prometheus metric namespace.
func GetMetricNameSpace(serviceName ServiceName) string {
	return strings.ReplaceAll(string(serviceName), "-", "_")
}
