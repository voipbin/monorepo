package interprethandler

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/language"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/translatehandler"
)

// direction is the direction of one voice flow of a session: the call that speaks, the call that hears the
// translation and the speaking that plays it. The out flow of a session speaks from its call to the peer call, the
// in flow from the peer call to its call. The call that is not the call of the row is only the key of the echo cache
// and a field of the utterance, never a media target.
type direction struct {
	speakerCallID  uuid.UUID
	listenerCallID uuid.UUID
	speakerLang    string
	listenerLang   string
	speakingID     uuid.UUID // the speaking of the flow on the call of the session
	speakingPod    string
}

// directionOf returns the direction of the flow of the session.
func directionOf(row *interpret.Interpret, kind interpret.Flow) direction {
	f := flowOf(row, kind)

	return direction{
		speakerCallID:  f.speakerCallID,
		listenerCallID: f.listenerCallID,
		speakerLang:    f.speakerLang,
		listenerLang:   f.listenerLang,
		speakingID:     f.speakingID,
		speakingPod:    f.speakingPodID,
	}
}

// normalizeText lowers the text and removes everything but letters and digits, for the echo comparison.
func normalizeText(s string) []rune {
	res := make([]rune, 0, len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			res = append(res, r)
		}
	}

	return res
}

// similarity returns the Levenshtein ratio of two texts: 1 is equal, 0 is nothing in common.
func similarity(a, b []rune) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	if len(a) == 0 || len(b) == 0 {
		return 0
	}

	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}

	longest := max(len(a), len(b))

	return 1 - float64(prev[len(b)])/float64(longest)
}

// isEcho returns true when the text is (nearly) one of the recent translations that were played to the
// speaker call: the speaker's phone picked up the interpreted voice and it was recognized again.
func isEcho(text string, recent []string) bool {
	t := normalizeText(text)
	if len(t) == 0 {
		return false
	}

	for _, r := range recent {
		if similarity(t, normalizeText(r)) >= echoSimilarity {
			return true
		}
	}

	return false
}

// speechDuration estimates the playing time of the text.
func speechDuration(text string, lang string) time.Duration {
	rate := charsPerSecondAlpha
	if language.IsCJK(lang) {
		rate = charsPerSecondCJK
	}

	n := len([]rune(text))

	return time.Duration(float64(n) / rate * float64(time.Second))
}

// switchAllowed applies the overlap rule of a transcribe rotation: the retiring transcribe is used up
// to the boundary H and its successor after H, so one utterance is never interpreted twice.
func switchAllowed(value *cachehandler.TranscribeValue, at time.Time) bool {
	if value.SwitchAtMilli == 0 {
		return true
	}

	after := at.UnixMilli() > value.SwitchAtMilli
	if value.State == cachehandler.TranscribeStateRetiring {
		return !after
	}

	return after
}

