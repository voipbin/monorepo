package transcribehandler

import (
	"context"
	stderrors "errors"
	"fmt"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-transcribe-manager/models/transcribe"
	"monorepo/bin-transcribe-manager/models/transcript"
	"monorepo/bin-transcribe-manager/pkg/dbhandler"
)

// Get returns transcribe
func (h *transcribeHandler) Get(ctx context.Context, id uuid.UUID) (*transcribe.Transcribe, error) {
	res, err := h.db.TranscribeGet(ctx, id)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameTranscribeManager,
				"TRANSCRIBE_NOT_FOUND",
				"The transcribe was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrapf(err, "could not get transcribe info. transcribe_id: %s", id)
	}

	return res, nil
}

// GetByReferenceIDAndLanguage returns transcribe of the given referenceID and language
func (h *transcribeHandler) GetByReferenceIDAndLanguage(ctx context.Context, referenceID uuid.UUID, language string) (*transcribe.Transcribe, error) {
	res, err := h.db.TranscribeGetByReferenceIDAndLanguage(ctx, referenceID, language)
	if err != nil {
		if stderrors.Is(err, dbhandler.ErrNotFound) {
			return nil, cerrors.NotFound(
				commonoutline.ServiceNameTranscribeManager,
				"TRANSCRIBE_NOT_FOUND",
				"The transcribe was not found.",
			).Wrap(err)
		}
		return nil, errors.Wrapf(err, "could not get transcribe info. reference_id: %s, language: %s", referenceID, language)
	}

	return res, nil
}

// List returns list of transcribes.
func (h *transcribeHandler) List(ctx context.Context, size uint64, token string, filters map[transcribe.Field]any) ([]*transcribe.Transcribe, error) {
	res, err := h.db.TranscribeList(ctx, size, token, filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get transcribes. filters: %v", filters)
	}

	return res, nil
}

// Create creates a new transcribe
func (h *transcribeHandler) Create(
	ctx context.Context,
	id uuid.UUID,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceType transcribe.ReferenceType,
	referenceID uuid.UUID,
	language string,
	direction transcribe.Direction,
	provider transcribe.Provider,
	streamingIDs []uuid.UUID,
) (*transcribe.Transcribe, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "Create",
		"id":             id,
		"customer_id":    customerID,
		"activeflow_id":  activeflowID,
		"on_end_flow_id": onEndFlowID,
		"reference_type": referenceType,
		"reference_id":   referenceID,
		"language":       language,
		"direction":      direction,
		"provider":       provider,
	})

	tmp := &transcribe.Transcribe{
		Identity: commonidentity.Identity{
			ID:         id,
			CustomerID: customerID,
		},

		ActiveflowID: activeflowID,
		OnEndFlowID:  onEndFlowID,

		ReferenceType: referenceType,
		ReferenceID:   referenceID,

		Status:    transcribe.StatusProgressing,
		HostID:    h.hostID,
		Language:  language,
		Direction: direction,
		Provider:  provider,

		StreamingIDs: streamingIDs,
	}

	if err := h.db.TranscribeCreate(ctx, tmp); err != nil {
		return nil, errors.Wrapf(err, "could not create transcribe. transcribe_id: %s, reference_id: %s", tmp.ID, tmp.ReferenceID)
	}
	log.WithField("transcribe", tmp).Debugf("Created a new transcribe. transcribe_id: %s, reference_id: %s", tmp.ID, tmp.ReferenceID)

	res, err := h.db.TranscribeGet(ctx, tmp.ID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get created transcribe. transcribe_id: %s", tmp.ID)
	}

	if errSet := h.variableSet(ctx, activeflowID, res); errSet != nil {
		// we could not set the variable, but we just ignore the error and continue anyway
		log.Errorf("Could not set the variable. err: %v", errSet)
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, transcribe.EventTypeTranscribeCreated, res)

	return res, nil
}

