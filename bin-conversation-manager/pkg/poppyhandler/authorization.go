package poppyhandler

import (
	"context"
	stderrors "errors"
	"slices"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// AuthorizationRequest records that the company agent needs the user to sign in with the scopes
// (specification 8.11). The scope is a space separated list of scope names that the configuration offers.
// The event is not an answer: it does not change the working state of the conversation.
func (h *poppyHandler) AuthorizationRequest(ctx context.Context, customerID, conversationID uuid.UUID, scope string) error {
	st, err := h.db.PoppyStateGet(ctx, conversationID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return poppy.ErrNotFound().Wrap(err)
		}
		return errors.Wrapf(err, "could not get the poppy state")
	}
	if st.CustomerID != customerID {
		return poppy.ErrNotFound()
	}
	if st.Closed {
		return poppy.ErrClosed()
	}

	cv, err := h.db.ConversationGet(ctx, conversationID)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return poppy.ErrNotFound().Wrap(err)
		}
		return errors.Wrapf(err, "could not get the conversation")
	}
	if cv.TMDelete != nil {
		return poppy.ErrNotFound()
	}

	config, err := h.reqHandler.WebchatV1PoppyGet(ctx, customerID, st.PoppyID)
	if err != nil {
		return errors.Wrapf(err, "could not get the poppy configuration")
	}
	if !config.SignInEnabled {
		return poppy.ErrInvalidRequest("sign-in is not enabled")
	}

	scopes := strings.Fields(scope)
	offered := config.ScopeNames()
	if len(scopes) == 0 || slices.ContainsFunc(scopes, func(s string) bool { return !slices.Contains(offered, s) }) {
		return poppy.ErrInvalidRequest("scope must name scopes of the configuration")
	}

	w := &poppy.Write{
		Self: &poppy.StateChange{
			ConversationID: conversationID,
			RequireOpen:    true,
			Events: []*poppy.Event{{
				Type:  poppy.EventTypeAuthorization,
				Error: poppy.AuthorizationErrorInsufficientScope,
				Scope: strings.Join(scopes, " "),
			}},
		},
	}
	if errWrite := h.db.PoppyWrite(ctx, w); errWrite != nil {
		if stderrors.Is(errWrite, dbhandler.ErrConditionFailed) {
			return poppy.ErrClosed()
		}
		return errors.Wrapf(errWrite, "could not write the authorization event")
	}

	return nil
}