// EventTMTranscriptCreated interprets one final transcript: translate, say it to the listener call,
// store it and publish it.
func (h *interpretHandler) EventTMTranscriptCreated(ctx context.Context, t *tmtranscript.Transcript) error {
	log := logrus.WithFields(logrus.Fields{
		"func":          "EventTMTranscriptCreated",
		"transcribe_id": t.TranscribeID,
	})

	row, value, kind, err := h.sessionByTranscribe(ctx, t.TranscribeID)
	if err != nil {
		return err
	}
	if row == nil {
		return nil
	}

	// events are delivered at least once
	first, err := h.cache.TranscriptMarkSeen(ctx, t.ID)
	if err != nil {
		return err
	}
	if !first {
		return nil
	}

	if row.Status != interpret.StatusProgressing {
		return nil
	}

	text := strings.TrimSpace(t.Message)
	if text == "" {
		return nil
	}

	// the final time of the transcribe is the speech end time that was received, now otherwise
	speechStart, speechEnd, _ := h.cache.SpeechGet(ctx, t.TranscribeID)
	at := h.now()
	if speechEnd != nil {
		at = *speechEnd
	}
	if !switchAllowed(value, at) {
		log.Debugf("The transcript belongs to the other transcribe of a rotation. state: %s", value.State)
		return nil
	}

	d := directionOf(row, kind)

	// echo: the translation that was said to the speaker call is heard again by the speaker's phone
	recent, errEcho := h.cache.EchoRecent(ctx, d.speakerCallID)
	if errEcho == nil && isEcho(text, recent) {
		promEchoDropped.Inc()
		return nil
	}

	started := h.now()
	u := &utterance.Utterance{
		InterpretID:      row.ID,
		SpeakerCallID:    d.speakerCallID,
		ListenerCallID:   d.listenerCallID,
		SpeakerLanguage:  d.speakerLang,
		ListenerLanguage: d.listenerLang,
		SpeechText:       text,
		TMSpeechStart:    speechStart,
		TMSpeechEnd:      speechEnd,
	}
	u.CustomerID = row.CustomerID

	// an input that cannot be played back anyway is not sent to the translation
	if len([]rune(text)) > maxTTSChars {
		h.utteranceFailed(ctx, row, d, utterance.StageTranslate, nil)
		return nil
	}

	// translate
	translateStart := h.now()
	translated, err := h.translateHandler.Translate(ctx, text, d.speakerLang, d.listenerLang)
	translateElapsed := h.now().Sub(translateStart)
	if err != nil {
		// only the class is logged and recorded: the message of the provider may quote the input.
		// A failed call is not observed in the histogram, its elapsed time is in the debug log only.
		log.Debugf("The translation call failed. elapsed_ms: %d, class: %s", translateElapsed.Milliseconds(), translatehandler.ErrorClass(err))
		log.Errorf("Could not translate. class: %s", translatehandler.ErrorClass(err))
		h.utteranceFailed(ctx, row, d, utterance.StageTranslate, err)
		return nil
	}
	promLatency.WithLabelValues("translate").Observe(translateElapsed.Seconds())
	log.Debugf("The translation call succeeded. elapsed_ms: %d", translateElapsed.Milliseconds())
	u.TranslatedText = translated
	if len([]rune(translated)) > maxTTSChars {
		h.utteranceFailed(ctx, row, d, utterance.StageQueue, nil)
		return nil
	}

	// say, one at a time per direction
	playStart, err := h.say(ctx, d, translated)
	if err != nil {
		stage := utterance.StageTTS
		if errors.Is(err, errQueueFull) || errors.Is(err, errLockBusy) {
			stage = utterance.StageQueue
		}
		log.Errorf("Could not say the translation. stage: %s, err: %v", stage, err)
		h.utteranceFailed(ctx, row, d, stage, nil)
		return nil
	}
	u.TMPlayStartEst = &playStart
	u.LatencyMS = int(h.now().Sub(started).Milliseconds())
	if t.TMCreate != nil {
		u.LatencyMS = int(h.now().Sub(*t.TMCreate).Milliseconds())
		promLatency.WithLabelValues("stt_final_to_say").Observe(float64(u.LatencyMS) / 1000)
	}
	promLatency.WithLabelValues("say_to_play_est").Observe(playStart.Sub(h.now()).Seconds())

	promUtteranceTotal.WithLabelValues("success").Inc()
	_ = h.cache.FailReset(ctx, row.ID)
	if d.listenerCallID != uuid.Nil {
		_ = h.cache.EchoPush(ctx, d.listenerCallID, translated)
	}

	// store. A storage failure never blocks the interpretation.
	u.ID = h.utilHandler.UUIDCreate()
	if errStore := h.db.UtteranceCreate(ctx, u); errStore != nil {
		promStoreError.Inc()
		log.Errorf("Could not store the utterance. err: %v", errStore)
	}
	// the cost is already spent, so the usage does not depend on the storage of the utterance
	if errUsage := h.db.InterpretUsageAdd(ctx, row.ID, 1, len([]rune(text)), len([]rune(translated)), len([]rune(translated))); errUsage != nil {
		promStoreError.Inc()
		log.Errorf("Could not update the usage. err: %v", errUsage)
	}

	h.notifyHandler.PublishWebhookEvent(ctx, row.CustomerID, utterance.EventTypeUtteranceCreated, u)

	return nil
}

