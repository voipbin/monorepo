package summaryhandler

import (
	"context"
	"fmt"
	"monorepo/bin-ai-manager/models/summary"
	cmcall "monorepo/bin-call-manager/models/call"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cmcustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const (
	// defaultOutputLanguage is the fallback summary output language when the
	// caller does not specify one.
	defaultOutputLanguage = "en-US"

	// defaultSTTFallbackLanguage is the STT language used only when no existing
	// transcribe can be reused for a recording. It is intentionally independent
	// of the output language (reusing the output language for STT would regress
	// empty-transcript behaviour). See §4.2 of the design doc.
	defaultSTTFallbackLanguage = "en-US"
)

// normalizeOutputLanguage returns the confirmed summary output language,
// defaulting to en-US when the caller passes an empty value.
func normalizeOutputLanguage(language string) string {
	if language == "" {
		return defaultOutputLanguage
	}
	return language
}

func (h *summaryHandler) Start(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceType summary.ReferenceType,
	referenceID uuid.UUID,
	language string,
) (*summary.Summary, error) {

	// normalize the output language before the dedup lookup so that an empty
	// language and its normalized default (en-US) do not diverge into two
	// separate summaries. All downstream points (dedup, startReferenceType*,
	// Create) use this confirmed value.
	language = normalizeOutputLanguage(language)

	tmp, err := h.GetByCustomerIDAndReferenceIDAndLanguage(ctx, customerID, referenceID, language)
	if err == nil {
		// already exists
		return tmp, nil
	}

	promSummaryStartTotal.WithLabelValues(string(referenceType)).Inc()

	switch referenceType {
	case summary.ReferenceTypeTranscribe:
		return h.startReferenceTypeTranscribe(ctx, customerID, activeflowID, onEndFlowID, referenceID, language)

	case summary.ReferenceTypeRecording:
		return h.startReferenceTypeRecording(ctx, customerID, activeflowID, onEndFlowID, referenceID, language)

	case summary.ReferenceTypeCall:
		return h.startReferenceTypeCall(ctx, customerID, activeflowID, onEndFlowID, referenceID, language)

	case summary.ReferenceTypeConference:
		return h.startReferenceTypeConference(ctx, customerID, activeflowID, onEndFlowID, referenceID, language)

	default:
		return nil, errors.Errorf("unsupported reference type: %s", referenceType)
	}
}

func (h *summaryHandler) startReferenceTypeCall(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceID uuid.UUID,
	language string,
) (*summary.Summary, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeCall",
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})

	// get call info
	c, err := h.reqHandler.CallV1CallGet(ctx, referenceID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the call data")
	}

	if c.Status == cmcall.StatusHangup {
		return nil, fmt.Errorf("the call has already been hung up")
	}

	if activeflowID == uuid.Nil {
		log.Debugf("ActiveflowID is nil. Set the activeflowID as the call's activeflowID.")
		activeflowID = c.ActiveflowID
	}

	// transcribe start
	// note: here, we set the customer id as the ai manager id
	// thie is required becasue if we use the customer id, the created transcribe will be shown to the
	// customer's transcribe list.
	tr, err := h.reqHandler.TranscribeV1TranscribeStart(
		ctx,
		uuid.Nil,
		cmcustomer.IDAIManager,
		activeflowID,
		uuid.Nil,
		tmtranscribe.ReferenceTypeCall,
		referenceID,
		language,
		tmtranscribe.DirectionBoth,
		tmtranscribe.ProviderEmpty,
		5000,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not start the transcribe.")
	}
	log.WithField("transcribe", tr).Debugf("Started transcribe. transcribe_id: %s", tr.ID)

	res, err := h.Create(
		ctx,
		customerID,
		activeflowID,
		onEndFlowID,
		summary.ReferenceTypeCall,
		referenceID,
		summary.StatusProgressing,
		language,
		"",
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the summary")
	}

	return res, nil
}

func (h *summaryHandler) startReferenceTypeConference(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceID uuid.UUID,
	language string,
) (*summary.Summary, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "startReferenceTypeConference",
		"activeflow_id": activeflowID,
		"reference_id":  referenceID,
	})

	// get conference info
	cf, err := h.reqHandler.ConferenceV1ConferenceGet(ctx, referenceID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the conference data")
	}

	if cf.Status != cfconference.StatusProgressing {
		return nil, fmt.Errorf("the conference is not progressing")
	}

	// transcribe start
	// note: here, we set the customer id as the ai manager id
	// thie is required becasue if we use the customer id, the created transcribe will be shown to the
	// customer's transcribe list.
	tr, err := h.reqHandler.TranscribeV1TranscribeStart(
		ctx,
		uuid.Nil,
		cmcustomer.IDAIManager,
		activeflowID,
		uuid.Nil,
		tmtranscribe.ReferenceTypeConfbridge,
		cf.ConfbridgeID,
		language,
		tmtranscribe.DirectionIn,
		tmtranscribe.ProviderEmpty,
		5000,
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not start the transcribe.")
	}
	log.WithField("transcribe", tr).Debugf("Started transcribe. transcribe_id: %s", tr.ID)

	res, err := h.Create(
		ctx,
		customerID,
		activeflowID,
		onEndFlowID,
		summary.ReferenceTypeConference,
		referenceID,
		summary.StatusProgressing,
		language,
		"",
	)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the summary")
	}

	return res, nil
}

