package messagehandler

import (
	"context"
	stderrors "errors"

	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

func (h *messageHandler) Create(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	aicallID uuid.UUID,
	activeflowID uuid.UUID,
	direction message.Direction,
	role message.Role,
	content string,
	toolCalls []message.ToolCall,
	toolCallID string,
	opts ...CreateOption,
) (*message.Message, error) {
	if id == uuid.Nil {
		id = h.utilHandler.UUIDCreate()
	}

	tmpToolCalls := toolCalls
	if tmpToolCalls == nil {
		tmpToolCalls = []message.ToolCall{}
	}

	// Defaults first, then the caller-supplied options; see applyCreateOptions.
	p := applyCreateOptions(opts...)

	m := &message.Message{
		Identity: identity.Identity{
			ID:         id,
			CustomerID: customerID,
		},
		AIcallID:     aicallID,
		ActiveflowID: activeflowID,
		ActiveAIID:   p.activeAIID,

		Direction:  direction,
		Role:       role,
		Content:    content,
		ToolCalls:  tmpToolCalls,
		ToolCallID: toolCallID,

		Origin: p.origin,

		PipecatcallID:  p.pipecatcallID,
		DeliveryStatus: p.deliveryStatus,

		InReplyToMessageID: p.inReplyToMessageID,
	}
	if err := h.db.MessageCreate(ctx, m); err != nil {
		return nil, err
	}

	res, err := h.db.MessageGet(ctx, id)
	if err != nil {
		return nil, err
	}

	promMessageCreateTotal.WithLabelValues(string(role)).Inc()

	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, message.EventTypeMessageCreated, res)
	return res, nil
}

// Get returns the message. A deleted message is not found.
//
// It reads the database, not the cache: its callers are the public read and the
// draft decision, and a cached row from before a delete must not let the draft
// of a deleted message be sent.
func (h *messageHandler) Get(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	res, err := h.db.MessageGetSkipCache(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, messageNotFound(err)
		}
		return nil, errors.Wrapf(err, "could not get data")
	}
	if res.TMDelete != nil {
		return nil, messageNotFound(dbhandler.ErrNotFound)
	}

	return res, nil
}

// Delete soft deletes the message and returns it. No event is published.
func (h *messageHandler) Delete(ctx context.Context, id uuid.UUID) (*message.Message, error) {
	if err := h.db.MessageDelete(ctx, id); err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, messageNotFound(err)
		}
		return nil, errors.Wrapf(err, "could not delete the message")
	}

	res, err := h.db.MessageGetSkipCache(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the deleted message")
	}

	return res, nil
}

func messageNotFound(cause error) error {
	return cerrors.NotFound(
		commonoutline.ServiceNameAIManager,
		"MESSAGE_NOT_FOUND",
		"The message was not found.",
	).Wrap(cause)
}

func (h *messageHandler) List(ctx context.Context, size uint64, token string, filters map[message.Field]any) ([]*message.Message, error) {
	res, err := h.db.MessageList(ctx, size, token, filters)
	if err != nil {
		return nil, err
	}

	return res, nil
}