// Delete deletes the transcribe
func (h *transcribeHandler) Delete(ctx context.Context, id uuid.UUID) (*transcribe.Transcribe, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "Delete",
		"transcribe_id": id,
	})

	// get transcribe
	tr, err := h.Get(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get transcribe info. transcribe_id: %s", id)
	}

	if tr.TMDelete != nil {
		// already deleted
		return tr, nil
	}

	// a transcription of a recording that is still running may save transcripts while we delete
	recordingRunning := tr.ReferenceType == transcribe.ReferenceTypeRecording && tr.Status == transcribe.StatusProgressing

	// a recording transcription has no streaming to stop
	if tr.Status == transcribe.StatusProgressing && tr.ReferenceType != transcribe.ReferenceTypeRecording {
		// transcribe is ongoing. try to stop it first, but do not let a stop
		// failure block the delete: Stop() deliberately refuses to mark a
		// transcribe done when a streaming session could not genuinely be
		// stopped(see pkg/transcribehandler/stop.go's zombie-session
		// invariant), and if we returned here on that error, this transcribe
		// could never be deleted at all - which would turn every genuine stop
		// failure into a permanently undeletable record (e.g. a new source of
		// orphaned data in the customer-deletion cascade). Deletion integrity
		// takes priority over this one field's consistency, so log loudly and
		// proceed with delete regardless. This exception is intentionally
		// scoped to the delete path; HealthCheck and the explicit stop RPC
		// must still surface Stop failures normally.
		tmp, err := h.Stop(ctx, tr.ID)
		if err != nil {
			log.Errorf("Could not stop the transcribe before delete; streaming may still be active on Asterisk and external media was not confirmed stopped. Proceeding with delete anyway so the deletion cascade is not blocked, but this may leave a live streaming session with no VoIPbin record to stop it. transcribe_id: %s, err: %v", tr.ID, err)
		} else {
			log.WithField("transcribe", tmp).Debugf("Stopped transcribe. transcribe_id: %s", tr.ID)
		}
	}

	// delete transcripts
	if errDelete := h.deleteTranscripts(ctx, tr.ID); errDelete != nil {
		return nil, errors.Wrapf(errDelete, "could not delete transcripts. transcribe_id: %s", tr.ID)
	}

	// delete
	res, err := h.dbDelete(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not delete transcribe. transcribe_id: %s", id)
	}

	if recordingRunning {
		// delete what was saved between the first deletion and the deletion of the transcribe.
		// transcripts saved after this are deleted by the transcription, which cannot close a
		// deleted transcribe.
		if errDelete := h.deleteTranscripts(ctx, tr.ID); errDelete != nil {
			log.Errorf("Could not delete the late transcripts. transcribe_id: %s, err: %v", tr.ID, errDelete)
		}
	}

	return res, nil
}

// deleteTranscriptsPageSize is the number of transcripts deleteTranscripts reads at a time.
const deleteTranscriptsPageSize = 1000

// deleteTranscripts deletes all transcripts of the give transcribe
func (h *transcribeHandler) deleteTranscripts(ctx context.Context, transcribeID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "deleteTranscripts",
		"transcribe_id": transcribeID,
	})

	// delete all transcripts
	filters := map[transcript.Field]any{
		transcript.FieldTranscribeID: transcribeID,
		transcript.FieldDeleted:      false,
	}

	for {
		ts, err := h.transcriptHandler.List(ctx, deleteTranscriptsPageSize, "", filters)
		if err != nil {
			return errors.Wrapf(err, "could not get transcripts. transcribe_id: %s", transcribeID)
		}

		deleted := 0
		for _, t := range ts {
			tmp, err := h.transcriptHandler.Delete(ctx, t.ID)
			if err != nil {
				log.Errorf("Could not delete transcript. err: %v", err)
				// we couldn't delete the transript for some reason. but we just ignore the error and continue anyway
				continue
			}
			deleted++
			log.WithField("transcript", tmp).Debugf("Deleted transcript info. transcript_id: %s", t.ID)
		}

		// stop at the last page, and when nothing of a page could be deleted (it would be read again forever)
		if len(ts) < deleteTranscriptsPageSize || deleted == 0 {
			return nil
		}
	}
}

// updateStatus changes the status of a progressing transcribe to done or failed. Only the caller
// that made the change gets changed true, and only it publishes the event (if notify).
func (h *transcribeHandler) updateStatus(ctx context.Context, id uuid.UUID, status transcribe.Status, notify bool) (*transcribe.Transcribe, bool, error) {
	if !transcribe.IsUpdatableStatus(transcribe.StatusProgressing, status) {
		return nil, false, fmt.Errorf("invalid transcribe status change. transcribe_id: %s, status: %s", id, status)
	}

	changed, err := h.db.TranscribeUpdateStatusIfProgressing(ctx, id, status)
	if err != nil {
		return nil, false, errors.Wrapf(err, "could not update the transcribe status. transcribe_id: %s, status: %s", id, status)
	}

	// get updated item
	res, err := h.db.TranscribeGet(ctx, id)
	if err != nil {
		return nil, changed, errors.Wrapf(err, "could not get updated transcribe. transcribe_id: %s", id)
	}

	if !changed || !notify {
		return res, changed, nil
	}

	eventType := transcribe.EventTypeTranscribeDone
	if status == transcribe.StatusFailed {
		eventType = transcribe.EventTypeTranscribeFailed
	}
	h.notifyHandler.PublishWebhookEvent(ctx, res.CustomerID, eventType, res)

	return res, changed, nil
}
