package messagehandler

import (
	"context"
	stderrors "errors"
	"strings"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// sendPoppy records the company's message to the poppy conversation as an event of the conversation.
// The answer of a flow reaches the poppy user by the events the user reads, so nothing is delivered here.
// A closed conversation takes no more message events.
func (h *messageHandler) sendPoppy(ctx context.Context, cv *conversation.Conversation, text string) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "sendPoppy",
		"conversation_id": cv.ID,
	})

	st, err := h.db.PoppyStateGet(ctx, cv.ID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, poppy.ErrNotFound().Wrap(err)
		}
		return nil, errors.Wrapf(err, "could not get the poppy state. conversation_id: %s", cv.ID)
	}
	if st.Closed {
		return nil, poppy.ErrClosed()
	}

	messageID := h.utilHandler.UUIDCreate()
	source, destination := DeriveEndpoints(cv, message.DirectionOutgoing)
	m := &message.Message{
		Identity: commonidentity.Identity{ID: messageID, CustomerID: cv.CustomerID},

		ConversationID: cv.ID,
		Direction:      message.DirectionOutgoing,
		Status:         message.StatusDone,

		ReferenceType: message.ReferenceTypePoppy,
		ReferenceID:   messageID,

		Source:      source,
		Destination: destination,

		Text: text,
	}

	ev := &poppy.Event{
		Type: poppy.EventTypeMessage,
		Message: &poppy.Message{
			ID:     "msg_" + strings.ReplaceAll(messageID.String(), "-", ""),
			Role:   poppy.RoleCompany,
			Author: &poppy.Author{Type: string(st.Responder)},
			Text:   text,
		},
	}

	w := &poppy.Write{
		Self: &poppy.StateChange{
			ConversationID: cv.ID,
			RequireOpen:    true,
			Pending:        poppy.PendingDec,
			Events:         []*poppy.Event{ev},
		},
		Message: m,
	}
	if errWrite := h.db.PoppyWrite(ctx, w); errWrite != nil {
		if stderrors.Is(errWrite, dbhandler.ErrConditionFailed) {
			// the conversation was closed after the state was read.
			return nil, poppy.ErrClosed().Wrap(errWrite)
		}
		return nil, errors.Wrapf(errWrite, "could not write the poppy message. conversation_id: %s", cv.ID)
	}

	res, err := h.db.MessageGet(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the created message. message_id: %s", messageID)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, message.EventTypeMessageCreated, res)
	log.Debugf("Recorded the poppy message. message_id: %s", messageID)

	return res, nil
}
