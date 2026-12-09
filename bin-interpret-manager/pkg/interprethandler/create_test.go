package interprethandler

import (
	"context"
	"errors"
	"sync"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

var testOpts = interpret.Options{Language: "en-US", PeerLanguage: "es-ES"}

// capturedLog collects the log entries of a test, to check what is logged.
type capturedLog struct {
	mu      sync.Mutex
	entries []*logrus.Entry
}

func (c *capturedLog) Levels() []logrus.Level { return logrus.AllLevels }

func (c *capturedLog) Fire(e *logrus.Entry) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = append(c.entries, e)

	return nil
}

// captureLog installs a hook for the duration of the test. It is not safe for parallel tests.
func captureLog(t *testing.T) *capturedLog {
	t.Helper()

	c := &capturedLog{}
	logrus.AddHook(c)
	t.Cleanup(func() {
		hooks := logrus.StandardLogger().Hooks
		for level, list := range hooks {
			kept := list[:0]
			for _, h := range list {
				if h != logrus.Hook(c) {
					kept = append(kept, h)
				}
			}
			hooks[level] = kept
		}
	})

	return c
}

func (c *capturedLog) has(level logrus.Level, sub string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, e := range c.entries {
		if e.Level == level && contains(e.Message, sub) {
			return true
		}
	}

	return false
}

func Test_Create_validation(t *testing.T) {
	tests := []struct {
		name string

		keyOK bool
		opts  interpret.Options

		expectStatus cerrors.Status
		expectReason string
	}{
		{"key not configured", false, testOpts, cerrors.StatusUnavailable, "TRANSLATE_NOT_CONFIGURED"},
		{"unsupported language", true, interpret.Options{Language: "xx", PeerLanguage: "es-ES"}, cerrors.StatusInvalidArgument, "INVALID_LANGUAGE"},
		{"unsupported peer language", true, interpret.Options{Language: "en-US", PeerLanguage: "xx"}, cerrors.StatusInvalidArgument, "INVALID_LANGUAGE"},
		{"same language", true, interpret.Options{Language: "en-US", PeerLanguage: "en-US"}, cerrors.StatusInvalidArgument, "SAME_LANGUAGE"},
		{"unsupported provider", true, interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Provider: "x"}, cerrors.StatusInvalidArgument, "INVALID_PROVIDER"},
		{"bad voice", true, interpret.Options{Language: "en-US", PeerLanguage: "es-ES", PeerVoiceID: "a b"}, cerrors.StatusInvalidArgument, "INVALID_VOICE"},
		{"attenuation too low", true, interpret.Options{Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 5}, cerrors.StatusInvalidArgument, "INVALID_ATTENUATION"},
		{"attenuation too high", true, interpret.Options{Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 41}, cerrors.StatusInvalidArgument, "INVALID_ATTENUATION"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// strict mocks: nothing may be called before the options are accepted
			fx := newFixture(t)
			fx.h.keyConfigured = func() bool { return tt.keyOK }

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, tt.opts)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertErr(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

func Test_Create_resolveCall(t *testing.T) {
	otherCustomer := tid(99)

	tests := []struct {
		name string

		setup func(fx *fixture)

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			name: "call not found",
			setup: func(fx *fixture) {
				fx.stubPair(nil, nil, nil)
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CALL_NOT_FOUND",
		},
		{
			name: "call of another customer",
			setup: func(fx *fixture) {
				c := mkCall(idOriginCall, cmcall.StatusProgressing)
				c.CustomerID = otherCustomer
				fx.stubPair(c, nil, nil)
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CALL_NOT_FOUND",
		},
		{
			name: "call not progressing",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusRinging), nil, nil)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "call without confbridge",
			setup: func(fx *fixture) {
				c := mkCall(idOriginCall, cmcall.StatusProgressing)
				c.ConfbridgeID = uuid.Nil
				fx.stubPair(c, nil, nil)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "confbridge not found",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, nil)
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CONFBRIDGE_NOT_FOUND",
		},
		{
			name: "conference confbridge",
			setup: func(fx *fixture) {
				cb := cbPair()
				cb.Type = cmconfbridge.TypeConference
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cb)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "NOT_TWO_PARTY",
		},
		{
			name: "confbridge not progressing",
			setup: func(fx *fixture) {
				cb := cbPair()
				cb.Status = cmconfbridge.StatusTerminating
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cb)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "only one call joined",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cbConnect(map[string]uuid.UUID{"a": idOriginCall}))
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "three calls joined",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cbConnect(map[string]uuid.UUID{"a": idOriginCall, "b": idPeerCall, "c": tid(50)}))
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "call is not among the joined calls",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cbConnect(map[string]uuid.UUID{"a": tid(50), "b": tid(51)}))
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "peer call not found",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), nil, cbPair())
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CALL_NOT_FOUND",
		},
		{
			name: "peer call of another customer",
			setup: func(fx *fixture) {
				p := mkCall(idPeerCall, cmcall.StatusProgressing)
				p.CustomerID = otherCustomer
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), p, cbPair())
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "NOT_TWO_PARTY",
		},
		{
			name: "peer call still ringing",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusRinging), cbPair())
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// strict mocks for the database and the cache: nothing is reserved before the structure is valid
			fx := newFixture(t)
			tt.setup(fx)

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertErr(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

func Test_Create_limit(t *testing.T) {
	tests := []struct {
		name string

		count    int
		countErr error

		expectStatus cerrors.Status
		expectReason string
		expectPlain  bool
	}{
		{name: "at the limit", count: 10, expectStatus: cerrors.StatusResourceExhausted, expectReason: "TOO_MANY_SESSIONS"},
		{name: "above the limit", count: 11, expectStatus: cerrors.StatusResourceExhausted, expectReason: "TOO_MANY_SESSIONS"},
		{name: "count error", countErr: errors.New("db down"), expectPlain: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(tt.count, tt.countErr)

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil || err == nil {
				t.Fatalf("Wrong match. expect: error, got: %v, %v", res, err)
			}
			if tt.expectPlain {
				if !errors.Is(err, tt.countErr) {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.countErr, err)
				}
				return
			}
			assertErr(t, err, tt.expectStatus, tt.expectReason)
		})
	}

	t.Run("one below the limit is accepted", func(t *testing.T) {
		fx := newFixture(t)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fx.sequenceUUIDs(idSession, idOriginTr)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(9, nil)
		fx.useFakeDB()
		fx.useFakeCache()
		fx.useFakeMedia()

		res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
		if err != nil || res == nil || res.Status != interpret.StatusProgressing {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})
}

