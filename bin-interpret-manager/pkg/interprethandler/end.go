package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
)

// cleanupTimeout bounds one detached cleanup run.
const cleanupTimeout = 5 * time.Minute

// isNotFound returns true for a not found answer of another service.
func isNotFound(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, requesthandler.ErrNotFound) {
		return true
	}

	var ve *cerrors.VoipbinError
	if errors.As(err, &ve) && ve.Status == cerrors.StatusNotFound {
		return true
	}

	return false
}

// endAndCleanup moves an active session to ending and cleans it up. It returns true when this call
// owned the end. With wait the cleanup runs before the return, otherwise in its own goroutine.
func (h *interpretHandler) endAndCleanup(ctx context.Context, id uuid.UUID, reason interpret.EndReason, message string, wait bool) (bool, error) {
	fields := map[interpret.Field]any{}
	if message != "" {
		fields[interpret.FieldErrorMessage] = message
	}

	won, err := h.db.InterpretStatusCAS(ctx, id,
		[]interpret.Status{interpret.StatusInitiating, interpret.StatusStarting, interpret.StatusProgressing},
		interpret.StatusEnding, reason, fields)
	if err != nil {
		return false, fmt.Errorf("could not move the interpret to ending: %w", err)
	}
	if !won {
		return false, nil
	}

	if wait {
		if errCleanup := h.cleanup(ctx, id); errCleanup != nil {
			logrus.WithField("interpret_id", id).Errorf("Could not clean up, the reaper retries. err: %v", errCleanup)
		}
		return true, nil
	}

	go func() { //nolint:gosec,contextcheck // the detached cleanup must outlive the request context
		bg, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()

		if errCleanup := h.cleanup(bg, id); errCleanup != nil {
			logrus.WithField("interpret_id", id).Errorf("Could not clean up, the reaper retries. err: %v", errCleanup)
		}
	}()

	return true, nil
}

// cleanup is the idempotent cleanup of a session that is ending (or was left by a lost start). It
// restores the volume, stops the media, releases the keys and finishes the session. A failure of the
// volume restore stops it before the end, so that the reaper retries it: the original audio must not
// stay attenuated.
func (h *interpretHandler) cleanup(ctx context.Context, id uuid.UUID) error {
	_, err := h.cleanupRun(ctx, id)
	return err
}

// cleanupRun is cleanup that tells whether it ran the media cleanup. It does not run for a session that is
// already finished.
func (h *interpretHandler) cleanupRun(ctx context.Context, id uuid.UUID) (bool, error) {
	row, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return false, fmt.Errorf("could not get the interpret: %w", err)
	}
	if row.Status.IsTerminal() {
		return false, nil
	}

	if errMedia := h.cleanupMedia(ctx, row); errMedia != nil {
		return false, errMedia
	}

	// 5. finish
	to := interpret.StatusEnded
	if row.EndReason == interpret.EndReasonFailure || row.EndReason == interpret.EndReasonStartFailed {
		to = interpret.StatusFailed
	}
	won, err := h.db.InterpretStatusCAS(ctx, id, []interpret.Status{interpret.StatusEnding}, to, interpret.EndReasonNone, nil)
	if err != nil {
		return false, fmt.Errorf("could not finish the interpret: %w", err)
	}
	if !won {
		return true, nil
	}

	res, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return true, err
	}
	if row.TMStart != nil {
		promSessionActive.Dec()
	}
	promSessionTotal.WithLabelValues(string(to)).Inc()
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, interpret.EventTypeInterpretEnded, res)

	return true, nil
}

