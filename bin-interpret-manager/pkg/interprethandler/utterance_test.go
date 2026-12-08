package interprethandler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	commonidentity "monorepo/bin-common-handler/models/identity"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
	"monorepo/bin-interpret-manager/pkg/cachehandler"
	"monorepo/bin-interpret-manager/pkg/translatehandler"
)

var idTranscript = tid(300)

func Test_similarity(t *testing.T) {
	tests := []struct {
		name   string
		a, b   string
		expect float64
	}{
		{"both empty", "", "", 1},
		{"one empty", "abc", "", 0},
		{"other empty", "", "abc", 0},
		{"equal", "hello", "hello", 1},
		{"one substitution of four", "abcd", "abxd", 0.75},
		{"kitten sitting", "kitten", "sitting", 1 - 3.0/7.0},
		{"nothing in common", "abc", "xyz", 0},
		{"unicode", "안녕하세요", "안녕하세오", 0.8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := similarity([]rune(tt.a), []rune(tt.b))
			if d := res - tt.expect; d > 1e-9 || d < -1e-9 {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_normalizeText(t *testing.T) {
	if got := string(normalizeText("  Hello, World! 123 ")); got != "helloworld123" {
		t.Errorf("Wrong match. got: %q", got)
	}
	if got := normalizeText("...!?"); len(got) != 0 {
		t.Errorf("Wrong match. got: %q", string(got))
	}
}

func Test_isEcho(t *testing.T) {
	recent := []string{"Hola, como estas hoy?", "Buenos dias a todos"}

	tests := []struct {
		name   string
		text   string
		recent []string
		expect bool
	}{
		{"identical", "Hola, como estas hoy?", recent, true},
		{"punctuation and case differ", "hola como estas hoy", recent, true},
		{"near identical", "buenos dias a todo", recent, true},
		{"unrelated", "I would like to book a table", recent, false},
		{"empty text is never an echo", "  ...  ", recent, false},
		{"no recent texts", "hello", nil, false},
		{"similar but below the threshold", "abcdefghij", []string{"abcdefghxxk"}, false},
		{"exactly at the threshold", "abcde", []string{"abcdx"}, true},
		{"below the threshold", "abcde", []string{"abcxx"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := isEcho(tt.text, tt.recent); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_speechDuration(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		lang   string
		expect time.Duration
	}{
		{"alphabetic 14 chars per second", "12345678901234", "en-US", time.Second},
		{"cjk 5 chars per second", "12345", "ja-JP", time.Second},
		{"korean", "1234567890", "ko-KR", 2 * time.Second},
		{"chinese", "12345", "zh-CN", time.Second},
		{"counts runes, not bytes", "안녕하세요", "ko-KR", time.Second},
		{"empty", "", "en-US", 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := speechDuration(tt.text, tt.lang); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_switchAllowed(t *testing.T) {
	h := testNow.Add(3 * time.Second)

	tests := []struct {
		name string

		value *cachehandler.TranscribeValue
		at    time.Time

		expect bool
	}{
		{"never rotated active", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateActive}, testNow, true},
		{"never rotated retiring without boundary", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateRetiring}, testNow, true},
		{"successor before H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateActive, SwitchAtMilli: h.UnixMilli()}, h.Add(-time.Millisecond), false},
		{"successor exactly at H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateActive, SwitchAtMilli: h.UnixMilli()}, h, false},
		{"successor after H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateActive, SwitchAtMilli: h.UnixMilli()}, h.Add(time.Millisecond), true},
		{"retiring before H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateRetiring, SwitchAtMilli: h.UnixMilli()}, h.Add(-time.Millisecond), true},
		{"retiring exactly at H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateRetiring, SwitchAtMilli: h.UnixMilli()}, h, true},
		{"retiring after H", &cachehandler.TranscribeValue{State: cachehandler.TranscribeStateRetiring, SwitchAtMilli: h.UnixMilli()}, h.Add(time.Millisecond), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := switchAllowed(tt.value, tt.at); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

func Test_directionOf(t *testing.T) {
	row := testRowMedia(interpret.StatusProgressing)

	// the session call speaks and its speaking is on its own join leg, the peer call only listens
	o := directionOf(row, interpret.FlowOut)
	if o.speakerCallID != idOriginCall || o.listenerCallID != idPeerCall || o.speakerLang != "en-US" || o.listenerLang != "es-ES" || o.speakingID != idOriginSpk || o.speakingPod != "pod-a" {
		t.Errorf("Wrong match. the session call speaks, the peer call listens: %+v", o)
	}

	p := directionOf(testPeerRowMedia(interpret.StatusProgressing), interpret.FlowOut)
	if p.speakerCallID != idPeerCall || p.listenerCallID != idOriginCall || p.speakerLang != "es-ES" || p.listenerLang != "en-US" || p.speakingID != idPeerSpk || p.speakingPod != "pod-b" {
		t.Errorf("Wrong match. the session of the other call: %+v", p)
	}
}

// ---------------------------------------------------------------------------
// the transcript pipeline
// ---------------------------------------------------------------------------

func testTranscript(message string) *tmtranscript.Transcript {
	tm := testNow.Add(-time.Second)

	return &tmtranscript.Transcript{
		Identity:     commonidentity.Identity{ID: idTranscript},
		TranscribeID: idOriginTr,
		Message:      message,
		TMCreate:     &tm,
	}
}

func activeValue() *cachehandler.TranscribeValue {
	return &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive}
}

// expectArrival expects the lookups at the start of the pipeline.
func (fx *fixture) expectArrival(value *cachehandler.TranscribeValue, row *interpret.Interpret) {
	fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(value, nil)
	fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
}

// expectSpeech expects the read of the speech times.
func (fx *fixture) expectSpeech(start, end *time.Time) {
	fx.cache.EXPECT().SpeechGet(gomock.Any(), idOriginTr).Return(start, end, nil)
}

// expectFailure expects the report of a failed utterance and the counter value that is returned.
func (fx *fixture) expectFailure(stage utterance.Stage, speaker, listener uuid.UUID, count int64) {
	tm := testNow
	fx.util.EXPECT().TimeNow().Return(&tm)
	fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceFailed, gomock.Any()).Do(
		func(_ context.Context, _ uuid.UUID, _ string, data any) {
			f, ok := data.(*utterance.Failed)
			if !ok {
				fx.t.Errorf("Wrong match. expect: *utterance.Failed, got: %T", data)
				return
			}
			if f.Stage != stage || f.SpeakerCallID != speaker || f.ListenerCallID != listener || f.ID != idSession || f.CustomerID != idCustomer {
				fx.t.Errorf("Wrong match. got: %+v", f)
			}
		})
	fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).Return(count, nil)
}

func Test_EventTMTranscriptCreated_ignored(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name string

		setup func(fx *fixture)
		tr    *tmtranscript.Transcript

		expectErr error
	}{
		{
			name: "transcribe is not a session transcribe",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
				fx.cache.EXPECT().TranscribeInGet(gomock.Any(), idOriginTr).Return(nil, cachehandler.ErrNotFound)
			},
		},
		{
			name: "transcribe lookup error",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(nil, boom)
			},
			expectErr: boom,
		},
		{
			name: "session row error",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(activeValue(), nil)
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)
			},
			expectErr: boom,
		},
		{
			name: "seen check error",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(false, boom)
			},
			expectErr: boom,
		},
		{
			name: "redelivered event is dropped",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(false, nil)
			},
		},
		{
			name: "session is not progressing",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusEnding))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			},
		},
		{
			name: "blank transcript",
			tr:   testTranscript("  \n\t "),
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			},
		},
		{
			name: "retiring transcribe after the boundary",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				h := testNow.Add(3 * time.Second)
				v := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateRetiring, SwitchAtMilli: h.UnixMilli()}
				fx.expectArrival(v, testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
				end := h.Add(time.Second)
				fx.expectSpeech(nil, &end)
			},
		},
		{
			name: "new transcribe before the boundary",
			tr:   testTranscript("hello"),
			setup: func(fx *fixture) {
				h := testNow.Add(3 * time.Second)
				v := &cachehandler.TranscribeValue{Session: idSession, State: cachehandler.TranscribeStateActive, SwitchAtMilli: h.UnixMilli()}
				fx.expectArrival(v, testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
				fx.expectSpeech(nil, nil) // now (< H)
			},
		},
		{
			name: "echo of the last translation is dropped before any cost",
			tr:   testTranscript("Hola, que tal"),
			setup: func(fx *fixture) {
				fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
				fx.expectSpeech(nil, nil)
				// the origin hears the translation of the peer: the echo is read for the speaker call
				fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return([]string{"hola que tal!"}, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// strict mocks: no translation, no speech, no event happens in an ignored case
			fx := newFixture(t)
			tt.setup(fx)

			err := fx.h.EventTMTranscriptCreated(context.Background(), tt.tr)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_EventTMTranscriptCreated_success(t *testing.T) {
	speechStart := testNow.Add(-3 * time.Second)
	speechEnd := testNow.Add(-time.Second)

	tests := []struct {
		name string

		peerSession bool // the session of the peer call speaks
		peerLang    string
		playUntil   time.Time
		text        string
		translated  string
		speech      bool
		noCreate    bool // the transcript has no create time

		expectSpeaker   uuid.UUID
		expectListener  uuid.UUID
		expectPod       string
		expectSpeaking  uuid.UUID
		expectFrom      string
		expectTo        string
		expectPlayStart time.Time
		expectLatency   int
	}{
		{
			name: "origin speaks", text: "Hello there", translated: "Hola", speech: true,
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "es-ES",
			expectPlayStart: testNow.Add(playStartDelay), expectLatency: 1000,
		},
		{
			name: "peer session speaks", peerSession: true, text: "Buenos dias", translated: "Good morning", speech: true,
			expectSpeaker: idPeerCall, expectListener: idOriginCall, expectPod: "pod-b", expectSpeaking: idPeerSpk, expectFrom: "es-ES", expectTo: "en-US",
			expectPlayStart: testNow.Add(playStartDelay), expectLatency: 1000,
		},
		{
			name: "queued behind earlier audio", text: "Hello there", translated: "Hola", playUntil: testNow.Add(5 * time.Second),
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "es-ES",
			expectPlayStart: testNow.Add(5*time.Second + playStartDelay), expectLatency: 1000,
		},
		{
			name: "earlier audio already finished", text: "Hello there", translated: "Hola", playUntil: testNow.Add(-5 * time.Second),
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "es-ES",
			expectPlayStart: testNow.Add(playStartDelay), expectLatency: 1000,
		},
		{
			name: "queue exactly at the limit is accepted", text: "Hello there", translated: "Hola", playUntil: testNow.Add(maxQueueDelay),
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "es-ES",
			expectPlayStart: testNow.Add(maxQueueDelay + playStartDelay), expectLatency: 1000,
		},
		{
			name: "cjk listener estimate", peerLang: "ja-JP", text: "Hello there", translated: "こんにちは",
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "ja-JP",
			expectPlayStart: testNow.Add(playStartDelay), expectLatency: 1000,
		},
		{
			name: "transcript without create time", text: "Hello there", translated: "Hola", noCreate: true,
			expectSpeaker: idOriginCall, expectListener: idPeerCall, expectPod: "pod-a", expectSpeaking: idOriginSpk, expectFrom: "en-US", expectTo: "es-ES",
			expectPlayStart: testNow.Add(playStartDelay), expectLatency: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			row := testRowMedia(interpret.StatusProgressing)
			if tt.peerSession {
				row = testPeerRowMedia(interpret.StatusProgressing)
			}
			if tt.peerLang != "" {
				row.PeerLanguage = tt.peerLang
			}
			tr := testTranscript("  " + tt.text + "  ")
			if tt.noCreate {
				tr.TMCreate = nil
			}

			var start, end *time.Time
			if tt.speech {
				start, end = &speechStart, &speechEnd
			}

			var created *utterance.Utterance
			gomock.InOrder(
				fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(activeValue(), nil),
				fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil),
				fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil),
				fx.cache.EXPECT().SpeechGet(gomock.Any(), idOriginTr).Return(start, end, nil),
				fx.cache.EXPECT().EchoRecent(gomock.Any(), tt.expectSpeaker).Return(nil, nil),
				fx.translate.EXPECT().Translate(gomock.Any(), tt.text, tt.expectFrom, tt.expectTo).Return(tt.translated, nil),
				// the texts of one direction are said one at a time: lock, read the queue, say, store the queue, unlock
				fx.cache.EXPECT().LockAcquire(gomock.Any(), tt.expectSpeaking).Return("lock-token", true, nil),
				fx.cache.EXPECT().PlayUntilGet(gomock.Any(), tt.expectSpeaking).Return(tt.playUntil, nil),
				fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), tt.expectPod, tt.expectSpeaking, tt.translated).Return(nil, nil),
				fx.cache.EXPECT().PlayUntilSet(gomock.Any(), tt.expectSpeaking, tt.expectPlayStart.Add(speechDuration(tt.translated, tt.expectTo))).Return(nil),
				fx.cache.EXPECT().LockRelease(gomock.Any(), tt.expectSpeaking, "lock-token").Return(nil),
				// success resets the failure counter and remembers the text for the echo filter of the listener call
				fx.cache.EXPECT().FailReset(gomock.Any(), idSession).Return(nil),
				fx.cache.EXPECT().EchoPush(gomock.Any(), tt.expectListener, tt.translated).Return(nil),
				fx.util.EXPECT().UUIDCreate().Return(tid(400)),
				fx.db.EXPECT().UtteranceCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, u *utterance.Utterance) error {
					cp := *u
					created = &cp
					return nil
				}),
				fx.db.EXPECT().InterpretUsageAdd(gomock.Any(), idSession, 1, len([]rune(tt.text)), len([]rune(tt.translated)), len([]rune(tt.translated))).Return(nil),
				fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceCreated, gomock.Any()),
			)

			if err := fx.h.EventTMTranscriptCreated(context.Background(), tr); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if created == nil {
				t.Fatalf("Wrong match. the utterance was not stored")
			}
			if created.ID != tid(400) || created.CustomerID != idCustomer || created.InterpretID != idSession {
				t.Errorf("Wrong match. identity: %+v", created)
			}
			if created.SpeakerCallID != tt.expectSpeaker || created.ListenerCallID != tt.expectListener || created.SpeakerLanguage != tt.expectFrom || created.ListenerLanguage != tt.expectTo {
				t.Errorf("Wrong match. direction: %+v", created)
			}
			if created.SpeechText != tt.text || created.TranslatedText != tt.translated {
				t.Errorf("Wrong match. text: %q -> %q", created.SpeechText, created.TranslatedText)
			}
			if tt.speech && (created.TMSpeechStart == nil || !created.TMSpeechStart.Equal(speechStart) || created.TMSpeechEnd == nil || !created.TMSpeechEnd.Equal(speechEnd)) {
				t.Errorf("Wrong match. speech times: %v %v", created.TMSpeechStart, created.TMSpeechEnd)
			}
			if !tt.speech && (created.TMSpeechStart != nil || created.TMSpeechEnd != nil) {
				t.Errorf("Wrong match. speech times must be nil: %v %v", created.TMSpeechStart, created.TMSpeechEnd)
			}
			if created.TMPlayStartEst == nil || !created.TMPlayStartEst.Equal(tt.expectPlayStart) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectPlayStart, created.TMPlayStartEst)
			}
			if created.LatencyMS != tt.expectLatency {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectLatency, created.LatencyMS)
			}
		})
	}
}