func Test_Create_alreadyExists(t *testing.T) {
	other := tid(60)

	t.Run("the call has a session", func(t *testing.T) {
		fx := newFixture(t)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fx.sequenceUUIDs(idSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fc := fx.useFakeCache()
		fc.preload(idOriginCall, other)

		res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
		if res != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", res)
		}
		assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")

		// the key of the other session stays, nothing of this attempt is left
		if v, _ := fc.callHolder(idOriginCall); v != other {
			t.Errorf("Wrong match. the key of the other session must stay, got: %s", v)
		}
		if fc.confbridgeHas(idConfbridge, idSession) {
			t.Errorf("Wrong match. the confbridge set must not hold this attempt")
		}
	})

	// the other call of the connect and the confbridge are not reserved by this session, so the session of
	// the other call (or of anything else on the confbridge) never blocks it
	t.Run("the session of the other call does not block", func(t *testing.T) {
		fx := newFixture(t)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fx.sequenceUUIDs(idSession, idOriginTr)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fx.useFakeDB()
		fc := fx.useFakeCache()
		fx.useFakeMedia()
		fc.preload(idPeerCall, other)
		fc.preloadConfbridge(idConfbridge, other)

		res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
		if err != nil || res == nil || res.Status != interpret.StatusProgressing {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if v, _ := fc.callHolder(idPeerCall); v != other {
			t.Errorf("Wrong match. the key of the peer call must stay with its own session, got: %s", v)
		}
		if !fc.confbridgeHas(idConfbridge, idSession) || !fc.confbridgeHas(idConfbridge, other) {
			t.Errorf("Wrong match. both sessions are members of the confbridge set")
		}
	})
}

func Test_Create_reserveErrors(t *testing.T) {
	tests := []struct {
		name string

		failOn string
	}{
		{"call acquire error", "call"},
		{"confbridge set error", "confbridge"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)

			boom := errors.New("redis down")
			fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idOriginCall, idSession).DoAndReturn(func(_ context.Context, _ uuid.UUID, _ uuid.UUID) (bool, error) {
				if tt.failOn == "call" {
					return false, boom
				}
				return true, nil
			})
			if tt.failOn == "confbridge" {
				// the flow keys are taken before the set, and the sessions of the peer call are looked at
				fx.cache.EXPECT().FlowSessionAcquire(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(true, nil)
				fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return([]*interpret.Interpret{}, nil)
				fx.cache.EXPECT().ConfbridgeSetAdd(gomock.Any(), idConfbridge, idSession).Return(boom)
				// everything that was taken is given back
				fx.cache.EXPECT().FlowSessionRelease(gomock.Any(), idOriginCall, idPeerCall, idSession).Return(nil)
				fx.cache.EXPECT().CallSessionRelease(gomock.Any(), idOriginCall, idSession).Return(nil)
			}

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil || !errors.Is(err, boom) {
				t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
			}
		})
	}
}

