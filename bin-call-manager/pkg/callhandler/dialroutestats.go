package callhandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"monorepo/bin-call-manager/models/dialroutestat"
)

// limits of DialrouteStats. They bound the cost of the aggregate: dialroute_id has no index, so the query reads the
// calls of the window and filters them.
const (
	dialrouteStatsMaxIDs         = 500
	dialrouteStatsMaxWindow      = 25 * time.Hour
	dialrouteStatsMaxFuture      = 5 * time.Minute
	dialrouteStatsQueryTimeout   = 10 * time.Second
	dialrouteStatsMaxConcurrency = 2
)

func dialrouteStatsInvalid(reason, message string) error {
	return cerrors.InvalidArgument(commonoutline.ServiceNameCallManager, reason, message)
}

// newDialrouteStatsLimiter returns the limiter of the concurrent DialrouteStats queries of one process.
func newDialrouteStatsLimiter() chan struct{} {
	return make(chan struct{}, dialrouteStatsMaxConcurrency)
}

// DialrouteStats counts the outgoing calls that ended on the given dial routes in [start, end), by hangup reason.
// It is read only and built for the provider diagnosis. The limits are the number of ids, the window and the number of
// concurrent queries of this process (the cap is per process: every replica has its own).
func (h *callHandler) DialrouteStats(ctx context.Context, ids []uuid.UUID, start, end time.Time) (*dialroutestat.Stats, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":     "DialrouteStats",
		"id_count": len(ids),
		"tm_start": start,
		"tm_end":   end,
	})

	if len(ids) == 0 || len(ids) > dialrouteStatsMaxIDs {
		return nil, dialrouteStatsInvalid("INVALID_DIALROUTE_IDS", "The number of dialroute ids must be between 1 and 500.")
	}
	for _, id := range ids {
		if id == uuid.Nil {
			return nil, dialrouteStatsInvalid("INVALID_DIALROUTE_IDS", "A dialroute id is empty.")
		}
	}
	if !start.Before(end) || end.Sub(start) > dialrouteStatsMaxWindow {
		return nil, dialrouteStatsInvalid("INVALID_WINDOW", "The window must be positive and at most 25 hours.")
	}
	if end.After(time.Now().Add(dialrouteStatsMaxFuture)) {
		return nil, dialrouteStatsInvalid("INVALID_WINDOW", "The window must not end in the future.")
	}

	// a nil limiter (a handler built without NewCallHandler) means no limit
	if h.dialrouteStatsLimiter != nil {
		select {
		case h.dialrouteStatsLimiter <- struct{}{}:
			defer func() { <-h.dialrouteStatsLimiter }()
		default:
			return nil, cerrors.ResourceExhausted(commonoutline.ServiceNameCallManager, "DIALROUTE_STATS_BUSY", "Too many dialroute stats queries are running.")
		}
	}

	qctx, cancel := context.WithTimeout(ctx, dialrouteStatsQueryTimeout)
	defer cancel()

	began := time.Now()
	res, err := h.db.CallDialrouteStats(qctx, ids, start, end)
	log.Infof("Ran the dialroute stats query. elapsed_ms: %d, ok: %t", time.Since(began).Milliseconds(), err == nil)
	if err != nil {
		log.Errorf("Could not get the dialroute stats. err: %v", err)
		return nil, err
	}

	return res, nil
}