func Test_EventTMTranscriptCreated_overlapRule(t *testing.T) {
	h := testNow.Add(3 * time.Second)

	tests := []struct {
		name string

		state cachehandler.TranscribeState
		end   time.Time

		expectHandled bool
	}{
		{"retiring stream, final before H", cachehandler.TranscribeStateRetiring, h.Add(-time.Second), true},
		{"retiring stream, final after H", cachehandler.TranscribeStateRetiring, h.Add(time.Second), false},
		{"successor stream, final before H", cachehandler.TranscribeStateActive, h.Add(-time.Second), false},
		{"successor stream, final after H", cachehandler.TranscribeStateActive, h.Add(time.Second), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			v := &cachehandler.TranscribeValue{Session: idSession, State: tt.state, SwitchAtMilli: h.UnixMilli()}
			fx.expectArrival(v, testRowMedia(interpret.StatusProgressing))
			fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			end := tt.end
			fx.expectSpeech(nil, &end)

			if tt.expectHandled {
				// the utterance is interpreted exactly once: it reaches the translation
				fx.cache.EXPECT().EchoRecent(gomock.Any(), gomock.Any()).Return(nil, nil)
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("", errors.New("stop here"))
				fx.expectFailure(utterance.StageTranslate, idOriginCall, idPeerCall, 1)
			}

			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello")); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_EventTMTranscriptCreated_echoIsPerSpeakerCall(t *testing.T) {
	fx := newFixture(t)
	fx.expectArrival(activeValue(), testPeerRowMedia(interpret.StatusProgressing))
	fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
	fx.expectSpeech(nil, nil)
	// the speaker is the peer call, so its recent texts are checked and a similar text is dropped
	fx.cache.EXPECT().EchoRecent(gomock.Any(), idPeerCall).Return([]string{"Buenos dias"}, nil)

	if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("buenos dias")); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_EventTMTranscriptCreated_echoReadErrorDoesNotBlock(t *testing.T) {
	fx := newFixture(t)
	fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
	fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
	fx.expectSpeech(nil, nil)
	fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return([]string{"hello"}, errors.New("redis down"))
	fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("", errors.New("stop here"))
	fx.expectFailure(utterance.StageTranslate, idOriginCall, idPeerCall, 1)

	if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello")); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_EventTMTranscriptCreated_failures(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name string

		translated string
		setup      func(fx *fixture)
		stage      utterance.Stage
	}{
		{
			name: "translation fails",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("", boom)
			},
			stage: utterance.StageTranslate,
		},
		{
			name: "translation is longer than the tts limit",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return(string(make([]rune, 0))+repeatRune('x', maxTTSChars+1), nil)
			},
			stage: utterance.StageQueue,
		},
		{
			name: "lock error",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("hola", nil)
				fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("", false, boom)
			},
			stage: utterance.StageTTS,
		},
		{
			name: "queue longer than 20 seconds discards the new utterance",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("hola", nil)
				fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
				fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(testNow.Add(maxQueueDelay+time.Millisecond), nil)
				fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil)
			},
			stage: utterance.StageQueue,
		},
		{
			name: "queue read error",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("hola", nil)
				fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
				fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(time.Time{}, boom)
				fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil)
			},
			stage: utterance.StageTTS,
		},
		{
			name: "say fails",
			setup: func(fx *fixture) {
				fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("hola", nil)
				fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
				fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(time.Time{}, nil)
				fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), "pod-a", idOriginSpk, "hola").Return(nil, boom)
				fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil)
			},
			stage: utterance.StageTTS,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
			fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			fx.expectSpeech(nil, nil)
			fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return(nil, nil)
			tt.setup(fx)
			// below the limit: the failure is reported and counted, the session goes on
			fx.expectFailure(tt.stage, idOriginCall, idPeerCall, 4)

			// a failure is handled: the event is not retried
			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello")); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func repeatRune(r rune, n int) string {
	res := make([]rune, n)
	for i := range res {
		res[i] = r
	}

	return string(res)
}

