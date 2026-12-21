package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	mmmessage "monorepo/bin-message-manager/models/message"
	mmrequest "monorepo/bin-message-manager/pkg/listenhandler/models/request"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	"monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/sock"
)

// MessageV1MessageSend sends a message
func (r *requestHandler) MessageV1MessageSend(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *address.Address, destinations []address.Address, text string) (*mmmessage.Message, error) {

	uri := "/v1/messages"

	reqData := &mmrequest.V1DataMessagesPost{
		ID:           id,
		CustomerID:   customerID,
		Source:       source,
		Destinations: destinations,
		Text:         text,
	}

	m, err := json.Marshal(reqData)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodPost, "message/messages", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// MessageV1MessageSendRedacted sends a message like MessageV1MessageSend, but message-manager stores, publishes and
// returns a placeholder instead of the text. It uses its own route, so a message-manager that does not know it answers
// 404 and never stores the text. The caller must not send the same text again through MessageV1MessageSend when the
// call fails.
func (r *requestHandler) MessageV1MessageSendRedacted(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *address.Address, destinations []address.Address, text string) (*mmmessage.Message, error) {

	uri := "/v1/messages/redacted"

	reqData := &mmrequest.V1DataMessagesPost{
		ID:           id,
		CustomerID:   customerID,
		Source:       source,
		Destinations: destinations,
		Text:         text,
	}

	m, err := json.Marshal(reqData)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodPost, "message/messages/redacted", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// MessageV1MessageSendMMS sends a message with medias.
//
// It uses its own route and not the route of MessageV1MessageSend, so a message-manager that does
// not know medias answers 404 and cannot send the message as a text only sms. The long timeout is
// for the media check of message-manager, which calls the storage-manager before it creates the
// message.
func (r *requestHandler) MessageV1MessageSendMMS(ctx context.Context, id uuid.UUID, customerID uuid.UUID, source *address.Address, destinations []address.Address, text string, medias []uuid.UUID) (*mmmessage.Message, error) {

	uri := "/v1/messages/mms"

	reqData := &mmrequest.V1DataMessagesMMSPost{
		ID:           id,
		CustomerID:   customerID,
		Source:       source,
		Destinations: destinations,
		Text:         text,
		Medias:       medias,
	}

	m, err := json.Marshal(reqData)
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodPost, "message/messages/mms", requestTimeoutLong, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// MessageV1MessageList gets the messages
func (r *requestHandler) MessageV1MessageList(ctx context.Context, pageToken string, pageSize uint64, filters map[mmmessage.Field]any) ([]mmmessage.Message, error) {
	uri := fmt.Sprintf("/v1/messages?page_token=%s&page_size=%d", url.QueryEscape(pageToken), pageSize)

	m, err := json.Marshal(filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not marshal filters")
	}

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodGet, "message/messages", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res []mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return res, nil
}

// MessageV1MessageGet gets the message
func (r *requestHandler) MessageV1MessageGet(ctx context.Context, id uuid.UUID) (*mmmessage.Message, error) {

	uri := fmt.Sprintf("/v1/messages/%s", id)

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodGet, "message/messages", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// MessageV1MessageDelete deletes the message
func (r *requestHandler) MessageV1MessageDelete(ctx context.Context, id uuid.UUID) (*mmmessage.Message, error) {

	uri := fmt.Sprintf("/v1/messages/%s", id)

	tmp, err := r.sendRequestMessage(ctx, uri, sock.RequestMethodDelete, "message/messages", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res mmmessage.Message
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
