package conferencehandler

import (
	"context"
	"time"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-conference-manager/models/conference"
)

const (
	// maxTimeoutDelay caps one delayed request. The broker header holds the
	// delay as 32-bit milliseconds (about 24.8 days); a longer timeout is
	// scheduled again when the capped request arrives.
	maxTimeoutDelay = 24 * 24 * time.Hour

	// minTimeoutDelay keeps a re-scheduled request a delayed one.
	minTimeoutDelay = time.Second
)

// timeoutDeadline returns the deadline of a timeout that starts now, nil
// without a timeout. It is truncated to the precision of the stored column, so
// that the value in the request equals the stored one.
func (h *conferenceHandler) timeoutDeadline(timeout int) *time.Time {
	if timeout <= 0 {
		return nil
	}

	res := h.utilHandler.TimeNow().Add(time.Duration(timeout) * time.Second).Truncate(time.Microsecond)
	return &res
}

// scheduleTimeout sends the delayed delete request of the given deadline.
func (h *conferenceHandler) scheduleTimeout(ctx context.Context, id uuid.UUID, deadline time.Time) {
	delay := deadline.Sub(*h.utilHandler.TimeNow())
	delay = min(max(delay, minTimeoutDelay), maxTimeoutDelay)

	if err := h.reqHandler.ConferenceV1ConferenceDeleteDelay(ctx, id, int(delay.Milliseconds()), deadline); err != nil {
		logrus.WithFields(logrus.Fields{
			"func":          "scheduleTimeout",
			"conference_id": id,
		}).Errorf("Could not start conference timeout. err: %v", err)
	}
}

// TimeoutDelete handles a delayed delete request. tmTimeout is the deadline the
// request was made for, nil for a request made before the deadline was stored.
// The conference is deleted only when the request still stands for the current
// timeout and the deadline has passed.
func (h *conferenceHandler) TimeoutDelete(ctx context.Context, id uuid.UUID, tmTimeout *time.Time) (*conference.Conference, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":          "TimeoutDelete",
		"conference_id": id,
		"tm_timeout":    tmTimeout,
	})

	cf, err := h.db.ConferenceGetFromDB(ctx, id)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get the conference. conference_id: %s", id)
	}

	if cf.TMDelete != nil || cf.Timeout <= 0 {
		log.Debugf("The conference is deleted or has no timeout. Ignoring.")
		return cf, nil
	}

	if cf.TMTimeout == nil {
		if tmTimeout != nil {
			log.Debugf("The conference has no stored deadline for this request. Ignoring.")
			return cf, nil
		}
		return h.Delete(ctx, id)
	}

	if tmTimeout == nil || !tmTimeout.Equal(*cf.TMTimeout) {
		log.Debugf("The timeout changed after this request. Ignoring.")
		return cf, nil
	}

	if h.utilHandler.TimeNow().Before(*cf.TMTimeout) {
		h.scheduleTimeout(ctx, id, *cf.TMTimeout)
		return cf, nil
	}

	return h.Delete(ctx, id)
}
