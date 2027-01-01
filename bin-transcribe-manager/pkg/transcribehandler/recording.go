package transcribehandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/dbhandler"
)

// recordingMaxConcurrent is the number of recording transcriptions one process runs at the same time.
const recordingMaxConcurrent = 10

// The limits of a recording transcription. recordingStaleAfter must stay larger than
// recordingSlotTimeout + recordingWorkTimeout + recordingCleanupTimeout + recordingCloseTimeout, or the sweep would fail
// a transcription that is still running. They are variables so that the tests can shorten them.
var (
	recordingSlotTimeout    = 10 * time.Minute // wait for a free slot
	recordingWorkTimeout    = 30 * time.Minute // speech recognition and saving the transcripts
	recordingCloseTimeout   = 30 * time.Second // the final status change
	recordingCleanupTimeout = 5 * time.Minute  // deleting the transcripts of a failed or deleted transcribe
	recordingStaleAfter     = 60 * time.Minute // a progressing recording transcribe older than this was interrupted
	recordingSweepInterval  = time.Minute

	recordingWaitTimeout  = 5 * time.Minute // a synchronous request that finds a transcription in progress
	recordingWaitInterval = time.Second
)

// startRecording transcribe the recoring
// returns created transcribe
//
// id is the already-resolved id to create with (either server-generated or
// caller-supplied); callerSpecifiedID indicates which, and is required
// because id alone is always non-nil by the time this is called (Start
// resolves it before dispatch) -- see the design doc's B10 correction.
//
// With async the transcription runs in the background and the progressing transcribe is returned.
// Without it the returned transcribe is done, or an error is returned.
func (h *transcribeHandler) startRecording(ctx context.Context, id uuid.UUID, callerSpecifiedID bool, customerID uuid.UUID, activeflowID uuid.UUID, onEndFlowID uuid.UUID, recordingID uuid.UUID, language string, provider transcribe.Provider, async bool) (*transcribe.Transcribe, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "startRecording",
		"recording_id": recordingID,
	})

	// check if the customer already has a progressing or done transcribe of the recording
	tmp, err := h.db.TranscribeGetByCustomerIDAndReferenceIDAndLanguage(ctx, customerID, recordingID, language)
	if err == nil {
		if callerSpecifiedID {
			// Start's pre-check guarantees a caller-specified id isn't already
			// in use, so a row found here by reference+language is guaranteed
			// to have a different id -- this is always a conflict, never a
			// match on the id itself.
			return nil, cerrors.FailedPrecondition(
				commonoutline.ServiceNameTranscribeManager,
				"TRANSCRIBE_ALREADY_EXISTS_DIFFERENT_ID",
				"A transcribe for this recording/language already exists with a different id.",
			)
		}

		// we have a transcribe already
		log.Debugf("Found existing transcribe. transcribe_id: %s", tmp.ID)
		if async {
			return tmp, nil
		}
		return h.waitRecording(ctx, tmp)
	}
	if !stderrors.Is(err, dbhandler.ErrNotFound) {
		return nil, errors.Wrapf(err, "could not look up the existing transcribe")
	}

	// create transcribing
	tr, err := h.Create(
		ctx,
		id,
		customerID,
		activeflowID,
		onEndFlowID,
		transcribe.ReferenceTypeRecording,
		recordingID,
		language,
		transcribe.DirectionBoth,
		provider,
		[]uuid.UUID{},
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the transcribe.")
	}
	log.WithField("transcribe", tr).Debugf("Created transcribe. transcribe_id: %s", tr.ID)

	if !async {
		return h.runRecording(ctx, tr)
	}

	// the transcription outlives the request
	go func(ctx context.Context, tr transcribe.Transcribe) {
		if _, errRun := h.runRecording(ctx, &tr); errRun != nil {
			log.Errorf("Could not transcribe the recording. transcribe_id: %s, err: %v", tr.ID, errRun)
		}
	}(context.WithoutCancel(ctx), *tr)

	return tr, nil
}

// runRecording transcribes the recording of the given progressing transcribe and closes it:
// done on success, failed on an error, a timeout or a panic. A transcribe that was deleted or
// closed meanwhile is left as it is, without its transcripts.
func (h *transcribeHandler) runRecording(ctx context.Context, tr *transcribe.Transcribe) (*transcribe.Transcribe, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "runRecording",
		"transcribe_id": tr.ID,
	})

	timer := time.NewTimer(recordingSlotTimeout)
	defer timer.Stop()
	select {
	case h.recordingSlots <- struct{}{}:
		defer func() { <-h.recordingSlots }()
	case <-timer.C:
		h.abortRecording(ctx, tr)
		return nil, fmt.Errorf("could not get a free slot for the transcription. transcribe_id: %s", tr.ID)
	case <-ctx.Done():
		h.abortRecording(ctx, tr)
		return nil, errors.Wrapf(ctx.Err(), "could not get a free slot for the transcription")
	}

	// do not pay for the speech recognition of a transcribe that was deleted or closed while waiting.
	// if the read fails, the transcription goes on: the final status change checks the state again.
	if cur, err := h.db.TranscribeGetWithoutCache(ctx, tr.ID); err == nil && (cur.TMDelete != nil || cur.Status != transcribe.StatusProgressing) {
		return nil, errRecordingNotCompleted("The transcribe was deleted or closed before the transcription.")
	}

	workCtx, cancel := context.WithTimeout(ctx, recordingWorkTimeout)
	defer cancel()

	transcripts, err := h.transcribeRecording(workCtx, tr)
	if err == nil {
		// transcripts that could not be saved in time must not end as done
		err = workCtx.Err()
	}
	if err != nil {
		h.abortRecording(ctx, tr)
		return nil, errors.Wrapf(err, "could not transcribe the recording.")
	}
	log.Debugf("Transcripted the recording. transcribe_id: %s, len: %d", tr.ID, len(transcripts))

	closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), recordingCloseTimeout)
	defer closeCancel()

	res, changed, err := h.updateStatus(closeCtx, tr.ID, transcribe.StatusDone, true)
	if err != nil {
		// if the status was not changed, the sweep closes the transcribe later
		return nil, errors.Wrapf(err, "could not update the status.")
	}
	if !changed {
		h.cleanupTranscripts(ctx, tr.ID)
		return nil, errRecordingNotCompleted("The transcribe was deleted or closed during the transcription.")
	}

	return res, nil
}

