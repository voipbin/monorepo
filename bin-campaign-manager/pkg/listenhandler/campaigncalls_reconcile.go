package listenhandler

import (
	"context"
	"encoding/json"
	"fmt"

	"monorepo/bin-common-handler/models/sock"
)

// v1CampaigncallsReconcilePost handles the /v1/campaigncalls/reconcile POST request. Internal only,
// requested by the "campaigncall-reconcile" schedule of bin-schedule-manager and not exposed by
// bin-api-manager. A pass that ran returns 200 even when single rows failed; the counts say so.
func (h *listenHandler) v1CampaigncallsReconcilePost(ctx context.Context, m *sock.Request) (*sock.Response, error) {
	result, err := h.campaignHandler.ReconcileCampaigncalls(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not reconcile the campaigncalls. err: %w", err)
	}

	data, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("could not marshal the result. err: %w", err)
	}

	return &sock.Response{
		StatusCode: 200,
		DataType:   "application/json",
		Data:       data,
	}, nil
}
