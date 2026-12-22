package poppyhandler

import (
	"context"
	stderrors "errors"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// Handoff handles the request for a person to join. The request stays pending until a person is
// assigned, the request is canceled, the conversation is closed or the time to join is over.
func (h *poppyHandler) Handoff(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error) {
	return h.stateOperation(ctx, owner, conversationID, requestID, requestHash, func(st *poppy.State) (*poppy.StateChange, conversation.HandoffReason) {
		if st.Handoff == poppy.HandoffPending || st.Responder == poppy.ResponderHuman {
			return nil, ""
		}

		nilID := uuid.Nil
		none := poppy.HandoffNone
		pending := poppy.HandoffPending
		agent := poppy.ResponderAgent
		return &poppy.StateChange{
			ConversationID:     conversationID,
			RequireOpen:        true,
			ExpectOpenDirectID: &nilID,
			ExpectHandoff:      &none,
			ExpectResponder:    &agent,
			SetHandoff:         &pending,
			SetHandoffTime:     true,
			Events:             []*poppy.Event{poppy.NewStateEvent(pending, agent, false)},
		}, conversation.HandoffReasonRequested
	})
}

// HandoffCancel cancels the pending request for a person to join.
func (h *poppyHandler) HandoffCancel(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error) {
	return h.stateOperation(ctx, owner, conversationID, requestID, requestHash, func(st *poppy.State) (*poppy.StateChange, conversation.HandoffReason) {
		if st.Handoff != poppy.HandoffPending {
			return nil, ""
		}

		nilID := uuid.Nil
		pending := poppy.HandoffPending
		none := poppy.HandoffNone
		responder := st.Responder
		return &poppy.StateChange{
			ConversationID:     conversationID,
			RequireOpen:        true,
			ExpectOpenDirectID: &nilID,
			ExpectHandoff:      &pending,
			ExpectResponder:    &responder,
			SetHandoff:         &none,
			Events:             []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, false)},
		}, conversation.HandoffReasonCanceled
	})
}

// stateOperation runs a state change that a closed conversation and a conversation with an open
// Direct conversation refuse. The build returns nil when the request changes nothing: the request is then
// accepted without an event. A change of the handoff is published with the returned reason.
func (h *poppyHandler) stateOperation(
	ctx context.Context,
	owner poppy.Owner,
	conversationID uuid.UUID,
	requestID string,
	requestHash string,
	build func(st *poppy.State) (*poppy.StateChange, conversation.HandoffReason),
) (*poppy.Accepted, error) {
	if err := validateRequest(&owner, requestID, requestHash); err != nil {
		return nil, err
	}

	if res, found, err := h.replay(ctx, &owner, requestID, requestHash); err != nil || found {
		return res, err
	}

	for attempt := 0; attempt < maxCloseAttempts; attempt++ {
		st, cv, err := h.getOwned(ctx, &owner, conversationID)
		if err != nil {
			return nil, err
		}
		if errWritable := checkWritable(st); errWritable != nil {
			return nil, errWritable
		}

		change, reason := build(st)
		if change == nil {
			res, errAccepted := h.writeAccepted(ctx, &owner, st, requestID, requestHash)
			if stderrors.Is(errAccepted, dbhandler.ErrConditionFailed) {
				continue
			}
			return res, errAccepted
		}
		account := st.AccountPhoneNumber
		change.ExpectAccount = &account

		w := &poppy.Write{Request: newRequest(&owner, requestID, requestHash, conversationID), Self: change}
		res, replayed, err := h.write(ctx, &owner, requestID, requestHash, conversationID, w)
		if err == nil {
			if !replayed {
				h.publishHandoff(ctx, cv, *change.SetHandoff, *change.ExpectResponder, reason)
			}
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
		st, cv, err := h.getOwned(ctx, &owner, conversationID)
		if err != nil {
			return nil, err
		}
		if st.Closed {
			res, errAccepted := h.writeAccepted(ctx, &owner, st, requestID, requestHash)
			if stderrors.Is(errAccepted, dbhandler.ErrConditionFailed) {
				continue
			}
			return res, errAccepted
		}
		account := st.AccountPhoneNumber

		w := &poppy.Write{Request: newRequest(&owner, requestID, requestHash, conversationID)}
		nilID := uuid.Nil
		closed := true
		none := poppy.HandoffNone
		// the state events and the publish use the handoff and the responder that the write confirms.
		handoff := st.Handoff
		responder := st.Responder
		var child *poppy.State

		if st.IsDirect() {
			// the parent is written first: the order of the locks is the parent, then the Direct conversation.
			w.Parent = &poppy.StateChange{
				ConversationID:     st.ParentConversationID,
				ExpectOpenDirectID: &st.ConversationID,
				SetOpenDirectID:    &nilID,
				Events:             []*poppy.Event{{Type: poppy.EventTypeDirectClosed, ConversationID: st.ConversationID.String()}},
			}
			w.Self = &poppy.StateChange{
				ConversationID:  st.ConversationID,
				ExpectAccount:   &account,
				RequireOpen:     true,
				ExpectHandoff:   &handoff,
				ExpectResponder: &responder,
				SetClosed:       &closed,
				SetHandoff:      &none,
				Pending:         poppy.PendingReset,
				Events:          []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, true)},
			}
		} else {
			openDirectID := st.OpenDirectID
			events := []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, st.Responder, true)}
			if openDirectID != uuid.Nil {
				events = append(events, &poppy.Event{Type: poppy.EventTypeDirectClosed, ConversationID: openDirectID.String()})
			}
			w.Self = &poppy.StateChange{
				ConversationID:     st.ConversationID,
				ExpectAccount:      &account,
				RequireOpen:        true,
				ExpectOpenDirectID: &openDirectID,
				ExpectHandoff:      &handoff,
				ExpectResponder:    &responder,
				SetClosed:          &closed,
				SetHandoff:         &none,
				SetOpenDirectID:    &nilID,
				Pending:            poppy.PendingReset,
				Events:             events,
			}
			if openDirectID != uuid.Nil {
				var errChild error
				child, errChild = h.db.PoppyStateGet(ctx, openDirectID)
				if errChild != nil {
					return nil, errors.Wrapf(errChild, "could not get the open Direct conversation")
				}
				childHandoff := child.Handoff
				childResponder := child.Responder
				w.Child = &poppy.StateChange{
					ConversationID:  openDirectID,
					RequireOpen:     true,
					ExpectHandoff:   &childHandoff,
					ExpectResponder: &childResponder,
					SetClosed:       &closed,
					SetHandoff:      &none,
					Pending:         poppy.PendingReset,
					Events:          []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, child.Responder, true)},
				}
			}
		}

		res, replayed, err := h.write(ctx, &owner, requestID, requestHash, conversationID, w)
		if err == nil {
			if !replayed {
				h.publishClosed(ctx, cv, st, child)
			}
			return res, nil
		}
		if !stderrors.Is(err, dbhandler.ErrConditionFailed) {
			return nil, errors.Wrapf(err, "could not close the conversation")
		}
		// the conversation, its parent or its Direct conversation changed after the state was read: read again.
	}

	return nil, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The state kept changing.")
}
