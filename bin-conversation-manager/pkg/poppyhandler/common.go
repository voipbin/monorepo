package poppyhandler

import (
	"context"
	stderrors "errors"
	"slices"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

const maxCloseAttempts = 3

// validateRequest validates the owner, the request id and the request hash.
func validateRequest(owner *poppy.Owner, requestID, requestHash string) error {
	if err := owner.Validate(); err != nil {
		return poppy.ErrInvalidRequest(err.Error())
	}
	if err := poppy.ValidateRequest(requestID, requestHash); err != nil {
		return poppy.ErrInvalidRequest(err.Error())
	}
	return nil
}

// replay returns the response of an already accepted request. The found is false when the request id is new.
// A request id used by a different request is a conflict.
func (h *poppyHandler) replay(ctx context.Context, owner *poppy.Owner, requestID, requestHash string) (res *poppy.Accepted, found bool, err error) {
	rec, err := h.db.PoppyRequestGet(ctx, owner.Hash(), requestID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, false, nil
		}
		return nil, false, errors.Wrapf(err, "could not get the request record")
	}

	if rec.RequestHash != requestHash {
		return nil, false, poppy.ErrRequestIDConflict()
	}

	// a repeated request gets the recorded answer only if the account rules still let the caller access
	// the conversation. A repeat never binds an account.
	st, err := h.db.PoppyStateGet(ctx, rec.ConversationID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, false, poppy.ErrNotFound().Wrap(err)
		}
		return nil, false, errors.Wrapf(err, "could not get the poppy state")
	}
	if !owner.Matches(st) {
		return nil, false, poppy.ErrNotFound()
	}
	if errAccount := checkAccount(owner, st); errAccount != nil {
		return nil, false, errAccount
	}

	return &poppy.Accepted{ConversationID: rec.ConversationID.String()}, true, nil
}

// checkAccount applies the account rules (specification 8.2) to a conversation of the owner: a
// conversation that uses no account is open to the request, a conversation that uses an account asks a
// signed out request to sign in and is not found for another account.
func checkAccount(owner *poppy.Owner, st *poppy.State) error {
	if st.AccountPhoneNumber == "" {
		return nil
	}
	if owner.SignIn == nil {
		return poppy.ErrSignInRequired(st.AccountScope)
	}
	if owner.AccountPhoneNumber() != st.AccountPhoneNumber {
		return poppy.ErrNotFound()
	}
	return nil
}

// accountScope returns the scopes of the sign-in of the owner as one space separated string.
func accountScope(owner *poppy.Owner) string {
	if owner.SignIn == nil {
		return ""
	}
	scopes := slices.Clone(owner.SignIn.Scopes)
	slices.Sort(scopes)
	return strings.Join(scopes, " ")
}

// getOwned returns the state and the conversation if the conversation belongs to the owner and the
// account rules let the request access it. A conversation of another owner is reported as not found.
// A signed in request binds its account to a conversation that uses none.
func (h *poppyHandler) getOwned(ctx context.Context, owner *poppy.Owner, conversationID uuid.UUID) (*poppy.State, *conversation.Conversation, error) {
	st, err := h.db.PoppyStateGet(ctx, conversationID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, nil, poppy.ErrNotFound().Wrap(err)
		}
		return nil, nil, errors.Wrapf(err, "could not get the poppy state")
	}
	if !owner.Matches(st) {
		return nil, nil, poppy.ErrNotFound()
	}

	cv, err := h.db.ConversationGet(ctx, conversationID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, nil, poppy.ErrNotFound().Wrap(err)
		}
		return nil, nil, errors.Wrapf(err, "could not get the conversation")
	}
	if cv.TMDelete != nil {
		return nil, nil, poppy.ErrNotFound()
	}

	if st.AccountPhoneNumber == "" && owner.SignIn != nil {
		rootID := st.ConversationID
		if st.IsDirect() {
			rootID = st.ParentConversationID
		}
		if errBind := h.db.PoppyAccountBind(ctx, rootID, owner.AccountPhoneNumber(), accountScope(owner)); errBind != nil {
			return nil, nil, errors.Wrapf(errBind, "could not bind the account")
		}
		if st, err = h.db.PoppyStateGet(ctx, conversationID); err != nil {
			return nil, nil, errors.Wrapf(err, "could not get the poppy state")
		}
	}
	if errAccount := checkAccount(owner, st); errAccount != nil {
		return nil, nil, errAccount
	}

	return st, cv, nil
}

