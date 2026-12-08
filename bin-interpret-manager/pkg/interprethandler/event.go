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
	"monorepo/bin-interpret-manager/pkg/dbhandler"
)

// detachedTimeout bounds one detached promotion or cleanup that an event started.
const detachedTimeout = 5 * time.Minute

// advanceAsync promotes or binds the session in its own goroutine. The promotion makes several RPC
// calls, so it must not run on the event worker.
func (h *interpretHandler) advanceAsync(id uuid.UUID) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), detachedTimeout)
		defer cancel()

		if err := h.advance(ctx, id); err != nil {
			logrus.WithFields(logrus.Fields{
				"func":         "advanceAsync",
				"interpret_id": id,
			}).Errorf("Could not advance the interpret. err: %v", err)
		}
	}()
}

// endAsync ends the session and cleans it up in the background.
func (h *interpretHandler) endAsync(ctx context.Context, id uuid.UUID, reason interpret.EndReason, message string) error {
	_, err := h.endAndCleanup(ctx, id, reason, message, false)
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

// sessionsByConfbridge returns the session rows of the confbridge (the union of the two sets of the cache: the set
// of the out sessions and the direction set of the in and both sessions), an empty list when it has none. A member
// whose row is gone is skipped.
func (h *interpretHandler) sessionsByConfbridge(ctx context.Context, confbridgeID uuid.UUID) ([]*interpret.Interpret, error) {
	ids, err := h.cache.ConfbridgeSetMembers(ctx, confbridgeID)
	if err != nil {
		return nil, err
	}
	dirIDs, err := h.cache.ConfbridgeSetDirMembers(ctx, confbridgeID)
	if err != nil {
		return nil, err
	}

	seen := make(map[uuid.UUID]bool, len(ids)+len(dirIDs))
	merged := make([]uuid.UUID, 0, len(ids)+len(dirIDs))
	for _, id := range append(ids, dirIDs...) {
		if seen[id] {
			continue
		}
		seen[id] = true
		merged = append(merged, id)
	}

	res := make([]*interpret.Interpret, 0, len(merged))
	for _, id := range merged {
		row, errGet := h.sessionByID(ctx, id)
		if errGet != nil {
			if errors.Is(errGet, dbhandler.ErrNotFound) {
				continue
			}
			return nil, errGet
		}
		res = append(res, row)
	}

	return res, nil
}

func (h *interpretHandler) sessionByID(ctx context.Context, id uuid.UUID) (*interpret.Interpret, error) {
	res, err := h.db.InterpretGet(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}

// advanceInitiating promotes or binds every initiating session of the confbridge.
func (h *interpretHandler) advanceInitiating(ctx context.Context, confbridgeID uuid.UUID) error {
	rows, err := h.sessionsByConfbridge(ctx, confbridgeID)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Status == interpret.StatusInitiating {
			h.advanceAsync(row.ID) //nolint:contextcheck // the promotion runs detached with its own timeout
		}
	}

	return nil
}

// EventCMCallProgressing promotes or binds the initiating sessions of the confbridge that the call is joined to.
func (h *interpretHandler) EventCMCallProgressing(ctx context.Context, c *cmcall.Call) error {
	if c.ConfbridgeID == uuid.Nil {
		return nil
	}

	return h.advanceInitiating(ctx, c.ConfbridgeID)
}

// EventCMConfbridgeJoined promotes or binds the initiating sessions of the confbridge. A join is never
// an end trigger, a third call that joins only affects the promotion, which needs exactly two calls.
func (h *interpretHandler) EventCMConfbridgeJoined(ctx context.Context, e *cmconfbridge.EventConfbridgeJoined) error {
	return h.advanceInitiating(ctx, e.ID)
}

// EventCMCallHangup ends the session of the call, and the peer rows that wait to be bound to a call and
// refer to this call. The peer rows are looked up before the session of the call, because with
// interpret_speakers = peer no session has the hung up call. A session that is waiting for the answer
// ends only when its own call hangs up: the other leg may be a ringing destination that comes and goes.
func (h *interpretHandler) EventCMCallHangup(ctx context.Context, c *cmcall.Call) error {
	var firstErr error

	unbound, err := h.db.InterpretListUnboundByPeerCall(ctx, c.ID)
	if err != nil {
		firstErr = err
	}
	for _, row := range unbound {
		if errEnd := h.endAsync(ctx, row.ID, interpret.EndReasonCallHangup, ""); errEnd != nil && firstErr == nil {
			firstErr = errEnd
		}
	}

	row, err := h.sessionByCall(ctx, c.ID)
	if err != nil {
		if firstErr == nil {
			firstErr = err
		}
		return firstErr
	}
	if row == nil || !row.Status.IsActive() || row.Status == interpret.StatusEnding {
		return firstErr
	}
	if row.CallID != c.ID {
		return firstErr
	}

	if errEnd := h.endAsync(ctx, row.ID, interpret.EndReasonCallHangup, ""); errEnd != nil && firstErr == nil {
		firstErr = errEnd
	}

	return firstErr
}

// EventCMConfbridgeLeaved applies a leave to every session of the confbridge. A running session ends when its
// own call or its peer call leaves. An initiating session ignores the joins and leaves of the early media and
// the ringing legs, a leave only tries to bind a peer row again.
func (h *interpretHandler) EventCMConfbridgeLeaved(ctx context.Context, e *cmconfbridge.EventConfbridgeLeaved) error {
	rows, err := h.sessionsByConfbridge(ctx, e.ID)
	if err != nil {
		return err
	}

	var firstErr error
	for _, row := range rows {
		switch row.Status {
		case interpret.StatusInitiating:
			if row.CallID == uuid.Nil {
				h.advanceAsync(row.ID) //nolint:contextcheck // the bind runs detached with its own timeout
			}
		case interpret.StatusStarting, interpret.StatusProgressing:
			if e.LeavedCallID != row.CallID && e.LeavedCallID != row.PeerCallID {
				continue
			}
			if errEnd := h.endAsync(ctx, row.ID, h.reasonOfLeave(ctx, e.LeavedCallID), ""); errEnd != nil && firstErr == nil {
				firstErr = errEnd
			}
		}
	}

	return firstErr
}

// reasonOfLeave returns call_hangup when the call that left is hung up, structure_changed otherwise.
func (h *interpretHandler) reasonOfLeave(ctx context.Context, callID uuid.UUID) interpret.EndReason {
	c, err := h.reqHandler.CallV1CallGet(ctx, callID)
	if err == nil && c.Status == cmcall.StatusHangup {
		return interpret.EndReasonCallHangup
	}

	return interpret.EndReasonStructureChanged
}

// EventCMConfbridgeTerminated ends every active session of the confbridge in any state, the initiating
// and the unbound ones included.
func (h *interpretHandler) EventCMConfbridgeTerminated(ctx context.Context, c *cmconfbridge.Confbridge) error {
	rows, err := h.sessionsByConfbridge(ctx, c.ID)
	if err != nil {
		return err
	}

	var firstErr error
	for _, row := range rows {
		if !row.Status.IsActive() || row.Status == interpret.StatusEnding {
			continue
		}
		if errEnd := h.endAsync(ctx, row.ID, interpret.EndReasonStructureChanged, ""); errEnd != nil && firstErr == nil {
			firstErr = errEnd
		}
	}

	return firstErr
}

// sessionByTranscribe returns the session of the transcribe, its key value and the flow of the transcribe, or nil
// when the transcribe does not belong to a session. The flow is the one whose key holds the value: the out flow
// keeps the key of the previous image, the in flow has its own key.
func (h *interpretHandler) sessionByTranscribe(ctx context.Context, transcribeID uuid.UUID) (*interpret.Interpret, *cachehandler.TranscribeValue, interpret.Flow, error) {
	kind := interpret.FlowOut
	value, err := h.cache.TranscribeGet(ctx, transcribeID)
	if errors.Is(err, cachehandler.ErrNotFound) {
		kind = interpret.FlowIn
		value, err = h.cache.TranscribeInGet(ctx, transcribeID)
	}
	if err != nil {
		if errors.Is(err, cachehandler.ErrNotFound) {
			return nil, nil, "", nil
		}
		return nil, nil, "", err
	}

	row, err := h.sessionByID(ctx, value.Session)
	if err != nil {
		return nil, nil, "", err
	}

	return row, value, kind, nil
}

// EventTMSpeechStarted records the speech start time of the transcribe.
func (h *interpretHandler) EventTMSpeechStarted(ctx context.Context, s *tmstreaming.Speech) error {
	if _, value, _, err := h.sessionByTranscribe(ctx, s.TranscribeID); err != nil || value == nil {
		return err
	}

	return h.cache.SpeechStartSet(ctx, s.TranscribeID, eventTime(s))
}

// EventTMSpeechEnded records the speech end time of the transcribe.
func (h *interpretHandler) EventTMSpeechEnded(ctx context.Context, s *tmstreaming.Speech) error {
	if _, value, _, err := h.sessionByTranscribe(ctx, s.TranscribeID); err != nil || value == nil {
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
	row, value, kind, err := h.sessionByTranscribe(ctx, transcribeID)
	if err != nil || row == nil {
		return err
	}
	if row.Status != interpret.StatusProgressing || value.State != cachehandler.TranscribeStateActive {
		return nil
	}
	// a retired predecessor that is still marked active (its mark was lost) is not the stream of the flow
	if transcribeID != flowOf(row, kind).transcribeID {
		return nil
	}

	reason := interpret.EndReasonFailure
	if c, errGet := h.reqHandler.CallV1CallGet(ctx, row.CallID); errGet == nil && c.Status == cmcall.StatusHangup {
		reason = interpret.EndReasonCallHangup
	}

	return h.endAsync(ctx, row.ID, reason, "")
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