// transcribeRecording runs the speech recognition and saves the transcripts. A panic is an error.
func (h *transcribeHandler) transcribeRecording(ctx context.Context, tr *transcribe.Transcribe) (res []*transcript.Transcript, err error) {
	defer func() {
		if r := recover(); r != nil {
			logrus.WithFields(logrus.Fields{
				"func":          "transcribeRecording",
				"transcribe_id": tr.ID,
			}).Errorf("Recovered from a panic while transcribing the recording. panic: %v, stack: %s", r, debug.Stack())
			res, err = nil, fmt.Errorf("panic while transcribing the recording: %v", r)
		}
	}()

	return h.transcriptHandler.Recording(ctx, tr.CustomerID, tr.ID, tr.ReferenceID, tr.Language)
}

// abortRecording fails the transcribe of a transcription that this process runs. The transcripts
// are deleted first: if the process stops in between, the transcribe stays progressing and the
// sweep handles it again.
// The given context may be over already: only its values are used.
func (h *transcribeHandler) abortRecording(ctx context.Context, tr *transcribe.Transcribe) {
	h.cleanupTranscripts(ctx, tr.ID)

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordingCloseTimeout)
	defer cancel()

	if _, _, err := h.updateStatus(ctx, tr.ID, transcribe.StatusFailed, true); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":          "abortRecording",
			"transcribe_id": tr.ID,
		}).Errorf("Could not mark the transcribe failed. err: %v", err)
	}
}

// cleanupTranscripts deletes the transcripts of a transcribe that did not complete.
func (h *transcribeHandler) cleanupTranscripts(ctx context.Context, transcribeID uuid.UUID) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordingCleanupTimeout)
	defer cancel()

	if err := h.deleteTranscripts(ctx, transcribeID); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":          "cleanupTranscripts",
			"transcribe_id": transcribeID,
		}).Errorf("Could not delete the transcripts. err: %v", err)
	}
}

// waitRecording waits until the transcription of the given transcribe is over. It returns the
// transcribe only if it is done.
func (h *transcribeHandler) waitRecording(ctx context.Context, tr *transcribe.Transcribe) (*transcribe.Transcribe, error) {
	ctx, cancel := context.WithTimeout(ctx, recordingWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(recordingWaitInterval)
	defer ticker.Stop()

	for {
		switch {
		case tr.TMDelete != nil:
			return nil, errRecordingNotCompleted("The transcribe was deleted.")
		case tr.Status == transcribe.StatusDone:
			return tr, nil
		case tr.Status == transcribe.StatusFailed:
			return nil, errRecordingNotCompleted("The transcription failed.")
		}

		select {
		case <-ctx.Done():
			return nil, errRecordingNotCompleted("The transcription is still in progress.")
		case <-ticker.C:
		}

		tmp, err := h.db.TranscribeGetWithoutCache(ctx, tr.ID)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get the transcribe. transcribe_id: %s", tr.ID)
		}
		tr = tmp
	}
}

// errRecordingNotCompleted is the error of a synchronous request whose transcription did not end as done.
func errRecordingNotCompleted(message string) error {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameTranscribeManager, "TRANSCRIBE_NOT_COMPLETED", message)
}

// RunRecordingSweep fails the recording transcribes whose transcription was interrupted, for
// example by a restart. It runs until the context is done. Every replica may run it: the status
// change is conditional, so each transcribe is closed once.
func (h *transcribeHandler) RunRecordingSweep(ctx context.Context) {
	ticker := time.NewTicker(recordingSweepInterval)
	defer ticker.Stop()

	for {
		h.sweepRecordings(ctx)

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// sweepRecordings fails the progressing recording transcribes older than recordingStaleAfter.
func (h *transcribeHandler) sweepRecordings(ctx context.Context) {
	log := logrus.WithField("func", "sweepRecordings")

	filters := map[transcribe.Field]any{
		transcribe.FieldReferenceType: transcribe.ReferenceTypeRecording,
		transcribe.FieldStatus:        transcribe.StatusProgressing,
		transcribe.FieldDeleted:       false,
	}
	trs, err := h.db.TranscribeList(ctx, 100, h.utilHandler.TimeGetCurTimeAdd(-recordingStaleAfter), filters)
	if err != nil {
		log.Errorf("Could not get the stale transcribes. err: %v", err)
		return
	}

	for _, tr := range trs {
		// A transcribe without tm_update was left by an earlier version. It gets no event, and its
		// transcripts are kept: they may be complete if only saving the done status failed.
		current := tr.TMUpdate != nil

		_, changed, errUpdate := h.updateStatus(ctx, tr.ID, transcribe.StatusFailed, current)
		if errUpdate != nil {
			log.Errorf("Could not mark the transcribe failed. transcribe_id: %s, err: %v", tr.ID, errUpdate)
		}
		if !changed {
			continue
		}
		log.Warnf("Marked an interrupted recording transcription failed. transcribe_id: %s", tr.ID)

		if current {
			h.cleanupTranscripts(ctx, tr.ID)
		}
	}
}
