package messagehandler

import (
	"context"
	stderrors "errors"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-talk-manager/models/mention"
	"monorepo/bin-talk-manager/models/message"
	"monorepo/bin-talk-manager/pkg/dbhandler"
)

// MessageCreate creates a new message with threading validation
func (h *messageHandler) MessageCreate(ctx context.Context, req MessageCreateRequest) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "MessageCreate",
		"chat_id":  req.ChatID,
		"owner_id": req.OwnerID,
	})
	log.Debug("Creating message")

	// Validate required fields
	if req.ChatID == uuid.Nil {
		return nil, errors.New("chat_id is required")
	}
	if req.OwnerType == "" {
		return nil, errors.New("owner_type is required")
	}
	if req.OwnerID == uuid.Nil {
		return nil, errors.New("owner_id is required")
	}
	if req.Type == "" {
		return nil, errors.New("type is required")
	}
	if req.Type != message.TypeNormal && req.Type != message.TypeSystem {
		return nil, errors.New("type must be either 'normal' or 'system'")
	}

	// Initialize medias to empty slice if nil
	if req.Medias == nil {
		req.Medias = []message.Media{}
	}

	// Validate chat exists and get customer_id from it
	chat, err := h.dbHandler.ChatGet(ctx, req.ChatID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get chat")
	}
	if chat == nil {
		return nil, errors.New("chat not found")
	}

	// Use chat's customer_id (ensures consistency)
	customerID := chat.CustomerID

	// Load participants for validation
	participants, err := h.dbHandler.ParticipantListByChatIDs(ctx, []uuid.UUID{req.ChatID})
	if err != nil {
		log.Errorf("Failed to load participants: %v", err)
		return nil, errors.Wrap(err, "failed to load participants")
	}

	// Validate sender is a participant
	isParticipant := false
	for _, p := range participants {
		if string(p.OwnerType) == req.OwnerType && p.OwnerID == req.OwnerID {
			isParticipant = true
			break
		}
	}
	if !isParticipant {
		return nil, errors.New("sender is not a participant in this talk")
	}

	// Validate parent message if provided (threading validation)
	var parentID *uuid.UUID
	if req.ParentID != nil {
		parent, err := h.dbHandler.MessageGet(ctx, *req.ParentID)
		if err != nil {
			return nil, errors.Wrap(err, "failed to get parent message")
		}
		if parent == nil {
			return nil, errors.New("parent message not found")
		}

		// CRITICAL: Validate parent is in same chat (prevents cross-talk threading)
		if parent.ChatID != req.ChatID {
			return nil, errors.New("parent message must be in the same talk")
		}

		// INTENTIONALLY ALLOWED: Parent can be soft-deleted
		// Reason: Preserve thread structure even when parent messages are deleted.
		// A list with exclude_deleted_without_reply keeps the deleted parent while it has a
		// reply that is not deleted, and the public API returns it without its content.
		if parent.TMDelete != nil {
			log.WithFields(logrus.Fields{
				"parent_id": parent.ID,
				"chat_id":   req.ChatID,
			}).Debug("Creating reply to soft-deleted parent message (allowed)")
		}

		parentID = req.ParentID
	}

	// Initialize metadata with empty reactions array
	defaultMetadata := message.Metadata{
		Reactions: []message.Reaction{},
	}

	// Create message
	msg := &message.Message{
		Identity: commonidentity.Identity{
			ID:         h.utilHandler.UUIDCreate(),
			CustomerID: customerID,
		},
		Owner: commonidentity.Owner{
			OwnerType: commonidentity.OwnerType(req.OwnerType),
			OwnerID:   req.OwnerID,
		},
		ChatID:   req.ChatID,
		ParentID: parentID,
		Type:     message.Type(req.Type),
		Text:     req.Text,
		Medias:   req.Medias,
		Metadata: defaultMetadata,
	}

	// Agent mentions are indexed in the same transaction as the message. System messages are not scanned.
	var mentionAgentIDs []uuid.UUID
	if req.Type == message.TypeNormal {
		mentionAgentIDs = message.ExtractAgentMentions(req.Text, req.OwnerID)
	}

	if len(mentionAgentIDs) == 0 {
		if err := h.dbHandler.MessageCreate(ctx, msg); err != nil {
			return nil, errors.Wrap(err, "failed to create message")
		}
	} else {
		mentions := make([]*mention.Mention, 0, len(mentionAgentIDs))
		for _, agentID := range mentionAgentIDs {
			mentions = append(mentions, &mention.Mention{
				Identity: commonidentity.Identity{
					ID:         h.utilHandler.UUIDCreate(),
					CustomerID: customerID,
				},
				ChatID:    req.ChatID,
				MessageID: msg.ID,
				AgentID:   agentID,
			})
		}

		if err := h.dbHandler.MessageCreateWithMentions(ctx, msg, mentions); err != nil {
			return nil, errors.Wrap(err, "failed to create message with mentions")
		}
	}

	// Augment log with result before final log
	log = log.WithField("message_id", msg.ID)
	log.WithField("message", msg).Debugf("Message created successfully. message_id: %s", msg.ID)

	// Publish webhook event
	h.publishMessageCreatedEvent(ctx, msg)

	return msg, nil
}

// MessageGet retrieves a message by ID
func (h *messageHandler) MessageGet(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	res, err := h.dbHandler.MessageGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameTalkManager,
				"MESSAGE_NOT_FOUND",
				"The message was not found.",
			).Wrap(err)
		}
		return nil, err
	}
	return res, nil
}

// MessageList retrieves messages with filters and pagination
func (h *messageHandler) MessageList(ctx context.Context, filters map[message.Field]any, token string, size uint64) ([]*message.Message, error) {
	return h.dbHandler.MessageList(ctx, filters, token, size)
}

// MessageDelete soft-deletes a message
func (h *messageHandler) MessageDelete(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	// Get message first
	msg, err := h.dbHandler.MessageGet(ctx, id)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get message")
	}
	if msg == nil {
		return nil, errors.New("message not found")
	}

	// Check if already deleted
	if msg.TMDelete != nil {
		return nil, errors.New("message already deleted")
	}

	// Soft delete (dbHandler sets tm_delete internally)
	if err := h.dbHandler.MessageDelete(ctx, id); err != nil {
		return nil, errors.Wrap(err, "failed to delete message")
	}

	// Get updated message with tm_delete set
	updatedMsg, err := h.dbHandler.MessageGet(ctx, id)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get updated message")
	}

	// Publish webhook event
	h.publishMessageDeletedEvent(ctx, updatedMsg)

	return updatedMsg, nil
}

// publishMessageCreatedEvent publishes a webhook event for message creation
func (h *messageHandler) publishMessageCreatedEvent(ctx context.Context, msg *message.Message) {
	h.notifyHandler.PublishWebhookEvent(ctx, msg.CustomerID, message.EventTypeMessageCreated, msg)
}

// publishMessageDeletedEvent publishes a webhook event for message deletion
func (h *messageHandler) publishMessageDeletedEvent(ctx context.Context, msg *message.Message) {
	h.notifyHandler.PublishWebhookEvent(ctx, msg.CustomerID, message.EventTypeMessageDeleted, msg)
}
