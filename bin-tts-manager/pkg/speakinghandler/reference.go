package speakinghandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
)

// referenceState is the state of the call or confbridge a session is attached to.
type referenceState struct {
	found bool
	ended bool       // no new use can start
	tmEnd *time.Time // when it ended. nil while it has not ended, also for a confbridge that is terminating
}

// referenceGet reads the state of the reference of a session.
func (h *speakingHandler) referenceGet(ctx context.Context, referenceType streaming.ReferenceType, referenceID uuid.UUID) (referenceState, error) {
	switch referenceType {
	case streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin:
		c, err := h.requestHandler.CallV1CallGet(ctx, referenceID)
		if isNotFound(err) {
			return referenceState{ended: true}, nil
		}
		if err != nil {
			return referenceState{}, fmt.Errorf("could not get the call. call_id: %s, err: %w", referenceID, err)
		}
		return referenceState{found: true, ended: c.TMHangup != nil, tmEnd: c.TMHangup}, nil

	case streaming.ReferenceTypeConfbridge:
		cb, err := h.requestHandler.CallV1ConfbridgeGet(ctx, referenceID)
		if isNotFound(err) {
			return referenceState{ended: true}, nil
		}
		if err != nil {
			return referenceState{}, fmt.Errorf("could not get the confbridge. confbridge_id: %s, err: %w", referenceID, err)
		}
		ended := cb.Status == cmconfbridge.StatusTerminating || cb.Status == cmconfbridge.StatusTerminated || cb.TMDelete != nil
		return referenceState{found: true, ended: ended, tmEnd: confbridgeEnd(cb)}, nil

	default:
		return referenceState{found: true}, nil
	}
}

// sessionEnd returns the time the use of the session ended because of its reference, or nil when
// the reference has not ended. A reference that does not exist gives the create time: no use.
func (h *speakingHandler) sessionEnd(ctx context.Context, spk *speaking.Speaking) (*time.Time, error) {
	state, err := h.referenceGet(ctx, spk.ReferenceType, spk.ReferenceID)
	if err != nil {
		return nil, err
	}
	if !state.found {
		return spk.TMCreate, nil
	}

	return state.tmEnd, nil
}

// confbridgeEnd returns the time the confbridge ended: the termination (the last update of a
// terminated confbridge) or the deletion, whichever is earlier. nil when neither happened.
func confbridgeEnd(cb *cmconfbridge.Confbridge) *time.Time {
	var res *time.Time
	if cb.Status == cmconfbridge.StatusTerminated {
		res = cb.TMUpdate
	}

	return earlier(res, cb.TMDelete)
}

// earlier returns the earlier of two times. A nil time is no time.
func earlier(a, b *time.Time) *time.Time {
	if a == nil {
		return b
	}
	if b == nil || a.Before(*b) {
		return a
	}

	return b
}

func isNotFound(err error) bool {
	if stderrors.Is(err, requesthandler.ErrNotFound) {
		return true
	}

	var ve *cerrors.VoipbinError
	return stderrors.As(err, &ve) && ve.Status == cerrors.StatusNotFound
}