func Test_EventTMTranscriptCreated_fiveFailuresEndTheSession(t *testing.T) {
	tests := []struct {
		name string

		count     int64
		countErr  error
		expectEnd bool
	}{
		{name: "fourth failure goes on", count: 4},
		{name: "fifth failure ends with failure", count: 5, expectEnd: true},
		{name: "above five ends too", count: 6, expectEnd: true},
		{name: "counter error does not end", countErr: errors.New("redis down")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
			fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			fx.expectSpeech(nil, nil)
			fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return(nil, nil)
			fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("", errors.New("boom"))

			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm)
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceFailed, gomock.Any())
			fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).Return(tt.count, tt.countErr)
			if tt.expectEnd {
				fx.expectEnd(interpret.EndReasonFailure)
			}

			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello")); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Five failures in a row end the session, a success in between starts the count again.
func Test_EventTMTranscriptCreated_consecutiveCount(t *testing.T) {
	fx := newFixture(t)
	fdb := fx.useFakeDB(testRowMedia(interpret.StatusProgressing))
	fm := fx.useFakeMedia()

	// a counter that behaves like redis: incremented by a failure, reset by a success and by the cleanup
	var cmu sync.Mutex
	counter := int64(0)
	fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).DoAndReturn(func(_ context.Context, _ uuid.UUID) (int64, error) {
		cmu.Lock()
		defer cmu.Unlock()
		counter++
		return counter, nil
	}).AnyTimes()
	fx.cache.EXPECT().FailReset(gomock.Any(), idSession).DoAndReturn(func(_ context.Context, _ uuid.UUID) error {
		cmu.Lock()
		defer cmu.Unlock()
		counter = 0
		return nil
	}).AnyTimes()

	fx.cache.EXPECT().TranscribeGet(gomock.Any(), idOriginTr).Return(activeValue(), nil).AnyTimes()
	fx.cache.EXPECT().TranscribeGet(gomock.Any(), gomock.Any()).Return(nil, cachehandler.ErrNotFound).AnyTimes()
	fx.cache.EXPECT().TranscribeDelete(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().CallSessionRelease(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().ConfbridgeSetRemove(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().ConfbridgeSetDirRemove(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().FlowSessionRelease(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), gomock.Any()).Return(true, nil).AnyTimes()
	fx.cache.EXPECT().SpeechGet(gomock.Any(), gomock.Any()).Return(nil, nil, nil).AnyTimes()
	fx.cache.EXPECT().EchoRecent(gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	tm := testNow
	fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

	fail := true
	fx.translate.EXPECT().Translate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ string, _ string, _ string) (string, error) {
		if fail {
			return "", errors.New("boom")
		}
		return "hola", nil
	}).AnyTimes()
	fx.cache.EXPECT().LockAcquire(gomock.Any(), gomock.Any()).Return("tok", true, nil).AnyTimes()
	fx.cache.EXPECT().PlayUntilGet(gomock.Any(), gomock.Any()).Return(time.Time{}, nil).AnyTimes()
	fx.cache.EXPECT().PlayUntilSet(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().LockRelease(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.cache.EXPECT().EchoPush(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil).AnyTimes()
	fx.util.EXPECT().UUIDCreate().Return(tid(401)).AnyTimes()
	fx.db.EXPECT().UtteranceCreate(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	fx.db.EXPECT().InterpretUsageAdd(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	say := func(n int) {
		tr := testTranscript("hello")
		tr.ID = tid(500 + n)
		if err := fx.h.EventTMTranscriptCreated(context.Background(), tr); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	// four failures, then a success: the count starts again, so the next four failures do not end the session
	for i := 0; i < 4; i++ {
		say(i)
	}
	fail = false
	say(4)
	fail = true
	for i := 5; i < 9; i++ {
		say(i)
	}
	if row := fdb.get(idSession); row.Status != interpret.StatusProgressing {
		t.Fatalf("Wrong match. expect: progressing, got: %s", row.Status)
	}

	// the fifth failure in a row ends the session with the failure reason
	done := make(chan struct{})
	fm.mu.Lock()
	fm.onEvent = func(ev string) {
		if ev == interpret.EventTypeInterpretEnded {
			onceCloser(done)()
		}
	}
	fm.mu.Unlock()
	say(9)
	waitDone(t, done)

	row := fdb.get(idSession)
	if row.Status != interpret.StatusFailed || row.EndReason != interpret.EndReasonFailure {
		t.Errorf("Wrong match. expect: failed/failure, got: %s/%s", row.Status, row.EndReason)
	}
}

func Test_EventTMTranscriptCreated_storeFailureNeverBlocks(t *testing.T) {
	tests := []struct {
		name string

		createErr error
		usageErr  error
	}{
		{name: "utterance store fails, the usage is still counted", createErr: errors.New("insert failed")},
		{name: "usage update fails", usageErr: errors.New("update failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
			fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			fx.expectSpeech(nil, nil)
			fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return(nil, nil)
			fx.translate.EXPECT().Translate(gomock.Any(), "hello", "en-US", "es-ES").Return("hola", nil)
			fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
			fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(time.Time{}, nil)
			fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), "pod-a", idOriginSpk, "hola").Return(nil, nil)
			fx.cache.EXPECT().PlayUntilSet(gomock.Any(), idOriginSpk, gomock.Any()).Return(errors.New("redis down")) // never blocks either
			fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil)
			fx.cache.EXPECT().FailReset(gomock.Any(), idSession).Return(nil)
			fx.cache.EXPECT().EchoPush(gomock.Any(), idPeerCall, "hola").Return(nil)
			fx.util.EXPECT().UUIDCreate().Return(tid(400))
			fx.db.EXPECT().UtteranceCreate(gomock.Any(), gomock.Any()).Return(tt.createErr)
			fx.db.EXPECT().InterpretUsageAdd(gomock.Any(), idSession, 1, 5, 4, 4).Return(tt.usageErr)
			// the utterance event is published in every case
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceCreated, gomock.Any())

			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello")); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_lockSpeaking(t *testing.T) {
	t.Run("acquired at once", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil)
		token, err := fx.h.lockSpeaking(context.Background(), idOriginSpk)
		if err != nil || token != "tok" {
			t.Errorf("Wrong match. got: %q, %v", token, err)
		}
	})

	t.Run("acquired after waiting for the earlier text", func(t *testing.T) {
		fx := newFixture(t)
		gomock.InOrder(
			fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("", false, nil),
			fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil),
		)
		token, err := fx.h.lockSpeaking(context.Background(), idOriginSpk)
		if err != nil || token != "tok" {
			t.Errorf("Wrong match. got: %q, %v", token, err)
		}
	})

	t.Run("context is done while waiting", func(t *testing.T) {
		fx := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).DoAndReturn(func(_ context.Context, _ uuid.UUID) (string, bool, error) {
			cancel()
			return "", false, nil
		})
		_, err := fx.h.lockSpeaking(ctx, idOriginSpk)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Wrong match. expect: %v, got: %v", context.Canceled, err)
		}
	})

	t.Run("cache error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("redis down")
		fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("", false, boom)
		if _, err := fx.h.lockSpeaking(context.Background(), idOriginSpk); !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

// The utterances of one direction use one lock and one queue key (the speaking of the listener), the
// two directions never share them.
func Test_say_serializedPerDirection(t *testing.T) {
	fx := newFixture(t)
	d := directionOf(testRowMedia(interpret.StatusProgressing), interpret.FlowOut)

	gomock.InOrder(
		fx.cache.EXPECT().LockAcquire(gomock.Any(), idOriginSpk).Return("tok", true, nil),
		fx.cache.EXPECT().PlayUntilGet(gomock.Any(), idOriginSpk).Return(time.Time{}, nil),
		fx.req.EXPECT().TTSV1SpeakingSay(gomock.Any(), "pod-a", idOriginSpk, "uno").Return(nil, nil),
		fx.cache.EXPECT().PlayUntilSet(gomock.Any(), idOriginSpk, gomock.Any()).Return(nil),
		fx.cache.EXPECT().LockRelease(gomock.Any(), idOriginSpk, "tok").Return(nil),
	)

	start, err := fx.h.say(context.Background(), d, "uno")
	if err != nil || !start.Equal(testNow.Add(playStartDelay)) {
		t.Errorf("Wrong match. got: %v, %v", start, err)
	}
}

// providerErr is a translation error as the translation handler returns it for a failed request. Its
// wrapped message plays the part of a provider body that quotes the input: it must never reach the
// customer or the log.
func providerErr(status int, class string) error {
	return fmt.Errorf("provider says: could not translate hello there: %w", &translatehandler.TranslateError{Status: status, Class: class})
}

// The failed event and the log of a translation failure carry the class only: never the provider message
// (it may quote the input) and never the text of the speaker.
func Test_EventTMTranscriptCreated_translateFailureClass(t *testing.T) {
	tests := []struct {
		name string

		err error

		expectClass string
	}{
		{"status and class of the provider", providerErr(404, "NOT_FOUND"), "http_404_NOT_FOUND"},
		{"status only", providerErr(500, ""), "http_500"},
		{"error that is not a provider answer", errors.New("provider says: could not translate hello there"), "request_failed"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLog(t)
			fx := newFixture(t)
			fx.expectArrival(activeValue(), testRowMedia(interpret.StatusProgressing))
			fx.cache.EXPECT().TranscriptMarkSeen(gomock.Any(), idTranscript).Return(true, nil)
			fx.expectSpeech(nil, nil)
			fx.cache.EXPECT().EchoRecent(gomock.Any(), idOriginCall).Return(nil, nil)
			fx.translate.EXPECT().Translate(gomock.Any(), "hello there", "en-US", "es-ES").Return("", tt.err)

			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm)
			var evt *utterance.Failed
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceFailed, gomock.Any()).Do(
				func(_ context.Context, _ uuid.UUID, _ string, data any) { evt, _ = data.(*utterance.Failed) })
			fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).Return(int64(1), nil)

			if err := fx.h.EventTMTranscriptCreated(context.Background(), testTranscript("hello there")); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if evt == nil || evt.Stage != utterance.StageTranslate || evt.Error != tt.expectClass {
				t.Fatalf("Wrong match. expect class %q, got: %+v", tt.expectClass, evt)
			}

			payload, err := json.Marshal(evt)
			if err != nil {
				t.Fatalf("Wrong match. got: %v", err)
			}
			for _, secret := range []string{"hello", "provider says"} {
				if contains(string(payload), secret) {
					t.Errorf("Wrong match. the event must not hold %q: %s", secret, payload)
				}
			}
			for _, level := range []logrus.Level{logrus.ErrorLevel, logrus.WarnLevel, logrus.InfoLevel, logrus.DebugLevel} {
				for _, secret := range []string{"hello", "provider says"} {
					if logs.has(level, secret) {
						t.Errorf("Wrong match. the log must not hold %q", secret)
					}
				}
			}
		})
	}
}

