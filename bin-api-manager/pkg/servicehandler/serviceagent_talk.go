package servicehandler

import (
	"context"
	"fmt"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tkchat "monorepo/bin-talk-manager/models/chat"
	tkmessage "monorepo/bin-talk-manager/models/message"
	tkparticipant "monorepo/bin-talk-manager/models/participant"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// ServiceAgentTalkChatGet gets a chat by ID
func (h *serviceHandler) ServiceAgentTalkChatGet(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID) (*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - agent must have access to the chat
	// Public "talk" type chats are accessible to all agents in the customer
	// For group/direct chats, agent must be a participant
	if !h.canAccessChat(ctx, a.AgentID(), a.CustomerID, chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Get chat
	tmp, err := h.talkGet(ctx, chatID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get chat.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkChatList gets list of chats where the agent is a participant
// Returns only chats where the agent has joined (talk, group, or direct types)
func (h *serviceHandler) ServiceAgentTalkChatList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	// Get chats where agent is a participant
	filters := map[string]any{
		"owner_type": "agent",
		"owner_id":   a.AgentID().String(),
		"deleted":    false,
	}
	chats, err := h.reqHandler.TalkV1ChatList(ctx, filters, token, size)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get chats.")
	}

	// Convert to webhook messages
	res := []*tkchat.WebhookMessage{}
	for _, c := range chats {
		res = append(res, c.ConvertWebhookMessage())
	}

	return res, nil
}

// ServiceAgentTalkChannelList gets all public "talk" type channels for the customer
// Returns all public channels regardless of agent participation (for discovery/joining)
func (h *serviceHandler) ServiceAgentTalkChannelList(ctx context.Context, a *auth.AuthIdentity, size uint64, token string) ([]*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	// Get all public talk-type channels for the customer
	filters := map[string]any{
		"customer_id": a.CustomerID.String(),
		"type":        string(tkchat.TypeTalk),
		"deleted":     false,
	}
	channels, err := h.reqHandler.TalkV1ChatList(ctx, filters, token, size)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get channels.")
	}

	// Convert to webhook messages
	res := []*tkchat.WebhookMessage{}
	for _, c := range channels {
		res = append(res, c.ConvertWebhookMessage())
	}

	return res, nil
}

// ServiceAgentTalkCreate creates a new talk
func (h *serviceHandler) ServiceAgentTalkChatCreate(ctx context.Context, a *auth.AuthIdentity, talkType tkchat.Type, name string, detail string, participants []tkparticipant.ParticipantInput) (*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	for _, participant := range participants {
		if participant.OwnerID == a.AgentID() {
			continue
		}
		if err := h.talkVerifyOwnerCustomer(ctx, participant.OwnerID, a.CustomerID); err != nil {
			return nil, err
		}
	}

	// Create talk via RPC with name, detail, and participants
	// Agent is automatically added as first participant by talk-manager
	tmp, err := h.reqHandler.TalkV1ChatCreate(ctx, a.CustomerID, talkType, name, detail, "agent", a.AgentID(), participants)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not create talk.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkChatUpdate updates a chat's name and/or detail
func (h *serviceHandler) ServiceAgentTalkChatUpdate(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, name *string, detail *string) (*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - must be a participant to modify
	if !h.isParticipantOfTalk(ctx, a.AgentID(), chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Update chat via RPC
	tmp, err := h.reqHandler.TalkV1ChatUpdate(ctx, chatID, name, detail)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not update talk.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkChatDelete deletes a chat
func (h *serviceHandler) ServiceAgentTalkChatDelete(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID) (*tkchat.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - must be a participant to delete
	if !h.isParticipantOfTalk(ctx, a.AgentID(), chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Delete chat via RPC
	tmp, err := h.reqHandler.TalkV1ChatDelete(ctx, chatID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not delete talk.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkChatJoin allows an agent to join a "talk" type chat (public channel)
func (h *serviceHandler) ServiceAgentTalkChatJoin(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID) (*tkparticipant.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Get the chat to verify it's a "talk" type
	chat, err := h.talkGet(ctx, chatID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get chat.")
	}

	// Only allow joining "talk" type chats (public channels)
	if chat.Type != tkchat.TypeTalk {
		return nil, fmt.Errorf("%w: only talk-type chats can be joined", serviceerrors.ErrInvalidArgument)
	}

	// Verify chat belongs to the same customer
	if chat.CustomerID != a.CustomerID {
		return nil, fmt.Errorf("%w: chat does not belong to agent's customer", serviceerrors.ErrPermissionDenied)
	}

	// Add the agent as a participant (using their own ID)
	tmp, err := h.reqHandler.TalkV1ParticipantCreate(ctx, chatID, "agent", a.AgentID())
	if err != nil {
		return nil, errors.Wrapf(err, "Could not join chat.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkParticipantList gets list of participants in a chat
func (h *serviceHandler) ServiceAgentTalkParticipantList(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID) ([]*tkparticipant.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - agent must have access to the chat
	// Public "talk" type chats are accessible to all agents in the customer
	// For group/direct chats, agent must be a participant
	if !h.canAccessChat(ctx, a.AgentID(), a.CustomerID, chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Get participants via RPC
	participants, err := h.reqHandler.TalkV1ParticipantList(ctx, chatID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get participants.")
	}

	// Convert to webhook messages
	res := []*tkparticipant.WebhookMessage{}
	for _, p := range participants {
		res = append(res, p.ConvertWebhookMessage())
	}

	return res, nil
}

// ServiceAgentTalkParticipantCreate adds a participant to a chat
func (h *serviceHandler) ServiceAgentTalkParticipantCreate(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, ownerType string, ownerID uuid.UUID) (*tkparticipant.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - must be a participant OR joining a public "talk" type chat
	// For "talk" type chats (public channels): anyone in the customer can add themselves (join)
	// For group/direct chats: only existing participants can add others
	chat, ok := h.canAddParticipant(ctx, a, chatID, ownerType, ownerID)
	if !ok {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// the added owner must be of the chat's customer
	if ownerID == a.AgentID() {
		if chat.CustomerID != a.CustomerID {
			return nil, serviceerrors.ErrPermissionDenied
		}
	} else if err := h.talkVerifyOwnerCustomer(ctx, ownerID, chat.CustomerID); err != nil {
		return nil, err
	}

	// Add participant via RPC
	tmp, err := h.reqHandler.TalkV1ParticipantCreate(ctx, chatID, ownerType, ownerID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not add participant.")
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkParticipantDelete removes a participant from a chat
func (h *serviceHandler) ServiceAgentTalkParticipantDelete(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, participantID uuid.UUID) (*tkparticipant.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission - must be a participant to remove others
	if !h.isParticipantOfTalk(ctx, a.AgentID(), chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Delete participant via RPC.
	// The backend replies with 204 No Content on success, which the RPC client
	// surfaces as (nil, nil) -- there is no participant body to convert in that case.
	tmp, err := h.reqHandler.TalkV1ParticipantDelete(ctx, chatID, participantID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not delete participant.")
	}
	if tmp == nil {
		return nil, nil
	}

	res := tmp.ConvertWebhookMessage()
	return res, nil
}

// ServiceAgentTalkMessageGet gets a message by ID
func (h *serviceHandler) ServiceAgentTalkMessageGet(ctx context.Context, a *auth.AuthIdentity, messageID uuid.UUID) (*tkmessage.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Get message
	tmp, err := h.talkMessageGet(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get message.")
	}

	// Check permission - agent must have access to the chat
	// Public "talk" type chats are accessible to all agents in the customer
	// For group/direct chats, agent must be a participant
	if !h.canAccessChat(ctx, a.AgentID(), a.CustomerID, tmp.ChatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Convert to WebhookMessage
	res, err := tmp.ConvertWebhookMessage()
	if err != nil {
		return nil, errors.Wrapf(err, "Could not convert message.")
	}
	res.ClearDeletedContent()

	return res, nil
}

// ServiceAgentTalkMessageList gets list of messages for a specific chat
func (h *serviceHandler) ServiceAgentTalkMessageList(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, size uint64, token string) ([]*tkmessage.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	if token == "" {
		token = h.utilHandler.TimeGetCurTime()
	}

	// Check permission - agent must have access to the chat
	// Public "talk" type chats are accessible to all agents in the customer
	// For group/direct chats, agent must be a participant
	if !h.canAccessChat(ctx, a.AgentID(), a.CustomerID, chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Get messages for this specific chat
	messages, err := h.talkMessageListByChatIDs(ctx, []uuid.UUID{chatID}, size, token)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get messages.")
	}

	// Convert to WebhookMessages
	res := []*tkmessage.WebhookMessage{}
	for _, m := range messages {
		wm, err := m.ConvertWebhookMessage()
		if err != nil {
			continue
		}
		wm.ClearDeletedContent()
		res = append(res, wm)
	}

	return res, nil
}

// ServiceAgentTalkMessageCreate creates a new message
func (h *serviceHandler) ServiceAgentTalkMessageCreate(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, parentID *uuid.UUID, msgType tkmessage.Type, text string, medias []tkmessage.Media) (*tkmessage.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Check permission
	if !h.isParticipantOfTalk(ctx, a.AgentID(), chatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Create message via RPC
	tmp, err := h.reqHandler.TalkV1MessageCreate(ctx, chatID, parentID, "agent", a.AgentID(), msgType, text, medias)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not create message.")
	}

	// Convert to WebhookMessage
	res, err := tmp.ConvertWebhookMessage()
	if err != nil {
		return nil, errors.Wrapf(err, "Could not convert message.")
	}

	return res, nil
}

// ServiceAgentTalkMessageDelete deletes a message
func (h *serviceHandler) ServiceAgentTalkMessageDelete(ctx context.Context, a *auth.AuthIdentity, messageID uuid.UUID) (*tkmessage.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Get message to check ownership and talk
	tmp, err := h.talkMessageGet(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get message.")
	}

	// Check permission - must own the message
	if tmp.OwnerID != a.AgentID() {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Delete message via RPC
	deleted, err := h.reqHandler.TalkV1MessageDelete(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not delete message.")
	}

	// Convert to WebhookMessage
	res, err := deleted.ConvertWebhookMessage()
	if err != nil {
		return nil, errors.Wrapf(err, "Could not convert message.")
	}

	return res, nil
}

// ServiceAgentTalkMessageReactionCreate adds a reaction to a message
func (h *serviceHandler) ServiceAgentTalkMessageReactionCreate(ctx context.Context, a *auth.AuthIdentity, messageID uuid.UUID, emoji string) (*tkmessage.WebhookMessage, error) {
	if !a.IsAgent() {
		return nil, serviceerrors.ErrAuthenticationRequired
	}

	// Get message to check talk
	tmp, err := h.talkMessageGet(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not get message.")
	}

	// Check permission - must be participant of the talk
	if !h.isParticipantOfTalk(ctx, a.AgentID(), tmp.ChatID) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	// Add reaction via RPC
	updated, err := h.reqHandler.TalkV1MessageReactionCreate(ctx, messageID, "agent", a.AgentID(), emoji)
	if err != nil {
		return nil, errors.Wrapf(err, "Could not add reaction.")
	}

	// Convert to WebhookMessage
	res, err := updated.ConvertWebhookMessage()
	if err != nil {
		return nil, errors.Wrapf(err, "Could not convert message.")
	}

	return res, nil
}

// Helper functions

// isParticipantOfTalk checks if an agent is a participant of a chat
func (h *serviceHandler) isParticipantOfTalk(ctx context.Context, agentID uuid.UUID, chatID uuid.UUID) bool {
	participants, err := h.talkParticipantList(ctx, chatID)
	if err != nil {
		return false
	}

	for _, p := range participants {
		if p.OwnerType == "agent" && p.OwnerID == agentID {
			return true
		}
	}

	return false
}

// canAccessChat checks if an agent can access a chat (view messages)
// Returns true if:
// - Chat is a public "talk" type (anyone in the customer can view)
// - Agent is a participant of the chat (for group/direct types)
func (h *serviceHandler) canAccessChat(ctx context.Context, agentID uuid.UUID, customerID uuid.UUID, chatID uuid.UUID) bool {
	chat, err := h.talkGet(ctx, chatID)
	if err != nil {
		return false
	}

	// Public talk-type chats are accessible to all agents in the customer
	if chat.Type == tkchat.TypeTalk && chat.CustomerID == customerID {
		return true
	}

	// For group/direct chats, check if agent is a participant
	participants, err := h.talkParticipantList(ctx, chatID)
	if err != nil {
		return false
	}

	for _, p := range participants {
		if p.OwnerType == "agent" && p.OwnerID == agentID {
			return true
		}
	}

	return false
}

// talkGet gets a chat by ID via RPC
func (h *serviceHandler) talkGet(ctx context.Context, chatID uuid.UUID) (*tkchat.Chat, error) {
	return h.reqHandler.TalkV1ChatGet(ctx, chatID)
}

// talkParticipantList gets participants for a chat by chatID via RPC
func (h *serviceHandler) talkParticipantList(ctx context.Context, chatID uuid.UUID) ([]*tkparticipant.Participant, error) {
	return h.reqHandler.TalkV1ParticipantList(ctx, chatID)
}

// talkMessageGet gets a message by ID via RPC
func (h *serviceHandler) talkMessageGet(ctx context.Context, messageID uuid.UUID) (*tkmessage.Message, error) {
	return h.reqHandler.TalkV1MessageGet(ctx, messageID)
}

// talkMessageListByChatIDs gets messages by chat IDs
func (h *serviceHandler) talkMessageListByChatIDs(ctx context.Context, chatIDs []uuid.UUID, size uint64, token string) ([]*tkmessage.Message, error) {
	// Build filters with chat_ids (note: currently only supports single chat_id due to filter limitations)
	// For multiple chat IDs, this would need to make multiple requests or enhanced backend support
	if len(chatIDs) == 0 {
		return []*tkmessage.Message{}, nil
	}

	// For now, filter by first chat ID (simplified implementation)
	// TODO: Enhance to support multiple chat IDs when backend supports it
	filters := map[string]any{
		"chat_id": chatIDs[0].String(),
		// a deleted message is listed only while it has a reply that is not deleted
		string(tkmessage.FieldExcludeDeletedWithoutReply): true,
	}

	return h.reqHandler.TalkV1MessageListWithFilters(ctx, filters, token, size)
}

// canAddParticipant checks if an agent can add a participant to a chat
// Returns the chat and true if:
// - Agent is already a participant (can add anyone)
// - Chat is a "talk" type (public channel) and agent is adding themselves (joining)
func (h *serviceHandler) canAddParticipant(ctx context.Context, a *auth.AuthIdentity, chatID uuid.UUID, ownerType string, ownerID uuid.UUID) (*tkchat.Chat, bool) {
	chat, err := h.talkGet(ctx, chatID)
	if err != nil {
		return nil, false
	}

	// Check if agent is already a participant - can add anyone
	participants, err := h.talkParticipantList(ctx, chatID)
	if err == nil {
		for _, p := range participants {
			if p.OwnerType == "agent" && p.OwnerID == a.AgentID() {
				return chat, true
			}
		}
	}

	// For "talk" type (public channels): allow agent to add themselves (join)
	if chat.Type == tkchat.TypeTalk && chat.CustomerID == a.CustomerID {
		// Agent can only add themselves to a public channel
		if ownerType == "agent" && ownerID == a.AgentID() {
			return chat, true
		}
	}

	return nil, false
}

// talkVerifyOwnerCustomer refuses an owner who is an agent of another customer, whatever the owner
// type is.
// An id which is no agent is left to the talk service as before.
func (h *serviceHandler) talkVerifyOwnerCustomer(ctx context.Context, ownerID uuid.UUID, customerID uuid.UUID) error {
	agent, err := h.reqHandler.AgentV1AgentGet(ctx, ownerID)
	if err != nil {
		var ve *cerrors.VoipbinError
		if (errors.As(err, &ve) && ve.Status == cerrors.StatusNotFound) || errors.Is(err, requesthandler.ErrNotFound) {
			return nil
		}
		return errors.Wrapf(err, "could not get the owner")
	}

	if agent.CustomerID != customerID {
		return fmt.Errorf("%w: the owner does not belong to the customer", serviceerrors.ErrPermissionDenied)
	}

	return nil
}
