package poppyhandler

import (
	"context"
	stderrors "errors"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-conversation-manager/internal/convtitle"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/messagehandler"
	"monorepo/bin-conversation-manager/pkg/poppymetrics"
)

// columnMaxChars is the length of the varchar(255) columns that hold the request id and the name.
const columnMaxChars = 255

// fitColumn cuts a value to the length of a varchar(255) column. The full request id and the full user id
// stay in the request record and the state row.
func fitColumn(s string) string {
	r := []rune(s)
	if len(r) <= columnMaxChars {
		return s
	}
	return string(r[:columnMaxChars])
}

// newUserMessage returns the message row of a message of the user.
func newUserMessage(cv *conversation.Conversation, messageID uuid.UUID, requestID string, text string) *message.Message {
	source, destination := messagehandler.DeriveEndpoints(cv, message.DirectionIncoming)
	return &message.Message{
		Identity:       commonidentity.Identity{ID: messageID, CustomerID: cv.CustomerID},
		ConversationID: cv.ID,
		Direction:      message.DirectionIncoming,
		Status:         message.StatusDone,
		ReferenceType:  message.ReferenceTypePoppy,
		ReferenceID:    messageID,
		Source:         source,
		Destination:    destination,
		TransactionID:  fitColumn(requestID),
		Text:           text,
	}
}

// Create creates a conversation with its first message and runs the flow.
func (h *poppyHandler) Create(
	ctx context.Context,
	owner poppy.Owner,
	requestID string,
	requestHash string,
	flowID uuid.UUID,
	parentID uuid.UUID,
	userRequestedEventID string,
	msg *poppy.Message,
) (*poppy.Accepted, error) {
	if err := validateRequest(&owner, requestID, requestHash); err != nil {
		return nil, err
	}
	if msg == nil {
		return nil, poppy.ErrInvalidRequest("a message is required")
	}
	if err := msg.Validate(requestID); err != nil {
		return nil, poppy.ErrInvalidRequest(err.Error())
	}
	if !msg.TriggersFlow() {
		return nil, poppy.ErrInvalidRequest("the first message needs text, data or extensions")
	}

	if res, found, err := h.replay(ctx, &owner, requestID, requestHash); err != nil || found {
		return res, err
	}

	var parent *poppy.State
	if parentID != uuid.Nil {
		var err error
		if parent, err = h.checkParent(ctx, &owner, parentID, userRequestedEventID); err != nil {
			return nil, err
		}
	} else if userRequestedEventID != "" {
		return nil, poppy.ErrInvalidRequest("user_requested_event_id needs a parent conversation")
	}

	for attempt := 0; attempt < 2; attempt++ {
		id := h.utilHandler.UUIDCreate()
		messageID := h.utilHandler.UUIDCreate()

		self := commonaddress.Address{Type: commonaddress.TypePoppy, Target: owner.PoppyID.String()}
		peer := commonaddress.Address{Type: commonaddress.TypePoppy, Target: owner.UserID}
		name, detail := convtitle.Build(conversation.TypePoppy, peer)
		name = fitColumn(name)
		cv := &conversation.Conversation{
			Identity: commonidentity.Identity{ID: id, CustomerID: owner.CustomerID},
			Owner:    commonidentity.Owner{OwnerType: commonidentity.OwnerTypeNone, OwnerID: uuid.Nil},
			Name:     name,
			Detail:   detail,
			Type:     conversation.TypePoppy,
			Self:     self,
			Peer:     peer,
		}

		now := time.Now().UTC()
		if t := h.utilHandler.TimeNow(); t != nil {
			now = t.UTC()
		}
		st := &poppy.State{
			ConversationID:       id,
			CustomerID:           owner.CustomerID,
			PoppyID:              owner.PoppyID,
			ClientID:             owner.ClientID,
			UserID:               owner.UserID,
			ParentConversationID: parentID,
			Handoff:              poppy.HandoffNone,
			Responder:            poppy.ResponderAgent,
			PendingRequests:      1,
			TMPending:            &now,
			AccountPhoneNumber:   owner.Account().PhoneNumber,
			AccountEmail:         owner.Account().Email,
			AccountScope:         accountScope(&owner),
		}
		if parent != nil {
			// a Direct conversation uses the account of its parent.
			st.AccountPhoneNumber = parent.AccountPhoneNumber
			st.AccountEmail = parent.AccountEmail
			st.AccountScope = parent.AccountScope
		}

		w := &poppy.Write{
			Request:         newRequest(&owner, requestID, requestHash, id),
			NewConversation: cv,
			NewState:        st,
			Self: &poppy.StateChange{
				ConversationID: id,
				RequireOpen:    true,
				Events:         []*poppy.Event{{Type: poppy.EventTypeMessage, Message: msg}},
			},
			Message: newUserMessage(cv, messageID, requestID, msg.Text),
		}
		if parent != nil {
			nilID := uuid.Nil
			account := parent.Account()
			w.Parent = &poppy.StateChange{
				ConversationID:     parentID,
				ExpectAccount:      &account,
				RequireOpen:        true,
				ExpectOpenDirectID: &nilID,
				SetOpenDirectID:    &id,
				Events:             []*poppy.Event{{Type: poppy.EventTypeDirectOpened, ConversationID: id.String()}},
			}
		}

		res, replayed, err := h.write(ctx, &owner, requestID, requestHash, id, w)
		if err != nil {
			if stderrors.Is(err, dbhandler.ErrConditionFailed) && parent != nil {
				// the parent was closed or got a Direct conversation after it was read.
				current, errExplain := h.explainCondition(ctx, &owner, parentID)
				if errExplain != nil {
					return nil, errExplain
				}
				parent = current
				continue
			}
			return nil, errors.Wrapf(err, "could not create the poppy conversation")
		}

		// a replayed response carries the conversation id of the first request: nothing to publish.
		if replayed {
			return res, nil
		}
		poppymetrics.ConversationCreated(parentID != uuid.Nil)
		poppymetrics.Message(poppy.RoleUser, msg.Author)

		// the request is committed: a failure after this point is logged and the request is accepted.
		created, errGet := h.db.ConversationGet(ctx, id)
		if errGet != nil {
			logrus.WithField("conversation_id", id).Errorf("Could not get the created conversation. err: %v", errGet)
			created = cv
		}
		h.notifyHandler.PublishWebhookEvent(ctx, created.CustomerID, conversation.EventTypeConversationCreated, created)
		h.afterMessage(ctx, &owner, created, messageID, flowID)

		return res, nil
	}

	return nil, poppy.ErrInvalidRequest("the parent conversation changed while the request was handled")
}