func Test_Create_dbCreateError(t *testing.T) {
	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
	fx.sequenceUUIDs(idSession)
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
	fc := fx.useFakeCache()

	boom := errors.New("insert failed")
	fx.db.EXPECT().InterpretList(gomock.Any(), gomock.Any(), "", gomock.Any()).Return([]*interpret.Interpret{}, nil)
	fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(boom)

	res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
	if res != nil || !errors.Is(err, boom) {
		t.Fatalf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
	}
	// the keys that were taken are released again
	if _, ok := fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the call key is still held")
	}
	if fc.confbridgeHas(idConfbridge, idSession) {
		t.Errorf("Wrong match. the confbridge set still holds the session")
	}
	if _, ok := fc.flowHolder(idOriginCall, idPeerCall); ok {
		t.Errorf("Wrong match. the flow key is still held")
	}
}

func Test_Create_success(t *testing.T) {
	tests := []struct {
		name string

		opts interpret.Options

		expectGain     float64
		expectProvider string
	}{
		{
			name:       "delete mode",
			opts:       interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Provider: "elevenlabs", PeerVoiceID: "voice-p"},
			expectGain: -10000, expectProvider: "elevenlabs",
		},
		{
			name:           "keep mode with the default attenuation",
			opts:           interpret.Options{Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true},
			expectGain:     -4,
			expectProvider: "piper",
		},
		{
			name:           "keep mode with 20 dB",
			opts:           interpret.Options{Language: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 20},
			expectGain:     -10,
			expectProvider: "piper",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, tt.opts)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != interpret.StatusProgressing || res.ID != idSession {
				t.Fatalf("Wrong match. expect: progressing %s, got: %s %s", idSession, res.Status, res.ID)
			}
			if res.CallID != idOriginCall || res.PeerCallID != idPeerCall || res.TranscribeID != idOriginTr {
				t.Errorf("Wrong match. the call and media ids are not stored: %+v", res)
			}
			if res.SpeakingID != idOriginSpk || res.SpeakingPodID != "pod-a" {
				t.Errorf("Wrong match. the speaking id is not stored: %+v", res)
			}
			if res.TMRotate == nil || !res.TMRotate.Equal(testNow.Add(rotationAge)) {
				t.Errorf("Wrong match. expect: %v, got: %v", testNow.Add(rotationAge), res.TMRotate)
			}

			// one transcribe on the own call in its language, owned by the system customer
			if len(fm.starts) != 1 {
				t.Fatalf("Wrong match. expect: 1 transcribe, got: %d", len(fm.starts))
			}
			if fm.starts[0] != (startRecord{idOriginTr, cucustomer.IDInterpretManager, idOriginCall, "en-US", tmtranscribe.ReferenceTypeCall, tmtranscribe.DirectionIn}) {
				t.Errorf("Wrong match. got: %+v", fm.starts)
			}

			// one speaking on the join leg of the own call, in the language and with the voice the peer hears
			if len(fm.speakings) != 1 {
				t.Fatalf("Wrong match. expect: 1 speaking, got: %d", len(fm.speakings))
			}
			sp := fm.speakings[0]
			if sp.refType != ttsstreaming.ReferenceTypeCallJoin || sp.callID != idOriginCall || sp.language != "es-ES" || sp.voice != tt.opts.PeerVoiceID || sp.provider != tt.expectProvider || sp.direction != ttsstreaming.DirectionOutgoing {
				t.Errorf("Wrong match. got: %+v", sp)
			}

			// the volume of the own call only, set once, after the media exists
			if v := fm.volumeOf(idOriginCall); len(v) != 1 || v[0] != tt.expectGain {
				t.Errorf("Wrong match. expect: [%v], got: %v", tt.expectGain, v)
			}
			if v := fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call must not be touched, got: %v", v)
			}

			// keys: the own call and the confbridge set only
			if v, _ := fc.callHolder(idOriginCall); v != idSession {
				t.Errorf("Wrong match. the call key: %s", v)
			}
			if _, ok := fc.callHolder(idPeerCall); ok {
				t.Errorf("Wrong match. the peer call must not be reserved")
			}
			if !fc.confbridgeHas(idConfbridge, idSession) {
				t.Errorf("Wrong match. the session must be in the confbridge set")
			}
			if v, ok := fc.transcribe(idOriginTr); !ok || v.State != "active" || v.SinceMilli != testNow.UnixMilli() || v.Session != idSession {
				t.Errorf("Wrong match. the transcribe key: %+v", v)
			}

			expectCAS := []string{"initiating->starting:", "starting->progressing:"}
			if got := fdb.casLog(); len(got) != 2 || got[0] != expectCAS[0] || got[1] != expectCAS[1] {
				t.Errorf("Wrong match. expect: %v, got: %v", expectCAS, got)
			}
			if ev := fm.eventList(); len(ev) != 1 || ev[0] != interpret.EventTypeInterpretCreated {
				t.Errorf("Wrong match. expect: [interpret_created], got: %v", ev)
			}
		})
	}
}