// cleanupMedia undoes everything a start may have done to the calls and the media services: for every flow it
// restores the original voice, stops the speech recognition and synthesis, and it releases the keys. It is idempotent
// and does not look at the status, so a start that lost a race with the end can run it for what it created
// after the end read the row.
func (h *interpretHandler) cleanupMedia(ctx context.Context, row *interpret.Interpret) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "cleanupMedia",
		"interpret_id": row.ID,
	})

	flows := flowsOf(row)

	// 1. restore the original voice of the own call only (a peer row that was never bound has none). Every flow is
	// tried, a failure of one must not keep the other from being restored, and the first failure is returned before
	// anything is stopped so that the reaper retries it.
	if row.CallID != uuid.Nil {
		var firstErr error
		for _, f := range flows {
			if errVolume := h.setVolume(ctx, row, f, 0); errVolume != nil && !isNotFound(errVolume) {
				log.Errorf("Could not restore the volume. flow: %s, err: %v", f.kind, errVolume)
				if firstErr == nil {
					firstErr = fmt.Errorf("could not restore the volume of the %s flow of the call: %w", f.kind, errVolume)
				}
			}
		}
		if firstErr != nil {
			return firstErr
		}
	}

	for _, f := range flows {
		// 2. stop the speech recognition. A failure here leaves an orphan that the sweep removes.
		for _, tid := range []uuid.UUID{f.transcribeID, f.prevTranscribeID} {
			h.stopTranscribe(ctx, tid, f.kind)
		}

		// 3. stop the speech synthesis
		if f.speakingID != uuid.Nil {
			if f.speakingPodID != "" {
				if _, errStop := h.reqHandler.TTSV1SpeakingStop(ctx, f.speakingPodID, f.speakingID); errStop != nil && !isNotFound(errStop) {
					log.Debugf("Could not stop the speaking. err: %v", errStop)
				}
			}
			if _, errDelete := h.reqHandler.TTSV1SpeakingDelete(ctx, f.speakingID); errDelete != nil && !isNotFound(errDelete) {
				log.Debugf("Could not delete the speaking. err: %v", errDelete)
			}
		}
	}

	// 4. release the keys
	h.release(ctx, row)

	return nil
}

// cleanupLate runs the media cleanup of a start that lost the race with the end. The row is read again,
// because the ids that the start saved after the end read it are only there.
func (h *interpretHandler) cleanupLate(_ context.Context, id uuid.UUID) {
	// the row is finished, so no reaper looks at it again: a failure is retried here. The request that
	// started the session may be gone, so the retries run in their own context.
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout) //nolint:contextcheck // must outlive the request
	defer cancel()

	for attempt := 0; attempt < lateCleanupAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-time.After(lateCleanupBackoff):
			case <-ctx.Done():
				return
			}
		}

		row, err := h.db.InterpretGet(ctx, id) //nolint:contextcheck // the late cleanup has its own context
		if err != nil {
			logrus.WithField("interpret_id", id).Errorf("Could not get the interpret for the late cleanup. err: %v", err)
			continue
		}

		errMedia := h.cleanupMedia(ctx, row) //nolint:contextcheck // the late cleanup has its own context
		if errMedia == nil {
			return
		}
		logrus.WithField("interpret_id", id).Errorf("Could not clean up late. attempt: %d, err: %v", attempt+1, errMedia)
	}
}

const lateCleanupAttempts = 5

// lateCleanupBackoff is a variable so that the tests do not wait.
var lateCleanupBackoff = 3 * time.Second

// stopTranscribe stops and deletes one transcribe of the session. It never fails. The flow tells which key the
// transcribe has, an empty flow (an orphan of the sweep) removes both keys.
func (h *interpretHandler) stopTranscribe(ctx context.Context, id uuid.UUID, kind interpret.Flow) {
	if id == uuid.Nil {
		return
	}
	log := logrus.WithFields(logrus.Fields{
		"func":          "stopTranscribe",
		"transcribe_id": id,
	})

	t, err := h.reqHandler.TranscribeV1TranscribeGet(ctx, id)
	if err != nil {
		if !isNotFound(err) {
			log.Debugf("Could not get the transcribe. err: %v", err)
		}
		h.transcribeDelete(ctx, kind, id)
		return
	}

	if _, errStop := h.reqHandler.TranscribeV1TranscribeStop(ctx, t.HostID, id); errStop != nil && !isNotFound(errStop) {
		log.Debugf("Could not stop the transcribe. err: %v", errStop)
	}
	if _, errDelete := h.reqHandler.TranscribeV1TranscribeDelete(ctx, id); errDelete != nil && !isNotFound(errDelete) {
		log.Debugf("Could not delete the transcribe. err: %v", errDelete)
	}
	h.transcribeDelete(ctx, kind, id)
}
