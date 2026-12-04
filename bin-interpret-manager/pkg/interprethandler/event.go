package interprethandler

import (
	"context"
	"errors"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
)

// detachedTimeout bounds one detached promotion or cleanup that an event started.
const detachedTimeout = 5 * time.Minute

// promoteAsync promotes the session in its own goroutine. The promotion makes several RPC calls, so
// it must not run on the event worker.
func (h *interpretHandler) promoteAsync(id uuid.UUID) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), detachedTimeout)
		defer cancel()

		if _, err := h.tryPromote(ctx, id); err != nil {
			logrus.WithFields(logrus.Fields{
				"func":         "promoteAsync",
				"interpret_id": id,
			}).Errorf("Could not promote the interpret. err: %v", err)
		}
	}()
}

// endAsync ends the session and cleans it up in the background.
func (h *interpretHandler) endAsync(ctx context.Context, id uuid.UUID, reason interpret.EndReason) error {
	_, err := h.endAndCleanup(ctx, id, reason, "", false)
	return err
}

// sessionByCall returns the session row of the call, or nil when the call has none.
func (h *interpretHandler) sessionByCall(ctx context.Context, callID uuid.UUID) (*interpret.Interpret, error) {
	id, err := h.cache.CallSessionGet(ctx, callID)
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}

	return h.sessionByID(ctx, id)
}

// sessionByConfbridge returns the session row of the confbridge, or nil when it has none.
func (h *interpretHandler) sessionByConfbridge(ctx context.Context, confbridgeID uuid.UUID) (*interpret.Interpret, error) {
	id, err := h.cache.ConfbridgeSessionGet(ctx, confbridgeID)
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}

	return h.sessionByID(ctx, id)
}

func (h *interpretHandler) sessionByID(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	res, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// EventCMCallProgressing promotes the session of the confbridge that the call is joined to.
func (h *interpretHandler) EventCMCallProgressing(ctx context.Context, c *cmcall.Call) error {
	if c.ConfbridgeID == uuid.Nil {
		return nil
	}

	row, err := h.sessionByConfbridge(ctx, c.ConfbridgeID)
	if err != nil || row == nil {
		return err
	}
	if row.Status == interpret.StatusInitiating {
		h.promoteAsync(row.ID) //nolint:contextcheck // the promotion runs detached with its own timeout
	}

	return nil
}

// EventCMConfbridgeJoined promotes the session of the confbridge.
func (h *interpretHandler) EventCMConfbridgeJoined(ctx context.Context, e *cmconfbridge.EventConfbridgeJoined) error {
	row, err := h.sessionByConfbridge(ctx, e.ID)
	if err != nil || row == nil {
		return err
	}
	if row.Status == interpret.StatusInitiating {
		h.promoteAsync(row.ID) //nolint:contextcheck // the promotion runs detached with its own timeout
	}

	return nil
}

// EventCMCallHangup ends the session of the call. A session that is waiting for the answer ends only
// when the origin call hangs up: the other leg may be a ringing destination that comes and goes.
func (h *interpretHandler) EventCMCallHangup(ctx context.Context, c *cmcall.Call) error {
	row, err := h.sessionByCall(ctx, c.ID)
	if err != nil || row == nil {
		return err
	}
	if !row.Status.IsActive() || row.Status == interpret.StatusEnding {
		return nil
	}
	if row.Status == interpret.StatusInitiating && c.ID != row.OriginCallID {
		return nil
	}

	return h.endAsync(ctx, row.ID, interpret.EndReasonCallHangup)
}

// EventCMConfbridgeLeaved ends a running session when one of its calls leaves the confbridge.
func (h *interpretHandler) EventCMConfbridgeLeaved(ctx context.Context, e *cmconfbridge.EventConfbridgeLeaved) error {
	row, err := h.sessionByConfbridge(ctx, e.ID)
	if err != nil || row == nil {
		return err
	}
	if row.Status != interpret.StatusStarting && row.Status != interpret.StatusProgressing {
		// an initiating session ignores the joins and leaves of the early media and the ringing legs
		return nil
	}
	if e.LeavedCallID != row.OriginCallID && e.LeavedCallID != row.PeerCallID {
		return nil
	}

	return h.endAsync(ctx, row.ID, h.reasonOfLeave(ctx, e.LeavedCallID))
}

// reasonOfLeave returns call_hangup when the call that left is hung up, structure_changed otherwise.
func (h *interpretHandler) reasonOfLeave(ctx context.Context, callID uuid.UUID) interpret.EndReason {
	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err == nil && c.Status == cmcall.StatusHangup {
		return interpret.EndReasonCallHangup
	}

	return interpret.EndReasonStructureChanged
}

// EventCMConfbridgeTerminated ends the session of the confbridge.
func (h *interpretHandler) EventCMConfbridgeTerminated(ctx context.Context, c *cmconfbridge.Confbridge) error {
	row, err := h.sessionByConfbridge(ctx, c.ID)
	if err != nil || row == nil {
		return err
	}
	if !row.Status.IsActive() || row.Status == interpret.StatusEnding {
		return nil
	}

	return h.endAsync(ctx, row.ID, interpret.EndReasonStructureChanged)
}

// sessionByTranscribe returns the session of the transcribe and its key value, or nil when the
// transcribe does not belong to a session.
func (h *interpretHandler) sessionByTranscribe(ctx context.Context, transcribeID uuid.UUID) (*interpret.Interpret, *cachehandler.TranscribeValue, error) {
	value, err := h.cache.TranscribeGet(ctx, transcribeID)
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			return nil, nil, nil
		}
		return nil, nil, err
	}

	row, err := h.sessionByID(ctx, value.Session)
	if err != nil {
		return nil, nil, err
	}

	return row, value, nil
}