// list of the errors of say
var (
	errQueueFull = errors.New("the queued audio is too long")
	errLockBusy  = errors.New("the direction is busy")
)

// say plays the translated text on the speaking of the listener call. It returns the estimated time
// that the text starts playing. The lock of the speaking keeps the texts of one direction in order.
func (h *interpretHandler) say(ctx context.Context, d direction, text string) (time.Time, error) {
	token, err := h.lockSpeaking(ctx, d.speakingID)
	if err != nil {
		return time.Time{}, err
	}
	defer func() { _ = h.cache.LockRelease(ctx, d.speakingID, token) }()

	now := h.now()
	until, err := h.cache.PlayUntilGet(ctx, d.speakingID)
	if err != nil {
		return time.Time{}, err
	}
	if until.After(now.Add(maxQueueDelay)) {
		return time.Time{}, errQueueFull
	}

	playStart := now
	if until.After(now) {
		playStart = until
	}
	playStart = playStart.Add(playStartDelay)

	if _, errSay := h.reqHandler.TTSV1SpeakingSay(ctx, d.speakingPod, d.speakingID, text); errSay != nil {
		return time.Time{}, errSay
	}

	if errSet := h.cache.PlayUntilSet(ctx, d.speakingID, playStart.Add(speechDuration(text, d.listenerLang))); errSet != nil {
		logrus.Debugf("Could not store the playing time. err: %v", errSet)
	}

	return playStart, nil
}

// lockSpeaking waits for the lock of the speaking.
func (h *interpretHandler) lockSpeaking(ctx context.Context, speakingID uuid.UUID) (string, error) {
	deadline := time.Now().Add(lockWait)
	waited := false
	for {
		token, ok, err := h.cache.LockAcquire(ctx, speakingID)
		if err != nil {
			return "", err
		}
		if ok {
			if waited {
				promOutOfOrder.Inc()
			}
			return token, nil
		}

		waited = true
		if time.Now().After(deadline) {
			return "", errLockBusy
		}

		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// utteranceFailed publishes the failure of one utterance and counts it. Five failures in a row end the
// session. The customer sees the stage and, for a translation failure, the class of the error only.
func (h *interpretHandler) utteranceFailed(ctx context.Context, row *interpret.Interpret, d direction, stage utterance.Stage, cause error) {
	promUtteranceTotal.WithLabelValues("failed_" + string(stage)).Inc()

	class := ""
	if stage == utterance.StageTranslate && cause != nil {
		class = translatehandler.ErrorClass(cause)
	}

	now := h.utilHandler.TimeNow()
	evt := &utterance.Failed{
		SpeakerCallID:  d.speakerCallID,
		ListenerCallID: d.listenerCallID,
		Stage:          stage,
		Error:          class,
		TMCreate:       now,
	}
	evt.ID = row.ID
	evt.CustomerID = row.CustomerID
	h.notifyHandler.PublishWebhookEvent(ctx, row.CustomerID, utterance.EventTypeUtteranceFailed, evt)

	count, err := h.cache.FailIncr(ctx, row.ID)
	if err != nil {
		logrus.Errorf("Could not count the failure. err: %v", err)
		return
	}
	if count >= maxFailures {
		message := "consecutive utterance failures. last stage: " + string(stage)
		if class != "" {
			message += ", class: " + class
		}
		if errEnd := h.endAsync(ctx, row.ID, interpret.EndReasonFailure, message); errEnd != nil {
			logrus.Errorf("Could not end the interpret. err: %v", errEnd)
		}
	}
}
