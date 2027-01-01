package summaryhandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
)

// How long a summary waits for a recording transcription in progress. The limit leaves the
// rest of the 50 second limit of the summary request for the summary itself. They are
// variables so that the tests can shorten them.
var (
	transcribeWaitTimeout  = 30 * time.Second
	transcribeWaitInterval = time.Second
)

// checkTranscribeReady checks that the transcribe to summarize is not an unfinished
// transcription of a recording. It waits for one that is progressing. The transcribe of a call
// or a confbridge is not checked: it is summarized as it is.
func (h *summaryHandler) checkTranscribeReady(ctx context.Context, transcribeID uuid.UUID) error {
	tr, err := h.reqHandler.TranscribeV1TranscribeGet(ctx, transcribeID)
	if err != nil {
		return errors.Wrapf(err, "could not get the transcribe")
	}

	if tr.ReferenceType != tmtranscribe.ReferenceTypeRecording {
		return nil
	}

	return h.waitTranscribeDone(ctx, transcribeID)
}

// waitTranscribeDone waits until the transcribe is no longer progressing. It returns an error
// unless the transcribe ends as done and is not deleted.
func (h *summaryHandler) waitTranscribeDone(ctx context.Context, transcribeID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, transcribeWaitTimeout)
	defer cancel()

	ticker := time.NewTicker(transcribeWaitInterval)
	defer ticker.Stop()

	for {
		tr, err := h.reqHandler.TranscribeV1TranscribeGet(ctx, transcribeID)
		if err != nil {
			return errTranscriptionNotCompleted("Could not check the transcription of the recording.").Wrap(err)
		}

		switch {
		case tr.TMDelete != nil || tr.Status == tmtranscribe.StatusFailed:
			return errTranscriptionNotCompleted("The transcription of the recording failed or was deleted.")
		case tr.Status == tmtranscribe.StatusDone:
			return nil
		}

		select {
		case <-ctx.Done():
			return errTranscriptionNotCompleted("The transcription of the recording is still in progress.")
		case <-ticker.C:
		}
	}
}

// errTranscriptionNotCompleted is the error of a summary whose transcription is not done.
func errTranscriptionNotCompleted(message string) *cerrors.VoipbinError {
	return cerrors.FailedPrecondition(commonoutline.ServiceNameAIManager, "TRANSCRIPTION_NOT_COMPLETED", message)
}
