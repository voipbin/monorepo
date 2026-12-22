// Package poppyhandler handles the Personal Agent Protocol (Poppy) conversations: ownership, request id
// replay, state changes and the ordered events of a conversation.
package poppyhandler

//go:generate mockgen -package poppyhandler -destination ./mock_main.go -source main.go -build_flags=-mod=mod

import (
	"context"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/conversationhandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
)

// PoppyHandler defines the poppy conversation operations. Every operation is scoped to an owner and
// every write operation carries a request id for the replay of a repeated request.
type PoppyHandler interface {
	// Create creates a conversation with its first message. A parentID makes it a Direct conversation.
	Create(
		ctx context.Context,
		owner poppy.Owner,
		requestID string,
		requestHash string,
		flowID uuid.UUID,
		parentID uuid.UUID,
		userRequestedEventID string,
		msg *poppy.Message,
	) (*poppy.Accepted, error)

	MessageCreate(
		ctx context.Context,
		owner poppy.Owner,
		conversationID uuid.UUID,
		requestID string,
		requestHash string,
		flowID uuid.UUID,
		msg *poppy.Message,
	) (*poppy.Accepted, error)

	EventList(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, cursor string, size int) (*poppy.EventList, error)

	Handoff(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error)
	HandoffCancel(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error)
	Close(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error)

	// AuthorizationRequest records that the company agent asks the user to sign in.
	AuthorizationRequest(ctx context.Context, customerID uuid.UUID, conversationID uuid.UUID, scope string) error

	// HandoffExpire ends the requests for a person that waited too long.
	HandoffExpire(ctx context.Context) error
}

type poppyHandler struct {
	utilHandler         utilhandler.UtilHandler
	reqHandler          requesthandler.RequestHandler
	db                  dbhandler.DBHandler
	notifyHandler       notifyhandler.NotifyHandler
	conversationHandler conversationhandler.ConversationHandler
}

// NewPoppyHandler returns a new PoppyHandler.
func NewPoppyHandler(
	reqHandler requesthandler.RequestHandler,
	db dbhandler.DBHandler,
	notifyHandler notifyhandler.NotifyHandler,
	conversationHandler conversationhandler.ConversationHandler,
) PoppyHandler {
	return &poppyHandler{
		utilHandler:         utilhandler.NewUtilHandler(),
		reqHandler:          reqHandler,
		db:                  db,
		notifyHandler:       notifyHandler,
		conversationHandler: conversationHandler,
	}
}