// The failures of the other stages carry no class.
func Test_utteranceFailed_otherStagesHaveNoClass(t *testing.T) {
	for _, stage := range []utterance.Stage{utterance.StageSTT, utterance.StageTTS, utterance.StageQueue} {
		t.Run(string(stage), func(t *testing.T) {
			fx := newFixture(t)
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm)
			var evt *utterance.Failed
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceFailed, gomock.Any()).Do(
				func(_ context.Context, _ uuid.UUID, _ string, data any) { evt, _ = data.(*utterance.Failed) })
			fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).Return(int64(1), nil)

			// even an error with a class code does not put it into a stage that is not the translation
			fx.h.utteranceFailed(context.Background(), testRowMedia(interpret.StatusProgressing), directionOf(testRowMedia(interpret.StatusProgressing), interpret.FlowOut), stage, providerErr(404, "NOT_FOUND"))
			if evt == nil || evt.Error != "" || evt.Stage != stage {
				t.Errorf("Wrong match. got: %+v", evt)
			}
		})
	}
}

// Five consecutive failures end the session: the stored message names the last stage and the class, and
// holds neither the provider message nor the text.
func Test_utteranceFailed_endMessage(t *testing.T) {
	tests := []struct {
		name string

		stage utterance.Stage
		cause error

		expectMessage string
	}{
		{"translate with a class", utterance.StageTranslate, providerErr(404, "NOT_FOUND"), "consecutive utterance failures. last stage: translate, class: http_404_NOT_FOUND"},
		{"translate that is not a provider answer", utterance.StageTranslate, errors.New("boom hello there"), "consecutive utterance failures. last stage: translate, class: request_failed"},
		{"tts", utterance.StageTTS, nil, "consecutive utterance failures. last stage: tts"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm)
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, utterance.EventTypeUtteranceFailed, gomock.Any())
			fx.cache.EXPECT().FailIncr(gomock.Any(), idSession).Return(int64(maxFailures), nil)
			fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonFailure,
				map[interpret.Field]any{interpret.FieldErrorMessage: tt.expectMessage}).Return(false, nil)

			row := testRowMedia(interpret.StatusProgressing)
			fx.h.utteranceFailed(context.Background(), row, directionOf(row, interpret.FlowOut), tt.stage, tt.cause)
		})
	}
}