// Media isolation (design 3.1): a strict mock request handler that allows media requests for the session
// call only. A request that names the other call (a transcribe, a speaking or a volume) is an unexpected
// call and fails the test. The reads of the structure (call and confbridge get) are allowed on both calls.
func Test_Create_mediaIsolationStrict(t *testing.T) {
	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
	fx.sequenceUUIDs(idSession, idOriginTr)
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
	fx.useFakeDB()
	fx.useFakeCache()
	fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretCreated, gomock.Any())

	fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), idOriginTr, cucustomer.IDInterpretManager, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, nil)
	fx.req.EXPECT().TTSV1SpeakingCreate(gomock.Any(), cucustomer.IDInterpretManager, ttsstreaming.ReferenceTypeCallJoin, idOriginCall, "es-ES", "piper", "", ttsstreaming.DirectionOutgoing).Return(testSpeaking(idOriginSpk, "pod-a"), nil)
	fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, -10000.0).Return(nil)

	res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
	if err != nil || res == nil || res.Status != interpret.StatusProgressing {
		t.Fatalf("Wrong match. got: %v, %v", res, err)
	}
}

// The STT provider of the options is the provider of the transcribe start and is stored on the row;
// the TTS provider goes to the speaking. With no STT provider the start is as it was (empty).
func Test_Create_localProviders(t *testing.T) {
	tests := []struct {
		name string

		sttProvider string
		ttsProvider string

		expectSTT tmtranscribe.Provider
		expectTTS string // provider that the speaking is asked for (an empty provider with an es listener is piper)
	}{
		{"local on both sides", "moonshine", "piper", tmtranscribe.ProviderMoonshine, "piper"},
		{"local stt only", "moonshine", "", tmtranscribe.ProviderMoonshine, "piper"},
		{"cloud stt provider", "aws", "", tmtranscribe.ProviderAWS, "piper"},
		{"nothing set", "", "", tmtranscribe.ProviderEmpty, "piper"},
		{"explicit cloud tts provider is kept", "", "gcp", tmtranscribe.ProviderEmpty, "gcp"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fx.useFakeDB()
			fx.useFakeCache()
			fx.notify.EXPECT().PublishWebhookEvent(gomock.Any(), idCustomer, interpret.EventTypeInterpretCreated, gomock.Any())

			fx.req.EXPECT().TranscribeV1TranscribeStart(gomock.Any(), idOriginTr, cucustomer.IDInterpretManager, uuid.Nil, uuid.Nil, gomock.Any(), idOriginCall, "en-US", gomock.Any(), tt.expectSTT, gomock.Any()).Return(nil, nil)
			fx.req.EXPECT().TTSV1SpeakingCreate(gomock.Any(), cucustomer.IDInterpretManager, ttsstreaming.ReferenceTypeCallJoin, idOriginCall, "es-ES", tt.expectTTS, "", ttsstreaming.DirectionOutgoing).Return(testSpeaking(idOriginSpk, "pod-a"), nil)
			fx.req.EXPECT().CallV1CallVolumeSet(gomock.Any(), idOriginCall, -10000.0).Return(nil)

			opts := testOpts
			opts.STTProvider = tt.sttProvider
			opts.Provider = tt.ttsProvider

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
			if err != nil || res == nil || res.Status != interpret.StatusProgressing {
				t.Fatalf("Wrong match. got: %v, %v", res, err)
			}
			if res.STTProvider != tt.sttProvider || res.Provider != tt.ttsProvider {
				t.Errorf("Wrong match. expect the row to keep the providers: %q %q, got: %q %q", tt.sttProvider, tt.ttsProvider, res.STTProvider, res.Provider)
			}
		})
	}
}

