package listenhandler

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-call-manager/pkg/listenhandler/models/request"
)

// processV1DialPreviewsPost handles POST /v1/dial-previews request.
// It returns the dial spec of an outgoing call without creating anything.
func (h *listenHandler) processV1DialPreviewsPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "processV1DialPreviewsPost",
		"request": m,
	})

	var req request.V1DataDialPreviewsPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}
	if req.Destination == "" || req.ProviderID == uuid.Nil {
		return simpleResponse(400), nil
	}

	spec, err := h.callHandler.DialPreview(ctx, req.ProviderID, req.Destination)
	if err != nil {
		log.Debugf("Could not get the dial preview. err: %v", err)
		return errorResponse(err), nil
	}

	data, err := json.Marshal(spec)
	if err != nil {
		log.Errorf("Could not marshal the response. err: %v", err)
		return simpleResponse(500), nil
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}, nil
}

// processV1CallsIDRTPStatsGet handles GET /v1/calls/<call-id>/rtp-stats request.
func (h *listenHandler) processV1CallsIDRTPStatsGet(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":    "processV1CallsIDRTPStatsGet",
		"request": m,
	})

	uriItems := strings.Split(m.URI, "/")
	if len(uriItems) < 5 {
		return simpleResponse(400), nil
	}
	callID := uuid.FromStringOrNil(uriItems[3])

	stats, err := h.callHandler.RTPStats(ctx, callID)
	if err != nil {
		log.Debugf("Could not get the rtp stats. err: %v", err)
		return errorResponse(err), nil
	}

	data, err := json.Marshal(stats)
	if err != nil {
		log.Errorf("Could not marshal the response. err: %v", err)
		return simpleResponse(500), nil
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}, nil
}
