package conversation

// list of conversation event types
const (
	EventTypeConversationCreated string = "conversation_created" // the conversation created.
	EventTypeConversationUpdated string = "conversation_updated" // the conversation updated.
	EventTypeConversationDeleted string = "conversation_deleted" // the conversation deleted.

	EventTypeConversationHandoffUpdated string = "conversation_handoff_updated" // the handoff or the responder of the conversation changed.
)
