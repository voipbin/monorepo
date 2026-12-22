package conversationhandler

//go:generate mockgen -package conversationhandler -destination ./mock_conversationhandler.go -source main.go -build_flags=-mod=mod

import (
	"context"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	emmemail "monorepo/bin-email-manager/models/email"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/kakaotalkhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
	"monorepo/bin-conversation-manager/pkg/messagehandler"
	"monorepo/bin-conversation-manager/pkg/smshandler"
	"monorepo/bin-conversation-manager/pkg/whatsapphandler"
)

// ConversationHandler defines
type ConversationHandler interface {
	Create(
		ctx context.Context,
		customerID uuid.UUID,
		name string,
		detail string,
		conversationType conversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
	) (*conversation.Conversation, error)
	Get(ctx context.Context, id uuid.UUID) (*conversation.Conversation, error)
	// GetOrCreateBySelfAndPeer looks up a Conversation and creates one on a
	// miss (round-12 correction, contact-case-management design §4.5).
	// Creating on a miss is correct here because this is only called from
	// the agent-send path, where a real message is genuinely about to be
	// sent.
	GetOrCreateBySelfAndPeer(
		ctx context.Context,
		customerID uuid.UUID,
		conversationType conversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
	) (*conversation.Conversation, error)
	// CreateAndExecuteFlow creates a brand-new Conversation (self/peer
	// are expected to be unique per call, e.g. a webchat Session.ID as
	// peer -- this is NOT a get-or-create) and immediately Create+Executes
	// an activeflow against it (ReferenceType=Conversation). Used by
	// bin-webchat-manager's sessionhandler.Create at webchat session-create
	// time to trigger Widget.SessionFlowID (design doc
	// 2026-07-17-webchat-widget-session-message-flow-split-design.md §3.3):
	// bin-conversation-manager, not bin-webchat-manager, owns Flow
	// trigger Create+Execute for SessionFlowID, matching every other
	// channel's existing pattern (executeActiveflow).
	CreateAndExecuteFlow(
		ctx context.Context,
		customerID uuid.UUID,
		flowID uuid.UUID,
		conversationType conversation.Type,
		dialogID string,
		self commonaddress.Address,
		peer commonaddress.Address,
		onCompleteFlowID uuid.UUID,
	) (*conversation.Conversation, error)
	List(ctx context.Context, pageToken string, pageSize uint64, filters map[conversation.Field]any) ([]*conversation.Conversation, error)
	// GetByTypeAndDialogID(ctx context.Context, conversationType conversation.Type, dialogID string) (*conversation.Conversation, error)
	Update(ctx context.Context, id uuid.UUID, fields map[conversation.Field]any) (*conversation.Conversation, error)
	// UpdateMetadata is a dedicated, whole-struct-replace update for
	// Metadata, deliberately NOT reachable via the general Update
	// partial-update field allowlist (contact-case-management design
	// §4.3/§4.4/§4.5). Never publishes a webhook event -- Metadata is
	// purely internal case-linking plumbing.
	UpdateMetadata(ctx context.Context, id uuid.UUID, metadata conversation.Metadata) (*conversation.Conversation, error)

	Hook(ctx context.Context, uri string, method string, signature string, data []byte) error
	HookVerify(ctx context.Context, uri string, mode string, verifyToken string, challenge string) (string, error)
	Event(ctx context.Context, conversationType conversation.Type, data []byte) error
	EmailEventSent(ctx context.Context, e *emmemail.Email) error
	EmailEventUpdated(ctx context.Context, e *emmemail.Email) error

	MessageSendByAgent(ctx context.Context, conversationID uuid.UUID, text string, medias []media.Media, agentID uuid.UUID) (*message.Message, error)
	MessageSend(ctx context.Context, conversationID uuid.UUID, text string, medias []media.Media) (*message.Message, error)

	// ExecuteFlow runs the flow for the message of the conversation, unless an agent owns the
	// conversation. A nil flowID runs no flow.
	ExecuteFlow(ctx context.Context, cv *conversation.Conversation, m *message.Message, flowID uuid.UUID, poppyVariables map[string]string) error
}

// conversationHandler defines
type conversationHandler struct {
	utilHandler   utilhandler.UtilHandler
	db            dbhandler.DBHandler
	notifyHandler notifyhandler.NotifyHandler
	reqHandler    requesthandler.RequestHandler

	accountHandler   accounthandler.AccountHandler
	messageHandler   messagehandler.MessageHandler
	lineHandler      linehandler.LineHandler
	smsHandler       smshandler.SMSHandler
	whatsappHandler  whatsapphandler.WhatsAppHandler
	kakaotalkHandler kakaotalkhandler.KakaoTalkHandler
}

// NewConversationHandler returns a new ConversationHandler
func NewConversationHandler(
	db dbhandler.DBHandler,
	notifyHandler notifyhandler.NotifyHandler,
	reqHandler requesthandler.RequestHandler,
	accountHandler accounthandler.AccountHandler,
	messageHandler messagehandler.MessageHandler,
	lineHandler linehandler.LineHandler,
	smsHandler smshandler.SMSHandler,
	whatsappHandler whatsapphandler.WhatsAppHandler,
	kakaotalkHandler kakaotalkhandler.KakaoTalkHandler,
) ConversationHandler {
	return &conversationHandler{
		utilHandler:   utilhandler.NewUtilHandler(),
		db:            db,
		notifyHandler: notifyHandler,
		reqHandler:    reqHandler,

		accountHandler: accountHandler,
		messageHandler: messageHandler,

		lineHandler:      lineHandler,
		smsHandler:       smsHandler,
		whatsappHandler:  whatsappHandler,
		kakaotalkHandler: kakaotalkHandler,
	}
}

// list of variables
const (
	variableConversationSelfName       = "voipbin.conversation.self.name"
	variableConversationSelfDetail     = "voipbin.conversation.self.detail"
	variableConversationSelfTarget     = "voipbin.conversation.self.target"
	variableConversationSelfTargetName = "voipbin.conversation.self.target_name"
	variableConversationSelfType       = "voipbin.conversation.self.type"

	variableConversationPeerName       = "voipbin.conversation.peer.name"
	variableConversationPeerDetail     = "voipbin.conversation.peer.detail"
	variableConversationPeerTarget     = "voipbin.conversation.peer.target"
	variableConversationPeerTargetName = "voipbin.conversation.peer.target_name"
	variableConversationPeerType       = "voipbin.conversation.peer.type"

	variableConversationID      = "voipbin.conversation.id"
	variableConversationOwnerID = "voipbin.conversation.owner_id"

	// conversation_message
	variableConversationMessageID        = "voipbin.conversation_message.id"
	variableConversationMessageText      = "voipbin.conversation_message.text"
	variableConversationMessageDirection = "voipbin.conversation_message.direction"
)

// ExecuteMode defines how an inbound message on a conversation should be processed.
type ExecuteMode string

const (
	ExecuteModeNone  ExecuteMode = ""      // reserved; not currently produced by getExecuteMode
	ExecuteModeAgent ExecuteMode = "agent" // conversation owned by an agent — skip flow trigger
	ExecuteModeFlow  ExecuteMode = "flow"  // default — trigger the registered flow per cv.Type
)