func (h *summaryHandler) startReferenceTypeTranscribe(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceID uuid.UUID,
	language string,
) (*summary.Summary, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "startReferenceTypeTranscribe",
		"activeflow_id":  activeflowID,
		"on_end_flow_id": onEndFlowID,
		"reference_id":   referenceID,
		"language":       language,
	})

	// a transcription of a recording that is still running has no or only some of the transcripts
	if errReady := h.checkTranscribeReady(ctx, referenceID); errReady != nil {
		return nil, errReady
	}

	// get transcripts
	filters := map[tmtranscript.Field]any{
		tmtranscript.FieldDeleted:      false,
		tmtranscript.FieldTranscribeID: referenceID.String(),
	}
	ts, err := h.reqHandler.TranscribeV1TranscriptList(ctx, "", 1000, filters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the transcribe data")
	}

	content, err := h.contentGet(ctx, activeflowID, summary.ReferenceTypeTranscribe, ts, language)
	if err != nil {
		return nil, errors.Wrapf(err, "could not send the request")
	}
	log.WithField("content_len", len(content)).Debugf("Parsed summary content.")

	res, err := h.Create(ctx, customerID, activeflowID, onEndFlowID, summary.ReferenceTypeTranscribe, referenceID, summary.StatusDone, language, content)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the summary")
	}

	if errFlow := h.startOnEndFlow(ctx, res); errFlow != nil {
		// we could not start the on end flow, but we can continue the process
		log.Errorf("Could not start the on end flow. err: %v", errFlow)
	}

	return res, nil
}

func (h *summaryHandler) startReferenceTypeRecording(
	ctx context.Context,
	customerID uuid.UUID,
	activeflowID uuid.UUID,
	onEndFlowID uuid.UUID,
	referenceID uuid.UUID,
	language string,
) (*summary.Summary, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":           "startReferenceTypeRecording",
		"activeflow_id":  activeflowID,
		"on_end_flow_id": onEndFlowID,
		"reference_id":   referenceID,
		"language":       language,
	})

	log.Debugf("Getting the transcripts for the recording summary.")

	transcripts, err := h.getRecordingTranscripts(ctx, activeflowID, referenceID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the transcripts")
	}

	content, err := h.contentGet(ctx, activeflowID, summary.ReferenceTypeRecording, transcripts, language)
	if err != nil {
		return nil, errors.Wrapf(err, "could not send the request")
	}
	log.WithField("content_len", len(content)).Debugf("Parsed summary content.")

	res, err := h.Create(ctx, customerID, activeflowID, onEndFlowID, summary.ReferenceTypeRecording, referenceID, summary.StatusDone, language, content)
	if err != nil {
		return nil, errors.Wrapf(err, "could not create the summary")
	}

	if errFlow := h.startOnEndFlow(ctx, res); errFlow != nil {
		// we could not start the on end flow, but we can continue the process
		log.Errorf("Could not start the on end flow. err: %v", errFlow)
	}

	return res, nil
}

