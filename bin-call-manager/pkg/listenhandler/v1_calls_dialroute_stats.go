package listenhandler

import (
	"context"
	"encoding/json"

	"github.com/sirupsen/logrus"

	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-call-manager/pkg/listenhandler/models/request"
)

// processV1CallsDialrouteStatsPost handles POST /v1/calls/dialroute-stats request.
// It is read only: it counts the outgoing calls that ended on the given dial routes in a time window.
// The request is not attached to the logger fields: it carries up to 500 ids.
// The times are RFC 3339 with microseconds in UTC, as the requesthandler client sends them.
func (h *listenHandler) processV1CallsDialrouteStatsPost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	log := logrus.WithField("func", "processV1CallsDialrouteStatsPost")

	var req request.V1DataCallsDialrouteStatsPost
	if err := json.Unmarshal(m.Data, &req); err != nil {
		log.Debugf("Could not unmarshal the data. err: %v", err)
		return simpleResponse(400), nil
	}

	start, err := utilhandler.TimeParseWithError(req.TMStart)
	if err != nil {
		log.Debugf("Could not parse tm_start. err: %v", err)
		return simpleResponse(400), nil
	}
	end, err := utilhandler.TimeParseWithError(req.TMEnd)
	if err != nil {
		log.Debugf("Could not parse tm_end. err: %v", err)
		return simpleResponse(400), nil
	}

	stats, err := h.callHandler.DialrouteStats(ctx, req.DialrouteIDs, start, end)
	if err != nil {
		log.Debugf("Could not get the dialroute stats. err: %v", err)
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
