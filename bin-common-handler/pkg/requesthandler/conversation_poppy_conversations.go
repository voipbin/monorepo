package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"
	cvpoppy "monorepo/bin-conversation-manager/models/poppy"
	cvrequest "monorepo/bin-conversation-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
)

// poppyRequest sends the request of the poppy conversation and parses the response into out.
func (r *requestHandler) poppyRequest(ctx context.Context, uri string, method sock.RequestMethod, resource string, data any, out any) error {
	m, err := json.Marshal(data)
	if err != nil {
		return errors.Wrapf(err, "could not marshal the request")
	}

	tmp, err := r.sendRequestConversation(ctx, uri, method, resource, requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return err
	}

	return parseResponse(tmp, out)
}

// ConversationV1PoppyConversationCreate sends a request to conversation-manager to create a poppy
// conversation with its first message. A parentID makes it a Direct conversation.
func (r *requestHandler) ConversationV1PoppyConversationCreate(
	ctx context.Context,
	owner cvpoppy.Owner,
	requestID string,
	requestHash string,
	flowID uuid.UUID,
	parentID uuid.UUID,
	userRequestedEventID string,
	msg *cvpoppy.Message,
) (*cvpoppy.Accepted, error) {
	data := &cvrequest.V1DataPoppyConversationsPost{
		Owner:                owner,
		RequestID:            requestID,
		RequestHash:          requestHash,
		FlowID:               flowID,
		ParentConversationID: parentID,
		UserRequestedEventID: userRequestedEventID,
		Message:              msg,
	}

	var res cvpoppy.Accepted
	if err := r.poppyRequest(ctx, "/v1/poppy_conversations", sock.RequestMethodPost, "conversation/poppy_conversations", data, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// ConversationV1PoppyConversationMessageCreate sends a request to conversation-manager to add a message
// of the user to the poppy conversation.
func (r *requestHandler) ConversationV1PoppyConversationMessageCreate(
	ctx context.Context,
	owner cvpoppy.Owner,
	conversationID uuid.UUID,
	requestID string,
	requestHash string,
	flowID uuid.UUID,
	msg *cvpoppy.Message,
) (*cvpoppy.Accepted, error) {
	uri := fmt.Sprintf("/v1/poppy_conversations/%s/messages", conversationID)
	data := &cvrequest.V1DataPoppyConversationsIDMessagesPost{
		Owner:       owner,
		RequestID:   requestID,
		RequestHash: requestHash,
		FlowID:      flowID,
		Message:     msg,
	}

	var res cvpoppy.Accepted
	if err := r.poppyRequest(ctx, uri, sock.RequestMethodPost, "conversation/poppy_conversations/messages", data, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// ConversationV1PoppyConversationEventList sends a request to conversation-manager to read the events of
// the poppy conversation after the cursor.
func (r *requestHandler) ConversationV1PoppyConversationEventList(
	ctx context.Context,
	owner cvpoppy.Owner,
	conversationID uuid.UUID,
	cursor string,
	size int,
) (*cvpoppy.EventList, error) {
	uri := fmt.Sprintf("/v1/poppy_conversations/%s/events", conversationID)
	data := &cvrequest.V1DataPoppyConversationsIDEventsGet{
		Owner:  owner,
		Cursor: cursor,
		Size:   size,
	}

	var res cvpoppy.EventList
	if err := r.poppyRequest(ctx, uri, sock.RequestMethodGet, "conversation/poppy_conversations/events", data, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

func (r *requestHandler) conversationV1PoppyConversationAction(
	ctx context.Context,
	owner cvpoppy.Owner,
	conversationID uuid.UUID,
	action string,
	requestID string,
	requestHash string,
) (*cvpoppy.Accepted, error) {
	uri := fmt.Sprintf("/v1/poppy_conversations/%s/%s", conversationID, action)
	data := &cvrequest.V1DataPoppyConversationsIDActionPost{
		Owner:       owner,
		RequestID:   requestID,
		RequestHash: requestHash,
	}

	var res cvpoppy.Accepted
	if err := r.poppyRequest(ctx, uri, sock.RequestMethodPost, "conversation/poppy_conversations/"+action, data, &res); err != nil {
		return nil, err
	}

	return &res, nil
}

// ConversationV1PoppyConversationHandoff sends a request to conversation-manager to ask a person to join.
func (r *requestHandler) ConversationV1PoppyConversationHandoff(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	return r.conversationV1PoppyConversationAction(ctx, owner, conversationID, "handoff", requestID, requestHash)
}

// ConversationV1PoppyConversationHandoffCancel sends a request to conversation-manager to cancel the pending handoff.
func (r *requestHandler) ConversationV1PoppyConversationHandoffCancel(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	return r.conversationV1PoppyConversationAction(ctx, owner, conversationID, "handoff/cancel", requestID, requestHash)
}

// ConversationV1PoppyConversationClose sends a request to conversation-manager to close the poppy conversation.
func (r *requestHandler) ConversationV1PoppyConversationClose(ctx context.Context, owner cvpoppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*cvpoppy.Accepted, error) {
	return r.conversationV1PoppyConversationAction(ctx, owner, conversationID, "close", requestID, requestHash)
}

// ConversationV1PoppyConversationAuthorizationRequest sends a request to conversation-manager to record
// that the user of the poppy conversation is asked to sign in with the scopes, a space separated list.
func (r *requestHandler) ConversationV1PoppyConversationAuthorizationRequest(ctx context.Context, conversationID uuid.UUID, customerID uuid.UUID, scope string) error {
	uri := fmt.Sprintf("/v1/poppy_conversations/%s/authorization", conversationID)
	data := &cvrequest.V1DataPoppyConversationsIDAuthorizationPost{
		CustomerID: customerID,
		Scope:      scope,
	}

	return r.poppyRequest(ctx, uri, sock.RequestMethodPost, "conversation/poppy_conversations/authorization", data, nil)
}
