package interprethandler

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
)

// translateStage returns the sample count and the sum of the translate stage of the latency histogram.
// The histogram is a package variable, so a test compares the values before and after.
func translateStage(t *testing.T) (uint64, float64) {
	t.Helper()

	m := &dto.Metric{}
	if err := promLatency.WithLabelValues("translate").(prometheus.Metric).Write(m); err != nil {
		t.Fatalf("Wrong match. could not read the metric: %v", err)
	}

	return m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
}

// debugLog raises the log level to debug for the test and restores it.
func debugLog(t *testing.T) *capturedLog {
	t.Helper()

	prev := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() { logrus.SetLevel(prev) })

	return captureLog(t)
}

// the texts are distinctive so that they cannot match a log phrase
const (
	metricSpeech      = "zq-speech-1f3a"
	metricTranslation = "zq-translation-9c2d"
)

// expectBeforeTranslate expects the lookups that precede the translation call.
func (fx *fixture) expectBeforeTranslate(speech string) {
	fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
	fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
	fx.expectSpeech(nil, nil)
	fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return(nil, nil)
}

func Test_EventTMTranscriptCreated_translateStage(t *testing.T) {
	boom := providerErr(404, "NOT_FOUND")
	took := 400 * time.Millisecond

	tests := []struct {
		name string

		speech string
		setup  func(fx *fixture)

		expectSamples uint64
		expectSum     float64
		expectLog     string
	}{
		{
			name:   "success is observed once with the time of the call",
			speech: metricSpeech,
			setup: func(fx *fixture) {
				fx.expectBeforeTranslate(metricSpeech)
				fx.translate.EXPECT().Translate(gomock.Any(), metricSpeech, "en-US", "es-ES").DoAndReturn(
					func(_ context.Context, _ string, _ string, _ string) (string, error) {
						fx.now = fx.now.Add(took)
						return metricTranslation, nil
					})
				fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
				fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(time.Time{}, nil)
				fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), "pod-a", idOriginSpk, metricTranslation).Return(nil, nil)
				fx.cache.EXPECT().PlayUntilSet(gomock.Any(), idOriginSpk, gomock.Any()).Return(nil)
				fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil)
				fx.cache.EXPECT().FailReset(gomock.Any(), idSession).Return(nil)
				fx.cache.EXPECT().EchoPush(gomock.Any(), idPeerCall, metricTranslation).Return(nil)
				fx.util.EXPECT().UUIDCreate().Return(tid(400))
				fx.db.EXPECT().UtteranceCreate(gomock.Any(), gomock.Any()).Return(nil)
				fx.db.EXPECT().InterpretUsageAdd(gomock.Any(), idSession, 1, gomock.Any(), gomock.Any(), gomock.Any()).Return(nil)
				fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceCreated, gomock.Any())
			},
			expectSamples: 1,
			expectSum:     took.Seconds(),
			expectLog:     "The translation call succeeded. elapsed_ms: 400",
		},
		{
			name:   "a rejected model is a failure and is not observed",
			speech: metricSpeech,
			setup: func(fx *fixture) {
				fx.expectBeforeTranslate(metricSpeech)
				fx.translate.EXPECT().Translate(gomock.Any(), metricSpeech, "en-US", "es-ES").DoAndReturn(
					func(_ context.Context, _ string, _ string, _ string) (string, error) {
						fx.now = fx.now.Add(took)
						return "", boom
					})
				fx.expectFailure(utterance.StageTranslate, idOriginCall, idPeerCall, 1)
			},
			expectLog: "The translation call failed. elapsed_ms: 400, class: http_404_NOT_FOUND",
		},
		{
			name:   "a translation over the length limit was a successful call",
			speech: metricSpeech,
			setup: func(fx *fixture) {
				fx.expectBeforeTranslate(metricSpeech)
				fx.translate.EXPECT().Translate(gomock.Any(), metricSpeech, "en-US", "es-ES").Return(repeatRune('x', maxTTSChars+1), nil)
				fx.expectFailure(utterance.StageQueue, idOriginCall, idPeerCall, 1)
			},
			expectSamples: 1,
			expectLog:     "The translation call succeeded.",
		},
		{
			name:   "an input over the length limit never reaches the call",
			speech: repeatRune('y', maxTTSChars+1),
			setup: func(fx *fixture) {
				fx.expectBeforeTranslate("")
				fx.expectFailure(utterance.StageTranslate, idOriginCall, idPeerCall, 1)
			},
		},
		{
			name:   "an echo is dropped before the call",
			speech: metricSpeech,
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
				fx.expectSpeech(nil, nil)
				fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return([]string{metricSpeech}, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := debugLog(t)
			fx := newFixture(t)
			tt.setup(fx)

			beforeCount, beforeSum := translateStage(t)
			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript(tt.speech)); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			afterCount, afterSum := translateStage(t)

			if afterCount-beforeCount != tt.expectSamples {
				t.Errorf("Wrong match. samples expect: %d, got: %d", tt.expectSamples, afterCount-beforeCount)
			}
			if got := afterSum - beforeSum; got < tt.expectSum-0.001 || got > tt.expectSum+0.001 {
				t.Errorf("Wrong match. sum expect: %f, got: %f", tt.expectSum, got)
			}

			if tt.expectLog != "" && !logs.has(logrus.DebugLevel, tt.expectLog) {
				t.Errorf("Wrong match. the debug line is missing: %q", tt.expectLog)
			}
			if tt.expectLog == "" && logs.has(logrus.DebugLevel, "The translation call") {
				t.Errorf("Wrong match. no translation call line is expected")
			}

			// neither the utterance nor the translation is ever logged
			for _, level := range logrus.AllLevels {
				for _, secret := range []string{metricSpeech, metricTranslation, "provider"} {
					if logs.has(level, secret) {
						t.Errorf("Wrong match. level %s: the log must not hold %q", level, secret)
					}
				}
			}
		})
	}
}
