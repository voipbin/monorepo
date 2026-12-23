package poppyhandler

import (
	"context"
	stderrors "errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/poppymetrics"
)

// publishHandoff publishes the change of the handoff of the conversation.
func (h *poppyHandler) publishHandoff(ctx context.Context, cv *conversation.Conversation, handoff poppy.Handoff, responder poppy.Responder, reason conversation.HandoffReason) {
	h.notifyHandler.PublishWebhookEvent(ctx, cv.CustomerID, conversation.EventTypeConversationHandoffUpdated,
		conversation.NewHandoffEvent(cv, string(handoff), string(responder), reason))
}

// publishClosed publishes the end of the pending requests of a closed conversation and of the Direct
// conversation closed together with it.
func (h *poppyHandler) publishClosed(ctx context.Context, cv *conversation.Conversation, st *poppy.State, child *poppy.State) {
	if st.Handoff == poppy.HandoffPending {
		h.publishHandoff(ctx, cv, poppy.HandoffNone, st.Responder, conversation.HandoffReasonClosed)
	}
	if child == nil || child.Handoff != poppy.HandoffPending {
		return
	}

	childCV, err := h.db.ConversationGet(ctx, child.ConversationID)
	if err != nil {
		logrus.WithField("conversation_id", child.ConversationID).Errorf("Could not get the closed conversation. err: %v", err)
		return
	}
	h.publishHandoff(ctx, childCV, poppy.HandoffNone, child.Responder, conversation.HandoffReasonClosed)
}

// HandoffExpire ends the requests for a person that waited longer than poppy.HandoffTimeout and tells
// the user why. It is safe to run on more than one process: only one write per request matches.
func (h *poppyHandler) HandoffExpire(ctx context.Context) error {
	before := time.Now().UTC().Add(-poppy.HandoffTimeout)

	ids, err := h.db.PoppyHandoffExpiredList(ctx, before, poppy.HandoffExpireBatch)
	if err != nil {
		return errors.Wrapf(err, "could not list the expired requests")
	}

	for _, id := range ids {
		if errExpire := h.expireHandoff(ctx, id, before); errExpire != nil {
			logrus.WithField("conversation_id", id).Errorf("Could not expire the request. err: %v", errExpire)
		}
	}

	return nil
}

func (h *poppyHandler) expireHandoff(ctx context.Context, conversationID uuid.UUID, before time.Time) error {
	st, err := h.db.PoppyStateGet(ctx, conversationID)
	if err != nil {
		return errors.Wrapf(err, "could not get the poppy state")
	}
	if st.Handoff != poppy.HandoffPending {
		return nil
	}

	// read before the write, so a failed read does not lose the event of a committed expiry.
	cv, err := h.db.ConversationGet(ctx, conversationID)
	if err != nil {
		return errors.Wrapf(err, "could not get the conversation")
	}

	pending := poppy.HandoffPending
	none := poppy.HandoffNone
	agent := poppy.ResponderAgent
	w := &poppy.Write{
		Self: &poppy.StateChange{
			ConversationID:      conversationID,
			RequireOpen:         true,
			ExpectHandoff:       &pending,
			ExpectResponder:     &agent,
			ExpectHandoffBefore: &before,
			SetHandoff:          &none,
			Events: []*poppy.Event{
				poppy.NewStateEvent(none, agent, false),
				{
					Type: poppy.EventTypeMessage,
					Message: &poppy.Message{
						ID:     newEventID(h),
						Role:   poppy.RoleCompany,
						Author: &poppy.Author{Type: poppy.AuthorTypeAgent},
						Text:   poppy.HandoffUnavailableText,
					},
				},
			},
		},
	}
	if errWrite := h.db.PoppyWrite(ctx, w); errWrite != nil {
		if stderrors.Is(errWrite, dbhandler.ErrConditionFailed) {
			// a person joined or the request ended after it was listed.
			return nil
		}
		return errors.Wrapf(errWrite, "could not write the expiry")
	}
	poppymetrics.Message(poppy.RoleCompany, &poppy.Author{Type: poppy.AuthorTypeAgent})

	h.publishHandoff(ctx, cv, poppy.HandoffNone, poppy.ResponderAgent, conversation.HandoffReasonExpired)

	return nil
}