// getRecordingTranscripts returns the transcripts to summarize for a recording.
//
// It uses the customer's transcribes of the recording first, in any language. A
// transcribe whose customer_id is cmcustomer.IDAIManager is one that a previous
// summary created and is not reused. The exclusion is done in code, not by a DB
// filter: the List NotEq filter is string-kind only and silently misbehaves on
// the uuid.UUID customer_id (see bin-common-handler/databasehandler/main.go
// SCOPE WARNING).
//
//  1. The newest done transcribe that has transcripts is used.
//  2. Otherwise, if one is still progressing, it is waited for. It is an error if
//     it does not end as done, so that a summary is never made from, or
//     overwritten by, an incomplete transcription.
//  3. Otherwise a new system owned transcribe is created with the STT fallback
//     language (en-US, independent of the output language).
//
// The list is read once, without a status filter, so that a transcribe that
// changes its status between two reads cannot be missed.
func (h *summaryHandler) getRecordingTranscripts(ctx context.Context, activeflowID uuid.UUID, referenceID uuid.UUID) ([]tmtranscript.Transcript, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":         "getRecordingTranscripts",
		"reference_id": referenceID,
	})

	reuseFilters := map[tmtranscribe.Field]any{
		tmtranscribe.FieldReferenceID:   referenceID.String(),
		tmtranscribe.FieldReferenceType: tmtranscribe.ReferenceTypeRecording,
		tmtranscribe.FieldDeleted:       false,
	}
	candidates, err := h.reqHandler.TranscribeV1TranscribeList(ctx, "", 100, reuseFilters)
	if err != nil {
		return nil, errors.Wrapf(err, "could not list the existing transcribes")
	}

	// the candidates are in tm_create DESC order
	progressingID := uuid.Nil
	for _, cand := range candidates {
		if cand.CustomerID == cmcustomer.IDAIManager {
			continue
		}

		if cand.Status == tmtranscribe.StatusProgressing && progressingID == uuid.Nil {
			progressingID = cand.ID
		}
		if cand.Status != tmtranscribe.StatusDone {
			continue
		}

		transcripts, err := h.transcriptsGet(ctx, cand.ID)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get the transcripts for the candidate transcribe")
		}
		if len(transcripts) > 0 {
			log.Debugf("Reusing existing transcribe. transcribe_id: %s", cand.ID)
			return transcripts, nil
		}
	}

	if progressingID != uuid.Nil {
		log.Debugf("Waiting for the transcription in progress. transcribe_id: %s", progressingID)
		if errWait := h.waitTranscribeDone(ctx, progressingID); errWait != nil {
			return nil, errWait
		}

		transcripts, err := h.transcriptsGet(ctx, progressingID)
		if err != nil {
			return nil, errors.Wrapf(err, "could not get the transcripts of the transcribe")
		}
		if len(transcripts) > 0 {
			return transcripts, nil
		}
	}

	// no reusable transcribe -- create a new one with the STT fallback language.
	// note: here, we set the customer id as the ai manager id
	// thie is required becasue if we use the customer id, the created transcribe will be shown to the
	// customer's transcribe list.
	tr, err := h.reqHandler.TranscribeV1TranscribeStart(
		ctx,
		uuid.Nil,
		cmcustomer.IDAIManager,
		activeflowID,
		uuid.Nil,
		tmtranscribe.ReferenceTypeRecording,
		referenceID,
		defaultSTTFallbackLanguage,
		tmtranscribe.DirectionBoth,
		tmtranscribe.ProviderEmpty,
		300000,
	)
	if err != nil {
		return nil, errTranscriptionNotCompleted("Could not transcribe the recording.").Wrap(err)
	}
	// an older transcribe-manager can return a transcribe that is still progressing
	if tr.Status != tmtranscribe.StatusDone {
		return nil, errTranscriptionNotCompleted("The transcription of the recording is not completed.")
	}
	log.WithField("transcribe", tr).Debugf("Finished transcribe. transcribe_id: %s", tr.ID)

	transcripts, err := h.transcriptsGet(ctx, tr.ID)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the transcribe data")
	}

	return transcripts, nil
}

// transcriptsGet returns the transcripts of the transcribe.
func (h *summaryHandler) transcriptsGet(ctx context.Context, transcribeID uuid.UUID) ([]tmtranscript.Transcript, error) {
	filters := map[tmtranscript.Field]any{
		tmtranscript.FieldDeleted:      false,
		tmtranscript.FieldTranscribeID: transcribeID.String(),
	}

	return h.reqHandler.TranscribeV1TranscriptList(ctx, "", 1000, filters)
}

func (h *summaryHandler) startOnEndFlow(ctx context.Context, sm *summary.Summary) error {
	log := logrus.WithFields(logrus.Fields{
		"func":       "startOnEndFlow",
		"summary_id": sm.ID,
	})

	if sm.OnEndFlowID == uuid.Nil {
		// has no on end flow. nothing to do
		return nil
	}

	af, err := h.reqHandler.FlowV1ActiveflowCreate(
		ctx,
		uuid.Nil,
		sm.CustomerID,
		sm.OnEndFlowID,
		fmactiveflow.ReferenceTypeAI,
		sm.ID,
		sm.ActiveflowID,
		nil,
		"",
		fmactiveflow.WebhookMethodNone,
	)
	if err != nil {
		return errors.Wrapf(err, "could not create the activeflow")
	}
	log.WithField("activeflow_id", af.ID).Debugf("Created the activeflow")

	if errSet := h.variableSet(ctx, af.ID, sm); errSet != nil {
		// we could not set the variable, but we can continue the process
		log.Errorf("could not set the variable. activeflow_id: %s", af.ID)
	}

	if errExecute := h.reqHandler.FlowV1ActiveflowExecute(ctx, af.ID); errExecute != nil {
		return errors.Wrapf(errExecute, "could not execute the activeflow")
	}
	log.Debugf("Executed the activeflow")

	return nil
}