// checkParent checks that a Direct conversation can be opened under the parent conversation.
func (h *poppyHandler) checkParent(ctx context.Context, owner *poppy.Owner, parentID uuid.UUID, userRequestedEventID string) (*poppy.State, error) {
	parent, _, err := h.getOwned(ctx, owner, parentID)
	if err != nil {
		return nil, err
	}
	if parent.IsDirect() {
		return nil, poppy.ErrInvalidRequest("a Direct conversation can not have a Direct conversation")
	}
	if errWritable := checkWritable(parent); errWritable != nil {
		return nil, errWritable
	}

	if userRequestedEventID != "" {
		convID, _, ev, errEvent := h.db.PoppyEventGetByID(ctx, userRequestedEventID)
		if errEvent != nil && !stderrors.Is(errEvent, dbhandler.ErrNotFound) {
			return nil, errors.Wrapf(errEvent, "could not get the user requested event")
		}
		if errEvent != nil || convID != parentID || ev.Type != poppy.EventTypeUserRequested {
			return nil, poppy.ErrInvalidRequest("user_requested_event_id is not a user_requested event of the parent conversation")
		}
	}

	return parent, nil
}

// MessageCreate adds a message of the user to the conversation and runs the flow.
func (h *poppyHandler) MessageCreate(
	ctx context.Context,
	owner poppy.Owner,
	conversationID uuid.UUID,
	requestID string,
	requestHash string,
	flowID uuid.UUID,
	msg *poppy.Message,
) (*poppy.Accepted, error) {
	if err := validateRequest(&owner, requestID, requestHash); err != nil {
		return nil, err
	}
	if msg == nil {
		return nil, poppy.ErrInvalidRequest("a message is required")
	}
	if err := msg.Validate(requestID); err != nil {
		return nil, poppy.ErrInvalidRequest(err.Error())
	}

	if res, found, err := h.replay(ctx, &owner, requestID, requestHash); err != nil || found {
		return res, err
	}

	trigger := msg.TriggersFlow()

	for attempt := 0; attempt < maxCloseAttempts; attempt++ {
		st, cv, err := h.getOwned(ctx, &owner, conversationID)
		if err != nil {
			return nil, err
		}
		if errWritable := checkWritable(st); errWritable != nil {
			return nil, errWritable
		}

		nilID := uuid.Nil
		account := st.Account()
		self := &poppy.StateChange{
			ConversationID:     conversationID,
			ExpectAccount:      &account,
			RequireOpen:        true,
			ExpectOpenDirectID: &nilID,
			Events:             []*poppy.Event{{Type: poppy.EventTypeMessage, Message: msg}},
		}
		w := &poppy.Write{
			Request: newRequest(&owner, requestID, requestHash, conversationID),
			Self:    self,
		}

		var messageID uuid.UUID
		if trigger {
			// who answers the message is decided from the state that was read.
			responder := st.Responder
			self.ExpectResponder = &responder
			self.Pending = poppy.PendingInc
			messageID = h.utilHandler.UUIDCreate()
			w.Message = newUserMessage(cv, messageID, requestID, msg.Text)
		}

		res, replayed, err := h.write(ctx, &owner, requestID, requestHash, conversationID, w)
		if err != nil {
			if stderrors.Is(err, dbhandler.ErrConditionFailed) {
				// the state changed after it was read: read it again and decide again.
				continue
			}
			return nil, errors.Wrapf(err, "could not add the message")
		}

		if !replayed {
			poppymetrics.Message(poppy.RoleUser, msg.Author)
		}

		if trigger && !replayed {
			if st.Responder == poppy.ResponderHuman {
				// a person answers: the message is only recorded.
				h.afterMessage(ctx, &owner, cv, messageID, uuid.Nil)
			} else {
				// ExecuteFlow decides by the owner of the conversation, which may be older than the state.
				unowned := *cv
				unowned.Owner = commonidentity.Owner{OwnerType: commonidentity.OwnerTypeNone, OwnerID: uuid.Nil}
				h.afterMessage(ctx, &owner, &unowned, messageID, flowID)
			}
		}

		return res, nil
	}

	return nil, cerrors.Internal(commonoutline.ServiceNameConversationManager, "POPPY_INTERNAL", "The state kept changing.")
}
