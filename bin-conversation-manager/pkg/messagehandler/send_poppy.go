package messagehandler

import (
	"context"
	stderrors "errors"
	"strings"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/poppymetrics"
)

// maxPoppyWriteAttempts is the number of times a write is decided again after the state changed.
const maxPoppyWriteAttempts = 3

// sendPoppy records the company's message to the poppy conversation as an event of the conversation.
// The answer of a flow reaches the poppy user by the events the user reads, so nothing is delivered here.
// A closed conversation takes no more message events.
//
// A non nil agentID is the person of the customer who sends the message. Such a message is from a
// human, and if a person is asked for, the sender joins the conversation with the same write.
func (h *messageHandler) sendPoppy(ctx context.Context, cv *conversation.Conversation, text string, agentID uuid.UUID) (*message.Message, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "sendPoppy",
		"conversation_id": cv.ID,
	})

	if text == "" {
		return nil, poppy.ErrTextRequired()
	}

	messageID := h.utilHandler.UUIDCreate()

	var assigned bool
	for attempt := 0; ; attempt++ {
		if attempt >= maxPoppyWriteAttempts {
			return nil, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The state kept changing.")
		}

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

		var w *poppy.Write
		w, assigned = newPoppySendWrite(cv, st, messageID, text, agentID)

		errWrite := h.db.PoppyWrite(ctx, w)
		if errWrite == nil {
			break
		}
		if !stderrors.Is(errWrite, dbhandler.ErrConditionFailed) {
			return nil, errors.Wrapf(errWrite, "could not write the poppy message. conversation_id: %s", cv.ID)
		}
		// the state changed after it was read: read it again and decide again.
	}
	author := &poppy.Author{Type: poppy.AuthorTypeAgent}
	if agentID != uuid.Nil {
		author.Type = poppy.AuthorTypeHuman
	}
	poppymetrics.Message(poppy.RoleCompany, author)

	res, err := h.db.MessageGet(ctx, messageID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the created message. message_id: %s", messageID)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, message.EventTypeMessageCreated, res)
	log.Debugf("Recorded the poppy message. message_id: %s", messageID)

	if assigned {
		h.publishPoppyAssigned(ctx, cv.ID)
	}

	return res, nil
}

// newPoppySendWrite returns the write of a message of the company. The assigned is true if the write
// also assigns the sender to the conversation.
func newPoppySendWrite(cv *conversation.Conversation, st *poppy.State, messageID uuid.UUID, text string, agentID uuid.UUID) (w *poppy.Write, assigned bool) {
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

	authorType := poppy.AuthorTypeAgent
	pending := poppy.PendingDec
	if agentID != uuid.Nil {
		// one answer of a person answers every message that waits.
		authorType = poppy.AuthorTypeHuman
		pending = poppy.PendingReset
	}

	self := &poppy.StateChange{
		ConversationID: cv.ID,
		RequireOpen:    true,
		Pending:        pending,
		Events: []*poppy.Event{{
			Type: poppy.EventTypeMessage,
			Message: &poppy.Message{
				ID:     "msg_" + strings.ReplaceAll(messageID.String(), "-", ""),
				Role:   poppy.RoleCompany,
				Author: &poppy.Author{Type: authorType},
				Text:   text,
			},
		}},
	}
	w = &poppy.Write{Self: self, Message: m}

	if agentID == uuid.Nil {
		return w, false
	}

	// the decision to join or not comes from the state that was read.
	handoff := st.Handoff
	responder := st.Responder
	self.ExpectHandoff = &handoff
	self.ExpectResponder = &responder

	if st.Handoff != poppy.HandoffPending || st.Responder != poppy.ResponderAgent {
		return w, false
	}

	none := poppy.HandoffNone
	human := poppy.ResponderHuman
	self.SetHandoff = &none
	self.SetResponder = &human
	self.Events = append([]*poppy.Event{poppy.NewStateEvent(none, human, false)}, self.Events...)
	w.ConversationUpdate = &poppy.ConversationUpdate{
		ID: cv.ID,
		Fields: map[conversation.Field]any{
			conversation.FieldOwnerType: commonidentity.OwnerTypeAgent,
			conversation.FieldOwnerID:   agentID,
		},
	}

	return w, true
}

// publishPoppyAssigned publishes the changes of a conversation a person joined.
func (h *messageHandler) publishPoppyAssigned(ctx context.Context, conversationID uuid.UUID) {
	cv, err := h.db.ConversationGet(ctx, conversationID)
	if err != nil {
		logrus.WithField("conversation_id", conversationID).Errorf("Could not get the assigned conversation. err: %v", err)
		return
	}

	h.notifyHandler.PublishWebhookEvent(ctx, cv.CustomerID, conversation.EventTypeConversationUpdated, cv)
	h.notifyHandler.PublishWebhookEvent(ctx, cv.CustomerID, conversation.EventTypeConversationHandoffUpdated,
		conversation.NewHandoffEvent(cv, string(poppy.HandoffNone), string(poppy.ResponderHuman), conversation.HandoffReasonAssigned))
}
