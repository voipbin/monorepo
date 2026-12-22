package listenhandler

import (
	"context"
	"encoding/json"
	"strings"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/listenhandler/models/request"
)

// poppyJSONResponse returns the response of the given result.
func poppyJSONResponse(log *logrus.Entry, v any) *sock.Response {
	data, err := json.Marshal(v)
	if err != nil {
		log.Errorf("Could not marshal the response. err: %v", err)
		return simpleResponse(500)
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}
}

// poppyConversationID returns the conversation id of /v1/poppy_conversations/<id>/...
func poppyConversationID(uri string) uuid.UUID {
	items := strings.Split(uri, "/")
	if len(items) < 4 {
		return uuid.Nil
	}
	return uuid.FromStringOrNil(items[3])
}

// processV1PoppyConversationsPost handles
// /v1/poppy_conversations POST
func (h *listenHandler) processV1PoppyConversationsPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1PoppyConversationsPost")

	var req request.V1DataPoppyConversationsPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the request. err: %v", err)
		return simpleResponse(400), nil
	}

	res, err := h.poppyHandler.Create(ctx, req.Owner, req.RequestID, req.RequestHash, req.FlowID, req.ParentConversationID, req.UserRequestedEventID, req.Message)
	if err != nil {
		return errorResponse(err), nil
	}

	return poppyJSONResponse(log, res), nil
}

// processV1PoppyConversationsIDMessagesPost handles
// /v1/poppy_conversations/<id>/messages POST
func (h *listenHandler) processV1PoppyConversationsIDMessagesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1PoppyConversationsIDMessagesPost")

	id := poppyConversationID(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppyConversationsIDMessagesPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the request. err: %v", err)
		return simpleResponse(400), nil
	}

	res, err := h.poppyHandler.MessageCreate(ctx, req.Owner, id, req.RequestID, req.RequestHash, req.FlowID, req.Message)
	if err != nil {
		return errorResponse(err), nil
	}

	return poppyJSONResponse(log, res), nil
}

// processV1PoppyConversationsIDEventsGet handles
// /v1/poppy_conversations/<id>/events GET
func (h *listenHandler) processV1PoppyConversationsIDEventsGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1PoppyConversationsIDEventsGet")

	id := poppyConversationID(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppyConversationsIDEventsGet
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the request. err: %v", err)
		return simpleResponse(400), nil
	}

	res, err := h.poppyHandler.EventList(ctx, req.Owner, id, req.Cursor, req.Size)
	if err != nil {
		return errorResponse(err), nil
	}

	return poppyJSONResponse(log, res), nil
}

// processV1PoppyConversationsIDAction handles the POST of
// /v1/poppy_conversations/<id>/handoff, /handoff/cancel and /close.
func (h *listenHandler) processV1PoppyConversationsIDAction(
	ctx context.Context,
	m *sock.Request,
	action func(ctx context.Context, owner poppy.Owner, conversationID uuid.UUID, requestID string, requestHash string) (*poppy.Accepted, error),
) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1PoppyConversationsIDAction")

	id := poppyConversationID(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	var req request.V1DataPoppyConversationsIDActionPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the request. err: %v", err)
		return simpleResponse(400), nil
	}

	res, err := action(ctx, req.Owner, id, req.RequestID, req.RequestHash)
	if err != nil {
		return errorResponse(err), nil
	}

	return poppyJSONResponse(log, res), nil
}

// processV1PoppyConversationsIDAuthorizationPost handles
// /v1/poppy_conversations/<id>/authorization POST
func (h *listenHandler) processV1PoppyConversationsIDAuthorizationPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1PoppyConversationsIDAuthorizationPost")

	var req request.V1DataPoppyConversationsIDAuthorizationPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not unmarshal the request. err: %v", err)
		return simpleResponse(400), nil
	}

	if err := h.poppyHandler.AuthorizationRequest(ctx, req.CustomerID, poppyConversationID(m.URI), req.Scope); err != nil {
		return errorResponse(err), nil
	}

	return simpleResponse(200), nil
}
