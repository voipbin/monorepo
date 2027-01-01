package callhandler

import (
	"context"
	"fmt"
	"time"

	tmtts "monorepo/bin-tts-manager/models/tts"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/playback"
)

// Talk plays the tts to the given call id.
// runNext: if it true, the call will execute the next action after talk.
func (h *callHandler) Talk(ctx context.Context, callID uuid.UUID, runNext bool, text string, language string, provider string, voiceID string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":     "Talk",
		"call_id":  callID,
		"run_next": runNext,
	})

	c, err := h.Get(ctx, callID)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	// answer the call if not answered
	if c.Status != call.StatusProgressing {
		if errAnswer := h.channelHandler.Answer(ctx, c.ChannelID); errAnswer != nil {
			log.Errorf("Could not answer the call. err: %v", errAnswer)
			return fmt.Errorf("could not answer the call. err: %v", errAnswer) //nolint:errorlint // keep %v: wrapping with %w would let errorResponse errors.As match an upstream *VoipbinError and change the RPC response status from 500 to the upstream typed status
		}
	}

	// send request for create wav file
	tts, err := h.reqHandler.TTSV1SpeecheCreate(ctx, c.ID, text, language, tmtts.Provider(provider), voiceID, 10000)
	if err != nil {
		log.Errorf("Could not create speech file. err: %v", err)
		return fmt.Errorf("could not create tts wav. err: %v", err) //nolint:errorlint // keep %v: wrapping with %w would let errorResponse errors.As match an upstream *VoipbinError and change the RPC response status from 500 to the upstream typed status
	}
	log.WithField("tts", tts).Debugf("Received tts speech result. medial_filepath: %s", tts.MediaFilepath)

	// generate url for file play
	url := fmt.Sprintf("sound:%s", tts.MediaFilepath)

	// create a media urls
	medias := []string{
		url,
	}

	actionID := c.Action.ID
	if !runNext {
		// we don't want to execute the next action
		// generate a new uuid
		actionID = h.utilHandler.UUIDCreate()
	}

	// play
	playbackID := fmt.Sprintf("%s%s", playback.IDPrefixCall, actionID.String())
	if errPlay := h.channelHandler.Play(ctx, c.ChannelID, playbackID, medias, "", 0, 0); errPlay != nil {
		log.Errorf("Could not play the media for tts. medias: %v, err: %v", medias, errPlay)
		return errors.Wrap(errPlay, "could not play the media for tts")
	}
	log.Debugf("Played the tts media. playback_id: %s, medias: %v", playbackID, medias)

	return nil
}

// Play plays the media to the given call id.
// runNext: if it true, the call will execute the next action after talk.
//
// Every url must be an http or https url that leads to public addresses only, including its
// redirects. If one of them does not, nothing is played and an error is returned.
func (h *callHandler) Play(ctx context.Context, callID uuid.UUID, runNext bool, urls []string) error {
	log := logrus.WithFields(logrus.Fields{
		"func":      "Play",
		"call_id":   callID,
		"run_next":  runNext,
		"url_count": len(urls),
	})

	c, err := h.Get(ctx, callID)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	checker := h.urlChecker
	if checker == nil {
		checker = newPlayChecker()
	}
	start := time.Now()
	errCheck := checker.Check(ctx, urls)

	if runNext {
		// the check takes time. do nothing if the call has moved on meanwhile.
		current, moved, errSettle := h.playActionMoved(ctx, c)
		if errSettle != nil {
			log.Errorf("Could not get call info. err: %v", errSettle)
			return errors.Wrap(errSettle, "could not get call info")
		}
		if moved {
			log.Infof("The call has left the play action while the urls were checked. Nothing to play. action_id: %s", c.Action.ID)
			return nil
		}
		c = current
	}

	if errCheck != nil {
		log.Infof("Refused to play the media. duration_ms: %d, err: %v", time.Since(start).Milliseconds(), errCheck)
		return errors.Wrap(errCheck, "could not accept the media url")
	}
	log.Debugf("Checked the media urls. duration_ms: %d", time.Since(start).Milliseconds())

	// create a media string array
	medias := []string{}
	for _, url := range urls {
		media := fmt.Sprintf("sound:%s", url)
		medias = append(medias, media)
	}

	// get action id
	actionID := c.Action.ID
	if !runNext {
		// we don't want to execut the next action
		actionID = uuid.Nil
	}

	// play
	playbackID := fmt.Sprintf("%s%s", playback.IDPrefixCall, actionID.String())
	if errPlay := h.channelHandler.Play(ctx, c.ChannelID, playbackID, medias, "", 0, 0); errPlay != nil {
		log.Errorf("Could not play the media. err: %v", errPlay)
		return errors.Wrap(errPlay, "could not play the media")
	}

	return nil
}

// playSettleTimeout is how long playActionMoved waits for a next action lookup to end. It is longer
// than the timeout of the lookup.
const (
	playSettleTimeout  = 4 * time.Second
	playSettleInterval = 100 * time.Millisecond
)

// playActionMoved reads the call again and reports whether it has left the action of the given call.
// While the next action of the call is being looked up (ActionNextHold) the call still shows the old
// action, so it waits for the lookup to end.
func (h *callHandler) playActionMoved(ctx context.Context, c *call.Call) (*call.Call, bool, error) {
	deadline := time.Now().Add(playSettleTimeout)
	for {
		current, err := h.Get(ctx, c.ID)
		if err != nil {
			return nil, false, err
		}

		switch current.Status {
		case call.StatusHangup, call.StatusTerminating, call.StatusCanceling:
			return current, true, nil
		}
		if current.Action.ID != c.Action.ID || !equalTime(current.Action.TMExecute, c.Action.TMExecute) {
			return current, true, nil
		}
		if !current.ActionNextHold || time.Now().After(deadline) {
			return current, false, nil
		}

		time.Sleep(playSettleInterval)
	}
}

// equalTime returns true if both times are unset or the same.
func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}

	return a.Equal(*b)
}

// MediaStop stops the media currently playing on the call.
func (h *callHandler) MediaStop(ctx context.Context, callID uuid.UUID) error {
	log := logrus.WithFields(logrus.Fields{
		"func":    "MediaStop",
		"call_id": callID,
	})

	c, err := h.Get(ctx, callID)
	if err != nil {
		log.Errorf("Could not get call info. err: %v", err)
		return errors.Wrap(err, "could not get call info")
	}

	if errStop := h.channelHandler.PlaybackStop(ctx, c.ChannelID); errStop != nil {
		log.Errorf("Could not stop the talk ")
	}

	return nil
}
