package poppy

import (
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
)

const service = commonoutline.ServiceNameConversationManager

// ErrNotFound returns the error of a conversation that does not exist or does not belong to the caller.
func ErrNotFound() *cerrors.VoipbinError {
	return cerrors.NotFound(service, ReasonConversationNotFound, "The conversation was not found.")
}

// ErrClosed returns the error of a closed conversation.
func ErrClosed() *cerrors.VoipbinError {
	return cerrors.FailedPrecondition(service, ReasonConversationClosed, "The conversation is closed.")
}

// ErrDirectOpen returns the error of a conversation that has an open Direct conversation.
func ErrDirectOpen(directID uuid.UUID) *cerrors.VoipbinError {
	res := cerrors.FailedPrecondition(service, ReasonDirectConversationOp, "A Direct conversation is open.")
	res.Details = []map[string]any{{"conversation_id": directID.String()}}
	return res
}

// ErrRequestIDConflict returns the error of a request id reused with a different request.
func ErrRequestIDConflict() *cerrors.VoipbinError {
	return cerrors.AlreadyExists(service, ReasonRequestIDConflict, "The request id was used by a different request.")
}

// ErrInvalidCursor returns the error of a cursor that does not belong to the conversation.
func ErrInvalidCursor() *cerrors.VoipbinError {
	return cerrors.InvalidArgument(service, ReasonInvalidCursor, "The cursor is invalid.")
}

// ErrInvalidRequest returns the error of an invalid request.
func ErrInvalidRequest(message string) *cerrors.VoipbinError {
	return cerrors.InvalidArgument(service, ReasonInvalidRequest, message)
}

// ErrTextRequired returns the error of a message of the company without a text.
func ErrTextRequired() *cerrors.VoipbinError {
	return cerrors.InvalidArgument(service, ReasonTextRequired, "The text of the message is required.")
}

// ErrSignInRequired returns the error of a signed out request on a conversation that uses an account.
// The scope holds the scopes of the sign-in that bound the account, space separated.
func ErrSignInRequired(scope string) *cerrors.VoipbinError {
	res := cerrors.Unauthenticated(service, ReasonSignInRequired, "The conversation needs the user to sign in.")
	res.Details = []map[string]any{{"scope": scope}}
	return res
}