func Test_Create_startFailures(t *testing.T) {
	boom := errors.New("provider down")

	tests := []struct {
		name string

		setup func(fm *fakeMedia)

		expectVolumeCalls int // the calls that set an attenuation (not the restore to 0)
	}{
		{
			name:  "transcribe fails",
			setup: func(fm *fakeMedia) { fm.startErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name:  "speaking fails",
			setup: func(fm *fakeMedia) { fm.speakingErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name: "volume fails closed",
			setup: func(fm *fakeMedia) {
				fm.volumeErr = func(_ uuid.UUID, gain float64) error { return errIf(gain != 0, boom) }
			},
			expectVolumeCalls: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			tt.setup(fm)

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertErr(t, err, cerrors.StatusUnavailable, "START_FAILED")

			row := fdb.get(idSession)
			if row.Status != interpret.StatusFailed || row.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", row.Status, row.EndReason)
			}
			if row.ErrorMessage == "" || row.ErrorMessage == boom.Error() {
				t.Errorf("Wrong match. the stored message must be set and must not hold the cause, got: %q", row.ErrorMessage)
			}
			if _, ok := fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the keys must be released")
			}
			if fc.confbridgeHas(idConfbridge, idSession) {
				t.Errorf("Wrong match. the confbridge set must be released")
			}
			// the original audio of the own call is restored, the peer call is never touched
			if v := fm.volumeOf(idOriginCall); len(v) == 0 || v[len(v)-1] != 0 {
				t.Errorf("Wrong match. the volume must end restored, got: %v", v)
			}
			if v := fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call must never be touched, got: %v", v)
			}
			if tt.expectVolumeCalls == 0 && fm.countVolume() != 1 {
				t.Errorf("Wrong match. no attenuation may be set before the media exists, got: %d volume calls", fm.countVolume())
			}
			if ev := fm.eventList(); len(ev) != 1 || ev[0] != interpret.EventTypeInterpretEnded {
				t.Errorf("Wrong match. expect: [interpret_ended], got: %v", ev)
			}
		})
	}
}

func errIf(cond bool, err error) error {
	if cond {
		return err
	}

	return nil
}

