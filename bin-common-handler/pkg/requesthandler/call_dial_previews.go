package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gofrs/uuid"

	cmdialroutestat "monorepo/bin-call-manager/models/dialroutestat"
	cmdialspec "monorepo/bin-call-manager/models/dialspec"
	cmrtpstat "monorepo/bin-call-manager/models/rtpstat"
	cmrequest "monorepo/bin-call-manager/pkg/listenhandler/models/request"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/utilhandler"
)

// CallV1DialPreview asks call-manager for the dial spec (request URI, headers, codec header) that an outgoing call
// to the destination through the provider would use. No call or channel is created.
func (r *requestHandler) CallV1DialPreview(ctx context.Context, providerID uuid.UUID, destination string) (*cmdialspec.DialSpec, error) {
	uri := "/v1/dial-previews"

	m, err := json.Marshal(cmrequest.V1DataDialPreviewsPost{ProviderID: providerID, Destination: destination})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestCall(ctx, uri, sock.RequestMethodPost, "call/dial-previews", requestTimeoutDefault, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res cmdialspec.DialSpec
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// CallV1CallRTPStats asks call-manager for the packet counters of the live media of the call.
func (r *requestHandler) CallV1CallRTPStats(ctx context.Context, callID uuid.UUID) (*cmrtpstat.Stats, error) {
	uri := fmt.Sprintf("/v1/calls/%s/rtp-stats", callID)

	tmp, err := r.sendRequestCall(ctx, uri, sock.RequestMethodGet, "call/calls/rtp-stats", requestTimeoutDefault, 0, ContentTypeJSON, nil)
	if err != nil {
		return nil, err
	}

	var res cmrtpstat.Stats
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}

// CallV1CallDialrouteStats asks call-manager for the count of the outgoing calls that ended on the dial routes
// in [start, end), by hangup reason. It is read only. call-manager refuses more than 500 ids, a window over 25 hours
// and, while two such queries run, a further one (a typed resource exhausted error).
func (r *requestHandler) CallV1CallDialrouteStats(ctx context.Context, dialrouteIDs []uuid.UUID, start, end time.Time) (*cmdialroutestat.Stats, error) {
	uri := "/v1/calls/dialroute-stats"

	m, err := json.Marshal(cmrequest.V1DataCallsDialrouteStatsPost{
		DialrouteIDs: dialrouteIDs,
		TMStart:      start.UTC().Format(utilhandler.ISO8601Layout),
		TMEnd:        end.UTC().Format(utilhandler.ISO8601Layout),
	})
	if err != nil {
		return nil, err
	}

	tmp, err := r.sendRequestCall(ctx, uri, sock.RequestMethodPost, "call/calls/dialroute-stats", 15000, 0, ContentTypeJSON, m)
	if err != nil {
		return nil, err
	}

	var res cmdialroutestat.Stats
	if errParse := parseResponse(tmp, &res); errParse != nil {
		return nil, errParse
	}

	return &res, nil
}
