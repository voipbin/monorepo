package conversationhandler

import (
	"context"
	stderrors "errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// maxPoppyWriteAttempts is the number of times a write is decided again after the state changed.
const maxPoppyWriteAttempts = 3

// updatePoppyOwner changes the owner of a poppy conversation. The owner, the responder and the state
// event are written in one transaction. The fields are validated by the Update.
//
// Assigning a person makes the responder human and ends the request for a person. Releasing the
// conversation makes the responder agent. A closed conversation can only be released, and keeps its
// last responder.
func (h *conversationHandler) updatePoppyOwner(ctx context.Context, cv *conversation.Conversation, fields map[conversation.Field]any) (*conversation.Conversation, error) {
	ownerID, ok := fields[conversation.FieldOwnerID].(uuid.UUID)
	if !ok {
		return nil, errors.Errorf("invalid owner_id type: %T", fields[conversation.FieldOwnerID])
	}

	var reason conversation.HandoffReason
	var responder poppy.Responder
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

		w := &poppy.Write{ConversationUpdate: &poppy.ConversationUpdate{ID: cv.ID, Fields: fields}}
		reason = ""

		switch {
		case st.Closed && ownerID != uuid.Nil && ownerID != cv.OwnerID:
			return nil, poppy.ErrClosed()

		case st.Closed:
			// releasing a closed conversation changes no state. A request that only repeats the current
			// owner does not write it, so it can not undo a release made at the same time.
			if ownerID != uuid.Nil {
				delete(fields, conversation.FieldOwnerID)
				delete(fields, conversation.FieldOwnerType)
			}

		default:
			handoff := st.Handoff
			current := st.Responder
			w.Self = &poppy.StateChange{
				ConversationID:  cv.ID,
				RequireOpen:     true,
				ExpectHandoff:   &handoff,
				ExpectResponder: &current,
			}

			responder = poppy.ResponderAgent
			reason = conversation.HandoffReasonUnassigned
			if ownerID != uuid.Nil {
				responder = poppy.ResponderHuman
				reason = conversation.HandoffReasonAssigned
			}

			if responder == current {
				w.Self.LockOnly = true
				reason = ""
				break
			}

			none := poppy.HandoffNone
			next := responder
			w.Self.SetHandoff = &none
			w.Self.SetResponder = &next
			w.Self.Events = []*poppy.Event{poppy.NewStateEvent(none, next, false)}
		}

		errWrite := h.db.PoppyWrite(ctx, w)
		if errWrite == nil {
			break
		}
		if !stderrors.Is(errWrite, dbhandler.ErrConditionFailed) {
			return nil, errors.Wrapf(errWrite, "could not update the owner. conversation_id: %s", cv.ID)
		}
		// the state changed after it was read: read it again and decide again.
	}

	res, err := h.db.ConversationGet(ctx, cv.ID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get updated conversation. id: %s", cv.ID)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conversation.EventTypeConversationUpdated, res)
	if reason != "" {
		logrus.WithField("conversation_id", cv.ID).Debugf("The responder changed. reason: %s", reason)
		h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, conversation.EventTypeConversationHandoffUpdated,
			conversation.NewHandoffEvent(res, string(poppy.HandoffNone), string(responder), reason))
	}

	return res, nil
}
