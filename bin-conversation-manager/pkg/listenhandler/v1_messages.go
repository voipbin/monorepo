package listenhandler

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/listenhandler/models/request"
	"monorepo/bin-conversation-manager/pkg/messagehandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// processV1MessagesPost handles
// POST /v1/messages request
func (h *listenHandler) processV1MessagesPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processV1MessagesPost",
		"uri":    m.URI,
		"method": m.Method,
	})

	var req request.V1DataMessagesPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}

	var tmp *message.Message
	var err error
	if req.AgentID != nil && *req.AgentID != uuid.Nil {
		tmp, err = h.conversationHandler.MessageSendByAgent(ctx, req.ConversationID, req.Text, req.Medias, *req.AgentID)
	} else {
		tmp, err = h.conversationHandler.MessageSend(ctx, req.ConversationID, req.Text, req.Medias)
	}
	if err != nil {
		log.Errorf("Could not send the message. err: %v", err)
		return errorResponse(err), nil
	}

	data, err := json.Marshal(tmp)
	if err != nil {
		log.Debugf("Could not marshal the response message. message: %v, err: %v", tmp, err)
		return simpleResponse(500), nil
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}

	return res, nil
}

// processV1MessagesGet handles
// /v1/messages GET
func (h *listenHandler) processV1MessagesGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processV1MessagesGet",
		"uri":    m.URI,
		"method": m.Method,
	})
	log.Debug("Received request.")

	u, err := url.Parse(m.URI)
	if err != nil {
		return nil, err
	}

	// parse the pagination params
	tmpSize, _ := strconv.Atoi(u.Query().Get(PageSize))
	pageSize := uint64(tmpSize)
	pageToken := u.Query().Get(PageToken)

	var req map[string]any
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Errorf("Could not marshal the data. err: %v", err)
		return nil, err
	}

	filters, err := message.ConvertStringMapToFieldMap(req)
	if err != nil {
		log.Errorf("Could not convert the filters. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.messageHandler.List(ctx, pageToken, pageSize, filters)
	if err != nil {
		log.Errorf("Could not get conversation message. err: %v", err)
		return nil, err
	}

	data, err := json.Marshal(tmp)
	if err != nil {
		log.Errorf("Could not marshal the res. err: %v", err)
		return nil, err
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}

	return res, nil
}

// processV1MessagesCreatePost handles
// POST /v1/messages/create request
func (h *listenHandler) processV1MessagesCreatePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":   "processV1MessagesCreatePost",
		"uri":    m.URI,
		"method": m.Method,
	})

	var req request.V1DataMessagesCreatePost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}

	tmp, err := h.messageHandler.Create(ctx, messagehandler.MessageCreateArgs{
		ID:             req.ID,
		CustomerID:     req.CustomerID,
		ConversationID: req.ConversationID,
		Direction:      req.Direction,
		Status:         req.Status,
		ReferenceType:  req.ReferenceType,
		ReferenceID:    req.ReferenceID,
		TransactionID:  req.TransactionID,
		Text:           req.Text,
		Medias:         req.Medias,
		Source:         req.Source,
		Destination:    req.Destination,
	})
	if err != nil {
		log.Errorf("Could not create the message. err: %v", err)
		return errorResponse(err), nil
	}

	data, err := json.Marshal(tmp)
	if err != nil {
		log.Debugf("Could not marshal the response message. message: %v, err: %v", tmp, err)
		return simpleResponse(500), nil
	}

	res := &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}

	return res, nil
}
