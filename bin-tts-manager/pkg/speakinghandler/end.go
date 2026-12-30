package speakinghandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"time"

	"monorepo/bin-tts-manager/models/speaking"
	"monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// statusesNotStopped are the statuses a session can be ended from.
var statusesNotStopped = []speaking.Status{speaking.StatusInitiating, speaking.StatusActive}

// EndByReference ends the sessions of a call or confbridge that has ended at tmEnd. Every session
// is tried; the errors are returned so that the event is retried.
func (h *speakingHandler) EndByReference(ctx context.Context, referenceTypes []streaming.ReferenceType, referenceID uuid.UUID, tmEnd *time.Time) error {
	log := logrus.WithFields(logrus.Fields{
		"func":         "EndByReference",
		"reference_id": referenceID,
	})

	spks, err := h.db.SpeakingGetsByReference(ctx, referenceTypes, referenceID)
	if err != nil {
		return fmt.Errorf("could not get the speakings of the reference. reference_id: %s, err: %w", referenceID, err)
	}

	var errs []error
	for _, spk := range spks {
		_, ended, errEnd := h.end(ctx, spk, tmEnd)
		if errEnd != nil {
			errs = append(errs, errEnd)
			continue
		}
		if !ended {
			// ended by someone else, who releases it
			continue
		}
		log.Infof("Ended the speaking with its reference. speaking_id: %s", spk.ID)
		h.release(ctx, spk)
	}

	return stderrors.Join(errs...)
}

// endRequested ends a session that is not stopped for a stop or delete request. Nothing is changed
// when the reference cannot be read, because the end of the use would not be known.
func (h *speakingHandler) endRequested(ctx context.Context, spk *speaking.Speaking) (*speaking.Speaking, error) {
	tmEnd, err := h.sessionEnd(ctx, spk)
	if err != nil {
		return nil, err
	}

	// the owner frees its media first, as a stop always did
	if spk.PodID == h.podID {
		h.release(ctx, spk)
	}

	res, _, err := h.end(ctx, spk, tmEnd)
	if err != nil {
		return nil, err
	}

	// again after the status change: a websocket that connected meanwhile is closed by the owner
	// (releasing twice does nothing), and another instance is asked only now, so that the owner
	// finds the session stopped and does not end it a second time.
	h.release(ctx, spk)

	return res, nil
}

// end stops the session and publishes speaking_stopped. Only the caller that changes the status
// publishes, so overlapping ends publish once. It returns the stored session and whether this call
// ended it.
func (h *speakingHandler) end(ctx context.Context, spk *speaking.Speaking, tmEnd *time.Time) (*speaking.Speaking, bool, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "end",
		"speaking_id": spk.ID,
	})

	ended, err := h.db.SpeakingUpdateStatus(ctx, spk.ID, statusesNotStopped, speaking.StatusStopped)
	if err != nil {
		return nil, false, fmt.Errorf("could not update speaking status. speaking_id: %s, err: %w", spk.ID, err)
	}

	res, errGet := h.db.SpeakingGet(ctx, spk.ID)
	if errGet != nil {
		log.Errorf("Could not get speaking after stop. err: %v", errGet)
		// the event must not be lost: nobody else publishes it
		tmp := *spk
		if ended {
			now := time.Now().UTC()
			tmp.Status = speaking.StatusStopped
			tmp.TMUpdate = &now
		}
		res = &tmp
	}
	if !ended {
		return res, false, nil
	}

	evt := *res
	tmUsed := earlier(tmEnd, res.TMDelete)
	if tmUsed != nil && evt.TMUpdate != nil && tmUsed.Before(*evt.TMUpdate) {
		// billing ends the usage at tm_update of the event
		evt.TMUpdate = tmUsed
		evt.TMEnd = tmUsed
	}
	h.notifyHandler.PublishEvent(ctx, speaking.EventTypeSpeakingStopped, &evt)

	return res, true, nil
}

// release frees the media of an ended session. Only the instance that created the session holds it;
// another instance asks the owner to stop it, which the owner answers by releasing it. When the
// owner is gone its connections are gone with it.
func (h *speakingHandler) release(ctx context.Context, spk *speaking.Speaking) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "release",
		"speaking_id": spk.ID,
		"pod_id":      spk.PodID,
	})

	if spk.PodID == h.podID {
		if err := h.streamingHandler.Release(ctx, spk.ID); err != nil {
			log.Errorf("Could not release the streaming. err: %v", err)
		}
		return
	}

	if spk.PodID == "" {
		return
	}

	// in the background: the caller must not wait for an instance that may be gone
	go func(ctx context.Context) {
		if _, err := h.requestHandler.TTSV1SpeakingStop(ctx, spk.PodID, spk.ID); err != nil {
			log.Infof("Could not ask the owner to release the streaming. err: %v", err)
		}
	}(context.WithoutCancel(ctx))
}

// abandon drops a session during its create: it releases the streaming and stops the session if it
// is not stopped yet. No event is published, the session was never started.
func (h *speakingHandler) abandon(ctx context.Context, id uuid.UUID) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "abandon",
		"speaking_id": id,
	})

	if err := h.streamingHandler.Release(ctx, id); err != nil {
		log.Errorf("Could not release the streaming. err: %v", err)
	}

	if _, err := h.db.SpeakingUpdateStatus(ctx, id, []speaking.Status{speaking.StatusInitiating}, speaking.StatusStopped); err != nil {
		log.Errorf("Could not update speaking status. err: %v", err)
	}
}
