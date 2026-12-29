package listenhandler

import (
	"context"
	"encoding/json"
	"time"

	"monorepo/bin-common-handler/models/sock"

	"github.com/pkg/errors"

	"monorepo/bin-flow-manager/pkg/listenhandler/models/request"
)

// The verification that an AI starts. The requests and the results are not logged.

func verificationResponse(res any) (*sock.Response, error) {
	data, err := json.Marshal(res)
	if err != nil {
		return nil, errors.Wrap(err, "could not marshal the result")
	}

	return &sock.Response{StatusCode: 200, DataType: "application/json", Data: data}, nil
}

// verificationError drops the chain of the error of a handler, so that these requests are never answered with 404. A
// caller reads a 404 as "this instance has no verification" and treats the input as a normal one.
func verificationError(err error) error {
	return errors.Errorf("could not handle the verification. err: %v", err)
}

// v1VerificationsStartPost handles /v1/verifications/start POST request.
func (h *listenHandler) v1VerificationsStartPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataVerificationsStartPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal the data")
	}

	res, err := h.activeflowHandler.VerificationAIStart(ctx, req.CustomerID, req.ReferenceType, req.ReferenceID, req.ActiveflowID, req.Method)
	if err != nil {
		return nil, verificationError(err)
	}

	return verificationResponse(res)
}

// v1VerificationsInputPost handles /v1/verifications/input POST request.
func (h *listenHandler) v1VerificationsInputPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataVerificationsInputPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal the data")
	}

	res, err := h.activeflowHandler.VerificationAIInput(ctx, req.CustomerID, req.ConversationID, req.ActiveflowID)
	if err != nil {
		return nil, verificationError(err)
	}

	return verificationResponse(res)
}

// v1VerificationsDigitPost handles /v1/verifications/digit POST request.
func (h *listenHandler) v1VerificationsDigitPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataVerificationsDigitPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal the data")
	}

	pressed := time.Time{}
	if req.TMPressed != nil {
		pressed = *req.TMPressed
	}

	res, err := h.activeflowHandler.VerificationAIDigit(ctx, req.CustomerID, req.CallID, req.Digit, pressed)
	if err != nil {
		return nil, verificationError(err)
	}

	return verificationResponse(res)
}

// v1VerificationsStatusPost handles /v1/verifications/status POST request.
func (h *listenHandler) v1VerificationsStatusPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataVerificationsStatusPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return nil, errors.Wrap(err, "could not unmarshal the data")
	}

	res, err := h.activeflowHandler.VerificationAIGet(ctx, req.CustomerID, req.ReferenceType, req.ReferenceID)
	if err != nil {
		return nil, verificationError(err)
	}

	return verificationResponse(res)
}