// The session is stopped while the media is being created: the winner of the start must clean up
// instead of attenuating the audio of a session that is over.
func Test_Create_endedDuringStart(t *testing.T) {
	tests := []struct {
		name string

		// where the stop happens
		hook func(fdb *fakeDB, fm *fakeMedia)

		expectAttenuation bool
	}{
		{
			name: "before the fence",
			hook: func(fdb *fakeDB, fm *fakeMedia) {
				fm.speakingErr = func(n int) error {
					if n == 0 {
						fdb.mutate(idSession, func(r *interpret.Interpret) {
							r.Status = interpret.StatusEnding
							r.EndReason = interpret.EndReasonAPIStop
						})
					}
					return nil
				}
			},
		},
		{
			name: "after the volume",
			hook: func(fdb *fakeDB, fm *fakeMedia) {
				fm.onVolume = func(_ uuid.UUID, gain float64) {
					if gain != 0 {
						fdb.mutate(idSession, func(r *interpret.Interpret) {
							r.Status = interpret.StatusEnding
							r.EndReason = interpret.EndReasonAPIStop
						})
					}
				}
			},
			expectAttenuation: true,
		},
		{
			// the end finished completely (and restored the volume) before the start set the attenuation
			name: "ended completely after the volume",
			hook: func(fdb *fakeDB, fm *fakeMedia) {
				fm.onVolume = func(_ uuid.UUID, gain float64) {
					if gain != 0 {
						fdb.mutate(idSession, func(r *interpret.Interpret) {
							r.Status = interpret.StatusEnded
							r.EndReason = interpret.EndReasonAPIStop
						})
					}
				}
			},
			expectAttenuation: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			tt.hook(fdb, fm)

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertErr(t, err, cerrors.StatusUnavailable, "START_FAILED")

			row := fdb.get(idSession)
			if row.Status != interpret.StatusEnded || row.EndReason != interpret.EndReasonAPIStop {
				t.Errorf("Wrong match. expect: ended/api_stop, got: %s/%s", row.Status, row.EndReason)
			}
			v := fm.volumeOf(idOriginCall)
			if len(v) == 0 || v[len(v)-1] != 0 {
				t.Errorf("Wrong match. the volume must end restored, got: %v", v)
			}
			if !tt.expectAttenuation && len(v) != 1 {
				t.Errorf("Wrong match. no attenuation may be set after the end, got: %v", v)
			}
			if v := fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call must never be touched, got: %v", v)
			}
			if _, ok := fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the keys must be released")
			}
			if len(fm.stoppedTr) != 1 || len(fm.deletedSpk) != 1 {
				t.Errorf("Wrong match. the media must be cleaned up. transcribes: %v, speakings: %v", fm.stoppedTr, fm.deletedSpk)
			}
		})
	}
}

