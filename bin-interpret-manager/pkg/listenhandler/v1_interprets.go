package listenhandler

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/listenhandler/models/request"
)

// jsonResponse marshals the domain value into a 200 response.
func jsonResponse(v any) *sock.Response {
	data, err := json.Marshal(v)
	if err != nil {
		logrus.Errorf("Could not marshal the response. err: %v", err)
		return simpleResponse(500)
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}
}

// idFromURI returns the interpret id of /v1/interprets/<id>[/...].
func idFromURI(uri string) uuid.UUID {
	items := strings.Split(strings.SplitN(uri, "?", 2)[0], "/")
	if len(items) < 4 {
		return uuid.Nil
	}

	return uuid.FromStringOrNil(items[3])
}

// processV1InterpretsPost handles POST /v1/interprets.
func (h *listenHandler) processV1InterpretsPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataInterpretsPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}

	res, err := h.interpretHandler.Create(ctx, req.CustomerID, req.ActiveflowID, req.CallID, req.Options)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}

// processV1InterpretsConfbridgePost handles POST /v1/interprets/confbridge.
func (h *listenHandler) processV1InterpretsConfbridgePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataInterpretsConfbridgePost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}

	res, err := h.interpretHandler.CreateForConfbridge(ctx, req.CustomerID, req.ActiveflowID, req.ConfbridgeID, req.OriginCallID, req.OriginOptions, req.PeerOptions)
	if err != nil {
		return errorResponse(err), nil
	}
	if res == nil {
		res = []*interpret.Interpret{} // an empty result is a JSON array, never null
	}

	return jsonResponse(res), nil
}

// processV1InterpretsStopPost handles POST /v1/interprets/stop.
func (h *listenHandler) processV1InterpretsStopPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	var req request.V1DataInterpretsStopPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}

	switch {
	case req.CallID != nil && req.ConfbridgeID == nil:
		res, err := h.interpretHandler.StopByCall(ctx, *req.CallID)
		if err != nil {
			return errorResponse(err), nil
		}

		return jsonResponse(res), nil

	case req.ConfbridgeID != nil && req.CallID == nil:
		res, err := h.interpretHandler.StopByConfbridge(ctx, *req.ConfbridgeID)
		if err != nil {
			return errorResponse(err), nil
		}
		if res == nil {
			res = []*interpret.Interpret{} // an empty result is a JSON array, never null
		}

		return jsonResponse(res), nil

	default:
		return simpleResponse(400), nil
	}
}

// processV1InterpretsGet handles GET /v1/interprets.
func (h *listenHandler) processV1InterpretsGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	u, err := url.Parse(m.URI)
	if err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}

	tmpSize, _ := strconv.Atoi(u.Query().Get(PageSize))
	pageSize := uint64(tmpSize)
	pageToken := u.Query().Get(PageToken)

	tmpFilters, err := utilhandler.ParseFiltersFromRequestBody(m.Data)
	if err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}
	filters, err := utilhandler.ConvertFilters[interpret.FieldStruct, interpret.Field](interpret.FieldStruct{}, tmpFilters)
	if err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}

	res, err := h.interpretHandler.List(ctx, pageSize, pageToken, filters)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}

// processV1InterpretsIDGet handles GET /v1/interprets/<id>.
func (h *listenHandler) processV1InterpretsIDGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	id := idFromURI(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	res, err := h.interpretHandler.Get(ctx, id)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}

// processV1InterpretsIDDelete handles DELETE /v1/interprets/<id>.
func (h *listenHandler) processV1InterpretsIDDelete(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	id := idFromURI(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	res, err := h.interpretHandler.Delete(ctx, id)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}

// processV1InterpretsIDStopPost handles POST /v1/interprets/<id>/stop.
func (h *listenHandler) processV1InterpretsIDStopPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	id := idFromURI(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	res, err := h.interpretHandler.Stop(ctx, id)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}

// processV1InterpretsIDUtterancesGet handles GET /v1/interprets/<id>/utterances.
func (h *listenHandler) processV1InterpretsIDUtterancesGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	id := idFromURI(m.URI)
	if id == uuid.Nil {
		return simpleResponse(400), nil
	}

	u, err := url.Parse(m.URI)
	if err != nil {
		return simpleResponse(400), nil //nolint:nilerr // a malformed request is reported as a 400 response
	}
	tmpSize, _ := strconv.Atoi(u.Query().Get(PageSize))
	pageSize := uint64(tmpSize)
	pageToken := u.Query().Get(PageToken)

	res, err := h.interpretHandler.UtteranceList(ctx, id, pageSize, pageToken)
	if err != nil {
		return errorResponse(err), nil
	}

	return jsonResponse(res), nil
}