// EventTMSpeechStarted records the speech start time of the transcribe.
func (h *interpretHandler) EventTMSpeechStarted(ctx context.Context, s *tmstreaming.Speech) error {
	if _, value, err := h.sessionByTranscribe(ctx, s.TranscribeID); err != nil || value == nil {
		return err
	}

	return h.cache.SpeechStartSet(ctx, s.TranscribeID, eventTime(s))
}

// EventTMSpeechEnded records the speech end time of the transcribe.
func (h *interpretHandler) EventTMSpeechEnded(ctx context.Context, s *tmstreaming.Speech) error {
	if _, value, err := h.sessionByTranscribe(ctx, s.TranscribeID); err != nil || value == nil {
		return err
	}

	return h.cache.SpeechEndSet(ctx, s.TranscribeID, eventTime(s))
}

// eventTime returns the event time of the speech, now when it has none.
func eventTime(s *tmstreaming.Speech) time.Time {
	if s.TMEvent != nil {
		return *s.TMEvent
	}

	return time.Now()
}

// EventTMTranscribeDone treats the end of the active transcribe of a running session as a failure.
func (h *interpretHandler) EventTMTranscribeDone(ctx context.Context, t *tmtranscribe.Transcribe) error {
	return h.transcribeLost(ctx, t.ID)
}

// EventTMStreamingStopped treats the end of the active stream of a running session as a failure.
func (h *interpretHandler) EventTMStreamingStopped(ctx context.Context, s *tmstreaming.Streaming) error {
	return h.transcribeLost(ctx, s.TranscribeID)
}

// transcribeLost ends the session when its active transcribe has stopped. The call is read first
// because the transcribe service stops its transcribes itself on a hangup, and that event can be
// received before the hangup event.
func (h *interpretHandler) transcribeLost(ctx context.Context, transcribeID uuid.UUID) error {
	row, value, err := h.sessionByTranscribe(ctx, transcribeID)
	if err != nil || row == nil {
		return err
	}
	if row.Status != interpret.StatusProgressing || value.State != cachehandler.TranscribeStateActive {
		return nil
	}
	// a retired predecessor that is still marked active (its mark was lost) is not the stream of the session
	if transcribeID != row.OriginTranscribeID && transcribeID != row.PeerTranscribeID {
		return nil
	}

	reason := interpret.EndReasonFailure
	for _, callID := range []uuid.UUID{row.OriginCallID, row.PeerCallID} {
		if c, errGet := h.reqHandler.CallV1CallGet(ctx, callID); errGet == nil && c.Status == cmcall.StatusHangup {
			reason = interpret.EndReasonCallHangup
		}
	}

	return h.endAsync(ctx, row.ID, reason)
}

// EventCUCustomerDeleted ends and deletes the sessions of the customer.
func (h *interpretHandler) EventCUCustomerDeleted(ctx context.Context, c *cucustomer.Customer) error {
	log := logrus.WithFields(logrus.Fields{
		"func":        "EventCUCustomerDeleted",
		"customer_id": c.ID,
	})

	filters := map[interpret.Field]any{
		interpret.FieldCustomerID: c.ID,
		interpret.FieldDeleted:    false,
	}

	token := ""
	for {
		rows, err := h.db.InterpretList(ctx, 100, token, filters)
		if err != nil {
			return err
		}

		for _, row := range rows {
			if row.Status.IsActive() && row.Status != interpret.StatusEnding {
				// the cleanup finishes before the row is deleted, so that the events keep their order
				if _, errEnd := h.endAndCleanup(ctx, row.ID, interpret.EndReasonAPIStop, "", true); errEnd != nil {
					log.Errorf("Could not end the interpret. interpret_id: %s, err: %v", row.ID, errEnd)
				}
			}
			if _, errDelete := h.deleteRow(ctx, row.ID); errDelete != nil {
				log.Errorf("Could not delete the interpret. interpret_id: %s, err: %v", row.ID, errDelete)
			}
		}

		if len(rows) < 100 || rows[len(rows)-1].TMCreate == nil {
			return nil
		}
		token = rows[len(rows)-1].TMCreate.UTC().Format("2006-01-02T15:04:05.000000Z")
	}
}