// checkWritable returns the error that tells why a message or a handoff is not taken by the conversation.
// The closed conversation is checked before the open Direct conversation.
func checkWritable(st *poppy.State) error {
	if st.Closed {
		return poppy.ErrClosed()
	}
	if st.OpenDirectID != uuid.Nil {
		return poppy.ErrDirectOpen(st.OpenDirectID)
	}
	return nil
}

// writeAccepted writes only the request record: the request is accepted and changes nothing. The write
// requires the account that the request was checked against: the dbhandler.ErrConditionFailed tells the
// caller to read the state again.
func (h *poppyHandler) writeAccepted(ctx context.Context, owner *poppy.Owner, st *poppy.State, requestID, requestHash string) (*poppy.Accepted, error) {
	conversationID := st.ConversationID
	account := st.AccountPhoneNumber
	w := &poppy.Write{
		Request: newRequest(owner, requestID, requestHash, conversationID),
		Self:    &poppy.StateChange{ConversationID: conversationID, ExpectAccount: &account, LockOnly: true},
	}
	res, _, err := h.write(ctx, owner, requestID, requestHash, conversationID, w)
	return res, err
}

func newRequest(owner *poppy.Owner, requestID, requestHash string, conversationID uuid.UUID) *poppy.Request {
	return &poppy.Request{
		OwnerHash:      owner.Hash(),
		RequestID:      requestID,
		RequestHash:    requestHash,
		ConversationID: conversationID,
	}
}

// write runs the write. A request id recorded by a concurrent request is replayed: the replayed is
// true and nothing was written. The dbhandler.ErrConditionFailed is returned to the caller as it is:
// the caller reads the state again.
func (h *poppyHandler) write(ctx context.Context, owner *poppy.Owner, requestID, requestHash string, conversationID uuid.UUID, w *poppy.Write) (res *poppy.Accepted, replayed bool, err error) {
	err = h.db.PoppyWrite(ctx, w)
	if err == nil {
		return &poppy.Accepted{ConversationID: conversationID.String()}, false, nil
	}

	if stderrors.Is(err, dbhandler.ErrDuplicateRequest) {
		res, found, errReplay := h.replay(ctx, owner, requestID, requestHash)
		if errReplay != nil {
			return nil, false, errReplay
		}
		if !found {
			return nil, false, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The request could not be recorded.").Wrap(err)
		}
		return res, true, nil
	}

	return nil, false, err
}

// explainCondition reads the state again after a failed condition and returns the error that explains it.
// It returns nil if the state no longer blocks the write.
func (h *poppyHandler) explainCondition(ctx context.Context, owner *poppy.Owner, conversationID uuid.UUID) (*poppy.State, error) {
	st, _, err := h.getOwned(ctx, owner, conversationID)
	if err != nil {
		return nil, err
	}
	if errWritable := checkWritable(st); errWritable != nil {
		return st, errWritable
	}
	return st, nil
}

func newEventID(h *poppyHandler) string {
	return "msg_" + strings.ReplaceAll(h.utilHandler.UUIDCreate().String(), "-", "")
}

// publishMessage publishes the standard events of a created message row and runs the flow. The flow gets
// the sign-in state of the request that carried the message.
func (h *poppyHandler) afterMessage(ctx context.Context, owner *poppy.Owner, cv *conversation.Conversation, messageID uuid.UUID, flowID uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":            "afterMessage",
		"conversation_id": cv.ID,
		"message_id":      messageID,
	})

	m, err := h.db.MessageGet(ctx, messageID)
	if err != nil {
		log.Errorf("Could not get the created message. err: %v", err)
		return
	}
	h.notifyHandler.PublishWebhookEvent(ctx, m.CustomerID, message.EventTypeMessageCreated, m)

	if flowID == uuid.Nil {
		return
	}
	if errFlow := h.conversationHandler.ExecuteFlow(ctx, cv, m, flowID, h.signInVariables(ctx, owner, cv.ID)); errFlow != nil {
		// the message is recorded and the request is accepted: the failure is only logged.
		log.Errorf("Could not execute the flow. flow_id: %s, err: %v", flowID, errFlow)
	}
}