func Test_tryPromote(t *testing.T) {
	t.Run("get error", func(t *testing.T) {
		fx := newFixture(t)
		boom := errors.New("get failed")
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("not initiating is returned unchanged", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusProgressing)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res != row {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("a row without a call is not promoted", func(t *testing.T) {
		// strict mocks: no call lookup for a row that waits to be bound
		fx := newFixture(t)
		row := testUnboundRow(idSession)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res != row {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("confbridge of the call changed", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusInitiating)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		cb := cbPair()
		cb.ID = tid(77)
		o := mkCall(idOriginCall, cmcall.StatusProgressing)
		o.ConfbridgeID = cb.ID
		fx.stubPair(o, mkCall(idPeerCall, cmcall.StatusProgressing), cb)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res != row {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("a row whose peer call is not the other call of the connect stays initiating", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusInitiating)
		row.PeerCallID = tid(78)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res != row {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("the peer call of an origin row is set at the promotion", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusInitiating)
		row.PeerCallID = uuid.Nil
		fdb := fx.useFakeDB(row)
		fx.useFakeCache()
		fx.useFakeMedia()
		fx.sequenceUUIDs(idOriginTr)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res.Status != interpret.StatusProgressing || res.PeerCallID != idPeerCall {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if got := fdb.get(idSession); got.PeerCallID != idPeerCall {
			t.Errorf("Wrong match. the peer call is stored: %s", got.PeerCallID)
		}
	})

	t.Run("a peer row keeps the peer call it was created with", func(t *testing.T) {
		fx := newFixture(t)
		row := testUnboundRow(idSession)
		row.CallID = idPeerCall // bound
		fdb := fx.useFakeDB(row)
		fx.useFakeCache()
		fx.useFakeMedia()
		fx.sequenceUUIDs(idPeerTr)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res.Status != interpret.StatusProgressing {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if got := fdb.get(idSession); got.PeerCallID != idOriginCall || got.CallID != idPeerCall {
			t.Errorf("Wrong match. call: %s, peer call: %s", got.CallID, got.PeerCallID)
		}
	})

	t.Run("a call that cannot be read is a transient failure", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusInitiating), nil)
		boom := errors.New("rpc timeout")
		fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(nil, boom)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("lost the initiating to starting race", func(t *testing.T) {
		fx := newFixture(t)
		row := testRow(interpret.StatusInitiating)
		gomock.InOrder(
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(row, nil),
			fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusStarting), nil),
		)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, []interpret.Status{interpret.StatusInitiating}, interpret.StatusStarting, interpret.EndReasonNone, gomock.Any()).Return(false, nil)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res.Status != interpret.StatusStarting {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("cas error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusInitiating), nil)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		boom := errors.New("cas failed")
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusStarting, gomock.Any(), gomock.Any()).Return(false, boom)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("a call that is gone ends the row with start_failed", func(t *testing.T) {
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRow(interpret.StatusInitiating))
		fc := fx.useFakeCache()
		fc.preload(idOriginCall, idSession)
		fx.useFakeMedia()
		fx.stubPair(nil, nil, nil)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil || res.Status != interpret.StatusFailed || res.EndReason != interpret.EndReasonStartFailed {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
		_ = fdb
	})

	t.Run("concurrent promotions start the media once", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idOriginTr)
		fdb := fx.useFakeDB(testRow(interpret.StatusInitiating))
		fc := fx.useFakeCache()
		fm := fx.useFakeMedia()
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fc.preload(idOriginCall, idSession)
		fc.preloadConfbridge(idConfbridge, idSession)

		done := make(chan struct{}, 2)
		for i := 0; i < 2; i++ {
			go func() {
				_, _ = fx.h.tryPromote(context.Background(), idSession)
				done <- struct{}{}
			}()
		}
		<-done
		<-done

		if len(fm.starts) != 1 {
			t.Errorf("Wrong match. expect: 1 transcribe (one promotion), got: %d", len(fm.starts))
		}
		if got := fdb.get(idSession); got.Status != interpret.StatusProgressing {
			t.Errorf("Wrong match. got: %s", got.Status)
		}
	})
}

// The language pair of two sessions is not validated against each other: both run as configured and a
// warning records the mismatch at the promotion.
func Test_warnPairMismatch(t *testing.T) {
	other := tid(120)

	tests := []struct {
		name string

		otherRow *interpret.Interpret
		holder   uuid.UUID
		holdErr  error

		expectWarn bool
	}{
		{name: "matching pair", otherRow: &interpret.Interpret{Language: "es-ES", PeerLanguage: "en-US"}, holder: other},
		{name: "the other session expects another language", otherRow: &interpret.Interpret{Language: "ja-JP", PeerLanguage: "en-US"}, holder: other, expectWarn: true},
		{name: "the other session speaks to another language", otherRow: &interpret.Interpret{Language: "es-ES", PeerLanguage: "ja-JP"}, holder: other, expectWarn: true},
		{name: "no session on the other call", holdErr: errors.New("not found")},
		{name: "the holder is this very session", holder: idSession},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureLog(t)
			fx := newFixture(t)
			row := testRow(interpret.StatusStarting) // en-US to es-ES
			fx.cache.EXPECT().CallSessionGet(gomock.Any(), idPeerCall).Return(tt.holder, tt.holdErr)
			if tt.otherRow != nil {
				tt.otherRow.ID = other
				fx.db.EXPECT().InterpretGet(gomock.Any(), other).Return(tt.otherRow, nil)
			}

			fx.h.warnPairMismatch(context.Background(), row)
			if got := logs.has(logrus.WarnLevel, "does not match"); got != tt.expectWarn {
				t.Errorf("Wrong match. expect warning: %v, got: %v", tt.expectWarn, got)
			}
		})
	}

	t.Run("the row of the other session cannot be read", func(t *testing.T) {
		fx := newFixture(t)
		fx.cache.EXPECT().CallSessionGet(gomock.Any(), idPeerCall).Return(other, nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), other).Return(nil, errors.New("db down"))
		fx.h.warnPairMismatch(context.Background(), testRow(interpret.StatusStarting))
	})
}

// Every step of the start that can fail ends the session with start_failed and cleans up.
func Test_start_stepFailures(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name string

		setup func(fdb *fakeDB, fc *fakeCache)

		expectDeletedSpeakings int
	}{
		{
			name:  "media id cannot be saved",
			setup: func(fdb *fakeDB, fc *fakeCache) { fdb.updateErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name:  "transcribe key cannot be saved",
			setup: func(fdb *fakeDB, fc *fakeCache) { fc.setErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			// the speaking exists but is not recorded: it is removed on the spot, the cleanup cannot find it
			name:                   "speaking id cannot be saved",
			setup:                  func(fdb *fakeDB, fc *fakeCache) { fdb.updateErr = func(n int) error { return errIf(n == 1, boom) } },
			expectDeletedSpeakings: 1,
		},
		{
			name:  "fence read fails",
			setup: func(fdb *fakeDB, fc *fakeCache) { fdb.getErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name: "move to progressing fails",
			setup: func(fdb *fakeDB, fc *fakeCache) {
				fdb.casErr = func(to interpret.Status) error { return errIf(to == interpret.StatusProgressing, boom) }
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idOriginTr)
			row := testRow(interpret.StatusStarting)
			fdb := fx.useFakeDB(row)
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			tt.setup(fdb, fc)

			res, err := fx.h.start(context.Background(), row)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != interpret.StatusFailed || res.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", res.Status, res.EndReason)
			}
			if tt.expectDeletedSpeakings > 0 && len(fm.deletedSpk) < tt.expectDeletedSpeakings {
				t.Errorf("Wrong match. the unrecorded speaking must be deleted, got: %v", fm.deletedSpk)
			}
			if v := fm.volumeOf(idOriginCall); len(v) == 0 || v[len(v)-1] != 0 {
				t.Errorf("Wrong match. the volume must end restored after a failed start, got: %v", v)
			}
			if v := fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call must never be touched, got: %v", v)
			}
		})
	}
}

// the failed start of the cleanup read itself failing returns the error to the caller
func Test_failStart_endError(t *testing.T) {
	fx := newFixture(t)
	boom := errors.New("cas failed")
	fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusEnding, interpret.EndReasonStartFailed, gomock.Any()).Return(false, boom)

	res, err := fx.h.failStart(context.Background(), idSession, "x", errors.New("cause"))
	if res != nil || !errors.Is(err, boom) {
		t.Errorf("Wrong match. got: %v, %v", res, err)
	}
}

