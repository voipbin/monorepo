package outdialtargethandler

import (
	"context"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-outdial-manager/models/outdial"
)

// Counting shares the request workers and the database with the dialing requests, so it is bounded.
const (
	countConcurrency  = 4                // count statements running at the same time in one process
	countWaitTimeout  = 2 * time.Second  // how long a request waits for its count
	countQueryTimeout = 30 * time.Second // frees the place of a statement whose connection hangs
)

// CountByOutdialIDs returns the number of targets by status of every given outdial.
// It fails with an unavailable error when too many counts are running or the count takes too long.
func (h *outdialTargetHandler) CountByOutdialIDs(ctx context.Context, outdialIDs []uuid.UUID) (map[uuid.UUID]*outdial.TargetCounts, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "CountByOutdialIDs",
		"outdial_ids": len(outdialIDs),
	})

	select {
	case h.countSlots <- struct{}{}:
	default:
		log.Warn("Could not count the targets. Too many counts are running.")
		return nil, cerrors.Unavailable(
			commonoutline.ServiceNameOutdialManager,
			"OUTDIAL_TARGET_COUNT_BUSY",
			"Too many target counts are running.",
		)
	}

	type result struct {
		counts map[uuid.UUID]*outdial.TargetCounts
		err    error
	}
	chResult := make(chan result, 1)

	// the statement keeps its place until it has returned, even when nobody waits for it anymore
	go func() {
		defer func() { <-h.countSlots }()

		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), h.countQueryTimeout)
		defer cancel()

		counts, err := h.db.OutdialTargetCountByOutdialIDs(cctx, outdialIDs)
		if err != nil {
			// logged here: the request may have stopped waiting
			log.Errorf("Could not count the targets. err: %v", err)
		}
		chResult <- result{counts: counts, err: err}
	}()

	timer := time.NewTimer(h.countWaitTimeout)
	defer timer.Stop()

	select {
	case res := <-chResult:
		return res.counts, res.err

	case <-timer.C:
		log.Warn("Could not count the targets in time.")
		return nil, cerrors.Unavailable(
			commonoutline.ServiceNameOutdialManager,
			"OUTDIAL_TARGET_COUNT_TIMEOUT",
			"The target count took too long.",
		)
	}
}
