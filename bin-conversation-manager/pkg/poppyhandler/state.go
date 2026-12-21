package poppyhandler

import (
	"context"
	stderrors "errors"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// Handoff handles the request for a person to join. No person can be assigned yet: the request is
// accepted, the handoff goes back to none and a message tells the user why.
func (h *poppyHandler) Handoff(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error) {
	return h.stateOperation(ctx, owner, conversationID, requestID, requestHash, func(st *poppy.State) *poppy.StateChange {
		if st.Handoff == poppy.HandoffPending || st.Responder == poppy.ResponderHuman {
			return nil
		}

		nilID := uuid.Nil
		none := poppy.HandoffNone
		agent := poppy.ResponderAgent
		return &poppy.StateChange{
			ConversationID:     conversationID,
			RequireOpen:        true,
			ExpectOpenDirectID: &nilID,
			ExpectHandoff:      &none,
			ExpectResponder:    &agent,
			Events: []*poppy.Event{
				poppy.NewStateEvent(poppy.HandoffPending, st.Responder, false),
				poppy.NewStateEvent(poppy.HandoffNone, st.Responder, false),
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
		}
	})
}

// HandoffCancel cancels the pending request for a person to join.
func (h *poppyHandler) HandoffCancel(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error) {
	return h.stateOperation(ctx, owner, conversationID, requestID, requestHash, func(st *poppy.State) *poppy.StateChange {
		if st.Handoff != poppy.HandoffPending {
			return nil
		}

		nilID := uuid.Nil
		pending := poppy.HandoffPending
		none := poppy.HandoffNone
		return &poppy.StateChange{
			ConversationID:     conversationID,
			RequireOpen:        true,
			ExpectOpenDirectID: &nilID,
			ExpectHandoff:      &pending,
			SetHandoff:         &none,
			Events:             []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, false)},
		}
	})
}

// stateOperation runs a state change that a closed conversation and a conversation with an open
// Direct conversation refuse. The build returns nil when the request changes nothing: the request is then
// accepted without an event.
func (h *poppyHandler) stateOperation(
	ctx context.Context,
	owner poppy.Owner,
	conversationID uuid.UUID,
	requestID string,
	requestHash string,
	build func(st *poppy.State) *poppy.StateChange,
) (*poppy.Accepted, error) {
	if err := validateRequest(&owner, requestID, requestHash); err != nil {
		return nil, err
	}

	if res, found, err := h.replay(ctx, &owner, requestID, requestHash); err != nil || found {
		return res, err
	}

	for attempt := 0; attempt < maxCloseAttempts; attempt++ {
		st, _, err := h.getOwned(ctx, &owner, conversationID)
		if err != nil {
			return nil, err
		}
		if errWritable := checkWritable(st); errWritable != nil {
			return nil, errWritable
		}

		change := build(st)
		if change == nil {
			return h.writeAccepted(ctx, &owner, conversationID, requestID, requestHash)
		}

		w := &poppy.Write{Request: newRequest(&owner, requestID, requestHash, conversationID), Self: change}
		res, _, err := h.write(ctx, &owner, requestID, requestHash, conversationID, w)
		if err == nil {
			return res, nil
		}
		if !stderrors.Is(err, dbhandler.ErrConditionFailed) {
			return nil, errors.Wrapf(err, "could not change the state")
		}
		// the state changed after it was read: read it again and decide again.
	}

	return nil, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The state kept changing.")
}

// Close closes the conversation. A closed conversation accepts the request again without an event.
// Closing a conversation closes its open Direct conversation in the same write.
func (h *poppyHandler) Close(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error) {
	if err := validateRequest(&owner, requestID, requestHash); err != nil {
		return nil, err
	}

	if res, found, err := h.replay(ctx, &owner, requestID, requestHash); err != nil || found {
		return res, err
	}

	for attempt := 0; attempt < maxCloseAttempts; attempt++ {
		st, _, err := h.getOwned(ctx, &owner, conversationID)
		if err != nil {
			return nil, err
		}
		if st.Closed {
			return h.writeAccepted(ctx, &owner, conversationID, requestID, requestHash)
		}

		w := &poppy.Write{Request: newRequest(&owner, requestID, requestHash, conversationID)}
		nilID := uuid.Nil
		closed := true
		none := poppy.HandoffNone

		if st.IsDirect() {
			// the parent is written first: the order of the locks is the parent, then the Direct conversation.
			w.Parent = &poppy.StateChange{
				ConversationID:     st.ParentConversationID,
				ExpectOpenDirectID: &st.ConversationID,
				SetOpenDirectID:    &nilID,
				Events:             []*poppy.Event{{Type: poppy.EventTypeDirectClosed, ConversationID: st.ConversationID.String()}},
			}
			w.Self = &poppy.StateChange{
				ConversationID: st.ConversationID,
				RequireOpen:    true,
				SetClosed:      &closed,
				SetHandoff:     &none,
				Pending:        poppy.PendingReset,
				Events:         []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, true)},
			}
		} else {
			openDirectID := st.OpenDirectID
			events := []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, true)}
			if openDirectID != uuid.Nil {
				events = append(events, &poppy.Event{Type: poppy.EventTypeDirectClosed, ConversationID: openDirectID.String()})
			}
			w.Self = &poppy.StateChange{
				ConversationID:     st.ConversationID,
				RequireOpen:        true,
				ExpectOpenDirectID: &openDirectID,
				SetClosed:          &closed,
				SetHandoff:         &none,
				SetOpenDirectID:    &nilID,
				Pending:            poppy.PendingReset,
				Events:             events,
			}
			if openDirectID != uuid.Nil {
				child, errChild := h.db.PoppyStateGet(ctx, openDirectID)
				if errChild != nil {
					return nil, errors.Wrapf(errChild, "could not get the open Direct conversation")
				}
				w.Child = &poppy.StateChange{
					ConversationID: openDirectID,
					RequireOpen:    true,
					SetClosed:      &closed,
					SetHandoff:     &none,
					Pending:        poppy.PendingReset,
					Events:         []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, child.Responder, true)},
				}
			}
		}

		res, _, err := h.write(ctx, &owner, requestID, requestHash, conversationID, w)
		if err == nil {
			return res, nil
		}
		if !stderrors.Is(err, dbhandler.ErrConditionFailed) {
			return nil, errors.Wrapf(err, "could not close the conversation")
		}
		// the conversation, its parent or its Direct conversation changed after the state was read: read again.
	}

	return nil, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The state kept changing.")
}
