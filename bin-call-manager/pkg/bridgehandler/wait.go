package bridgehandler

import (
	"context"
	"fmt"
	"time"

	"github.com/pkg/errors"

	"monorepo/bin-call-manager/models/bridge"
)

// WaitAsteriskID waits until the row of the bridge reports an asterisk id other than the given alias, and returns the row.
//
// Start inserts the row with the asterisk id it was given, which is a routing alias on the confbridge path. The
// BridgeCreated event replaces it with the id of the asterisk that holds the bridge, and a caller that needs the real
// id (the dial address of the join, the routing of the following requests) must not use the bridge before that.
// The row is read from the database each time (the cache write is best effort). It fails at once when the row is
// missing or ended, and at the latest after waitAsteriskIDTimeout.
func (h *bridgeHandler) WaitAsteriskID(ctx context.Context, id string, alias string) (*bridge.Bridge, error) {
	cctx, cancel := context.WithTimeout(ctx, waitAsteriskIDTimeout)
	defer cancel()

	ticker := time.NewTicker(waitAsteriskIDInterval)
	defer ticker.Stop()

	for {
		res, err := h.db.BridgeGetFromDB(cctx, id)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get the bridge. bridge_id: %s", id)
		}
		if res.TMDelete != nil {
			return nil, fmt.Errorf("the bridge is ended. bridge_id: %s", id)
		}
		if res.AsteriskID != alias {
			return res, nil
		}

		select {
		case <-cctx.Done():
			return nil, errors.Wrapf(cctx.Err(), "the bridge did not report its asterisk id. bridge_id: %s", id)
		case <-ticker.C:
		}
	}
}