// A failed lookup of the calls is a transient failure of the call-manager, not a call that is gone.
func Test_resolveCall_transientLookupFailure(t *testing.T) {
	fx := newFixture(t)
	fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(nil, errors.New("rpc timeout"))

	_, _, err := fx.h.resolveCall(context.Background(), idCustomer, idOriginCall)
	if err == nil || isNotFound(err) {
		t.Errorf("Wrong match. expect: an error that is not a not found, got: %v", err)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}

	return false
}

// A failed promotion must not leave a session behind that is initiating with its keys held: the caller
// is told that the start failed, so the row is ended and the reserved keys are released.
func Test_Create_promoteError_endsTheSession(t *testing.T) {
	fx := newFixture(t)
	fx.sequenceUUIDs(idSession, idOriginTr)
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
	fdb := fx.useFakeDB()
	fc := fx.useFakeCache()
	fm := fx.useFakeMedia()

	fx.req.EXPECT().CallV1CallGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*cmcall.Call, error) {
		return mkCall(id, cmcall.StatusProgressing), nil
	}).AnyTimes()
	// the read of the resolution in Create succeeds, the one of the promotion fails
	var reads int
	fx.req.EXPECT().CallV1ConfbridgeGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*cmconfbridge.Confbridge, error) {
		reads++
		if reads > 1 {
			return nil, errors.New("rpc timeout")
		}
		return cbPair(), nil
	}).AnyTimes()

	res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
	if res != nil || err == nil {
		t.Fatalf("Wrong match. expect: nil and an error, got: %v, %v", res, err)
	}

	row := fdb.get(idSession)
	if row.Status != interpret.StatusFailed && row.Status != interpret.StatusEnded {
		t.Errorf("Wrong match. the session must be over, got: %s", row.Status)
	}
	if row.EndReason != interpret.EndReasonStartFailed {
		t.Errorf("Wrong match. expect: start_failed, got: %s", row.EndReason)
	}
	if _, ok := fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the call key must be released")
	}
	if fc.confbridgeHas(idConfbridge, idSession) {
		t.Errorf("Wrong match. the confbridge set must be released")
	}
	if len(fm.starts) != 0 {
		t.Errorf("Wrong match. no media may start")
	}
}
