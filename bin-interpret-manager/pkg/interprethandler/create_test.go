package interprethandler

import (
	"context"
	"errors"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cerrors "monorepo/bin-common-handler/models/errors"
	cucustomer "monorepo/bin-customer-manager/models/customer"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

var testOpts = interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES"}

func Test_Create_validation(t *testing.T) {
	tests := []struct {
		name string

		keyOK bool
		opts  interpret.Options

		expectStatus cerrors.Status
		expectReason string
	}{
		{"key not configured", false, testOpts, cerrors.StatusUnavailable, "TRANSLATE_NOT_CONFIGURED"},
		{"unsupported origin language", true, interpret.Options{OriginLanguage: "xx", PeerLanguage: "es-ES"}, cerrors.StatusInvalidArgument, "INVALID_LANGUAGE"},
		{"unsupported peer language", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "xx"}, cerrors.StatusInvalidArgument, "INVALID_LANGUAGE"},
		{"same language", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "en-US"}, cerrors.StatusInvalidArgument, "SAME_LANGUAGE"},
		{"unsupported provider", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", Provider: "x"}, cerrors.StatusInvalidArgument, "INVALID_PROVIDER"},
		{"bad voice", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", PeerVoiceID: "a b"}, cerrors.StatusInvalidArgument, "INVALID_VOICE"},
		{"attenuation too low", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 5}, cerrors.StatusInvalidArgument, "INVALID_ATTENUATION"},
		{"attenuation too high", true, interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 41}, cerrors.StatusInvalidArgument, "INVALID_ATTENUATION"},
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

func Test_Create_resolvePair(t *testing.T) {
	otherCustomer := tid(99)

	tests := []struct {
		name string

		setup func(fx *fixture)

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			name: "origin call not found",
			setup: func(fx *fixture) {
				fx.stubPair(nil, nil, nil)
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CALL_NOT_FOUND",
		},
		{
			name: "origin call of another customer",
			setup: func(fx *fixture) {
				c := mkCall(idOriginCall, cmcall.StatusProgressing)
				c.CustomerID = otherCustomer
				fx.stubPair(c, nil, nil)
			},
			expectStatus: cerrors.StatusNotFound, expectReason: "CALL_NOT_FOUND",
		},
		{
			name: "origin call not progressing",
			setup: func(fx *fixture) {
				fx.stubPair(mkCall(idOriginCall, cmcall.StatusRinging), nil, nil)
			},
			expectStatus: cerrors.StatusFailedPrecondition, expectReason: "CALL_NOT_READY",
		},
		{
			name: "origin call without confbridge",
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
			name: "origin call is not among the joined calls",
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
			// strict mocks for the database and the cache: nothing is reserved before the pair is valid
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
}

func Test_Create_alreadyExists(t *testing.T) {
	tests := []struct {
		name string

		preloadOrigin     bool
		preloadPeer       bool
		preloadConfbridge bool
	}{
		{name: "origin call has a session", preloadOrigin: true},
		{name: "peer call has a session", preloadPeer: true},
		{name: "confbridge has a session", preloadConfbridge: true},
	}

	other := tid(60)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fc := fx.useFakeCache()
			if tt.preloadOrigin {
				fc.preload(idOriginCall, other)
			}
			if tt.preloadPeer {
				fc.preload(idPeerCall, other)
			}
			if tt.preloadConfbridge {
				fc.preloadConfbridge(idConfbridge, other)
			}

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertErr(t, err, cerrors.StatusAlreadyExists, "ALREADY_INTERPRETING")

			// what this attempt reserved is given back, what the other session holds stays
			if tt.preloadOrigin {
				if v, _ := fc.callHolder(idOriginCall); v != other {
					t.Errorf("Wrong match. the key of the other session must stay, got: %s", v)
				}
			} else if _, ok := fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the origin call key must be released")
			}
			if tt.preloadPeer {
				if v, _ := fc.callHolder(idPeerCall); v != other {
					t.Errorf("Wrong match. the key of the other session must stay, got: %s", v)
				}
			} else if _, ok := fc.callHolder(idPeerCall); ok {
				t.Errorf("Wrong match. the peer call key must be released")
			}
			if tt.preloadConfbridge {
				if v, _ := fc.confbridgeHolder(idConfbridge); v != other {
					t.Errorf("Wrong match. the key of the other session must stay, got: %s", v)
				}
			} else if _, ok := fc.confbridgeHolder(idConfbridge); ok {
				t.Errorf("Wrong match. the confbridge key must be released")
			}
		})
	}
}

func Test_Create_reserveErrors(t *testing.T) {
	tests := []struct {
		name string

		failOn string
	}{
		{"origin acquire error", "origin"},
		{"peer acquire error", "peer"},
		{"confbridge acquire error", "confbridge"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)

			boom := errors.New("redis down")
			fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, _ uuid.UUID) (bool, error) {
				if (tt.failOn == "origin" && id == idOriginCall) || (tt.failOn == "peer" && id == idPeerCall) {
					return false, boom
				}
				return true, nil
			}).AnyTimes()
			fx.cache.EXPECT().ConfbridgeSessionAcquire(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, _ uuid.UUID, _ uuid.UUID) (bool, error) {
				if tt.failOn == "confbridge" {
					return false, boom
				}
				return true, nil
			}).AnyTimes()
			fx.cache.EXPECT().CallSessionRelease(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			fx.cache.EXPECT().ConfbridgeSessionRelease(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
			fx.cache.EXPECT().FailReset(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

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
	fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(boom)

	res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, testOpts)
	if res != nil || !errors.Is(err, boom) {
		t.Fatalf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
	}
	// the keys that were taken are released again
	if _, ok := fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the origin call key is still held")
	}
	if _, ok := fc.callHolder(idPeerCall); ok {
		t.Errorf("Wrong match. the peer call key is still held")
	}
	if _, ok := fc.confbridgeHolder(idConfbridge); ok {
		t.Errorf("Wrong match. the confbridge key is still held")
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
			opts:       interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", Provider: "elevenlabs", OriginVoiceID: "voice-o", PeerVoiceID: "voice-p"},
			expectGain: -10000, expectProvider: "elevenlabs",
		},
		{
			name:       "keep mode with the default attenuation",
			opts:       interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true},
			expectGain: -4,
		},
		{
			name:       "keep mode with 20 dB",
			opts:       interpret.Options{OriginLanguage: "en-US", PeerLanguage: "es-ES", KeepOriginalAudio: true, OriginalAttenuationDB: 20},
			expectGain: -10,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr, idPeerTr)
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
			if res.PeerCallID != idPeerCall || res.OriginTranscribeID != idOriginTr || res.PeerTranscribeID != idPeerTr {
				t.Errorf("Wrong match. the media ids are not stored: %+v", res)
			}
			if res.OriginSpeakingID != idOriginSpk || res.PeerSpeakingID != idPeerSpk || res.OriginSpeakingPod != "pod-a" || res.PeerSpeakingPod != "pod-b" {
				t.Errorf("Wrong match. the speaking ids are not stored: %+v", res)
			}
			if res.TMRotate == nil || !res.TMRotate.Equal(testNow.Add(rotationAge)) {
				t.Errorf("Wrong match. expect: %v, got: %v", testNow.Add(rotationAge), res.TMRotate)
			}

			// one transcribe per call in the language of that call, owned by the system customer
			if len(fm.starts) != 2 {
				t.Fatalf("Wrong match. expect: 2 transcribes, got: %d", len(fm.starts))
			}
			if fm.starts[0] != (startRecord{idOriginTr, cucustomer.IDInterpretManager, idOriginCall, "en-US"}) ||
				fm.starts[1] != (startRecord{idPeerTr, cucustomer.IDInterpretManager, idPeerCall, "es-ES"}) {
				t.Errorf("Wrong match. got: %+v", fm.starts)
			}

			// one speaking per listener call, in the language of that call, with its own voice
			if len(fm.speakings) != 2 {
				t.Fatalf("Wrong match. expect: 2 speakings, got: %d", len(fm.speakings))
			}
			if fm.speakings[0].callID != idOriginCall || fm.speakings[0].language != "en-US" || fm.speakings[0].voice != tt.opts.OriginVoiceID || fm.speakings[0].provider != tt.expectProvider {
				t.Errorf("Wrong match. got: %+v", fm.speakings[0])
			}
			if fm.speakings[1].callID != idPeerCall || fm.speakings[1].language != "es-ES" || fm.speakings[1].voice != tt.opts.PeerVoiceID {
				t.Errorf("Wrong match. got: %+v", fm.speakings[1])
			}

			// the volume of both speaker calls, set once, after the media exists
			for _, callID := range []uuid.UUID{idOriginCall, idPeerCall} {
				if v := fm.volumeOf(callID); len(v) != 1 || v[0] != tt.expectGain {
					t.Errorf("Wrong match. expect: [%v], got: %v", tt.expectGain, v)
				}
			}

			// keys
			if v, _ := fc.callHolder(idOriginCall); v != idSession {
				t.Errorf("Wrong match. the origin call key: %s", v)
			}
			if v, _ := fc.callHolder(idPeerCall); v != idSession {
				t.Errorf("Wrong match. the peer call key: %s", v)
			}
			if v, ok := fc.transcribe(idOriginTr); !ok || v.Side != interpret.SideOrigin || v.State != "active" || v.SinceMilli != testNow.UnixMilli() {
				t.Errorf("Wrong match. the origin transcribe key: %+v", v)
			}
			if v, ok := fc.transcribe(idPeerTr); !ok || v.Side != interpret.SidePeer {
				t.Errorf("Wrong match. the peer transcribe key: %+v", v)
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

func Test_Create_startFailures(t *testing.T) {
	boom := errors.New("provider down")

	tests := []struct {
		name string

		setup func(fm *fakeMedia)

		expectVolumeCalls int // the calls that set an attenuation (not the restore to 0)
	}{
		{
			name:  "origin transcribe fails",
			setup: func(fm *fakeMedia) { fm.startErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name:  "peer transcribe fails",
			setup: func(fm *fakeMedia) { fm.startErr = func(n int) error { return errIf(n == 1, boom) } },
		},
		{
			name:  "origin speaking fails",
			setup: func(fm *fakeMedia) { fm.speakingErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name:  "peer speaking fails",
			setup: func(fm *fakeMedia) { fm.speakingErr = func(n int) error { return errIf(n == 1, boom) } },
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
			fx.sequenceUUIDs(idSession, idOriginTr, idPeerTr)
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
			if _, ok := fc.confbridgeHolder(idConfbridge); ok {
				t.Errorf("Wrong match. the confbridge key must be released")
			}
			// the original audio is restored on both calls
			for _, callID := range []uuid.UUID{idOriginCall, idPeerCall} {
				v := fm.volumeOf(callID)
				if len(v) == 0 || v[len(v)-1] != 0 {
					t.Errorf("Wrong match. the volume must end restored, got: %v", v)
				}
			}
			if tt.expectVolumeCalls == 0 && fm.countVolume() != 2 {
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
					if n == 1 {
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
			fx.sequenceUUIDs(idSession, idOriginTr, idPeerTr)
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
			for _, callID := range []uuid.UUID{idOriginCall, idPeerCall} {
				v := fm.volumeOf(callID)
				if len(v) == 0 || v[len(v)-1] != 0 {
					t.Errorf("Wrong match. the volume must end restored, got: %v", v)
				}
				if !tt.expectAttenuation && len(v) != 1 {
					t.Errorf("Wrong match. no attenuation may be set after the end, got: %v", v)
				}
			}
			if _, ok := fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the keys must be released")
			}
			if len(fm.stoppedTr) != 2 || len(fm.deletedSpk) != 2 {
				t.Errorf("Wrong match. the media must be cleaned up. transcribes: %v, speakings: %v", fm.stoppedTr, fm.deletedSpk)
			}
		})
	}
}

func Test_CreateForConfbridge_failedSession(t *testing.T) {
	bad := interpret.Options{OriginLanguage: "en-US", PeerLanguage: "en-US", KeepOriginalAudio: true, OriginalAttenuationDB: 99, Provider: "elevenlabs"}

	tests := []struct {
		name string

		keyOK bool
		opts  interpret.Options
		setup func(fx *fixture, fc *fakeCache)

		expectInMessage string
	}{
		{
			name: "invalid options", keyOK: true, opts: bad,
			setup:           func(fx *fixture, fc *fakeCache) {},
			expectInMessage: "different",
		},
		{
			name: "translation key missing", keyOK: false, opts: testOpts,
			setup:           func(fx *fixture, fc *fakeCache) {},
			expectInMessage: "not configured",
		},
		{
			name: "limit reached", keyOK: true, opts: testOpts,
			setup: func(fx *fixture, fc *fakeCache) {
				fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(10, nil)
			},
			expectInMessage: "limit",
		},
		{
			name: "limit count fails", keyOK: true, opts: testOpts,
			setup: func(fx *fixture, fc *fakeCache) {
				fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, errors.New("db down"))
			},
			expectInMessage: "could not count",
		},
		{
			name: "confbridge already has a session", keyOK: true, opts: testOpts,
			setup: func(fx *fixture, fc *fakeCache) {
				fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
				fc.preloadConfbridge(idConfbridge, tid(70))
			},
			expectInMessage: "confbridge already has",
		},
		{
			name: "origin call already has a session", keyOK: true, opts: testOpts,
			setup: func(fx *fixture, fc *fakeCache) {
				fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
				fc.preload(idOriginCall, tid(70))
			},
			expectInMessage: "call already has",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.h.keyConfigured = func() bool { return tt.keyOK }
			fx.sequenceUUIDs(idSession)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
			tt.setup(fx, fc)

			res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.opts)
			if err != nil {
				t.Fatalf("Wrong match. a validation problem must never fail the connect, got: %v", err)
			}
			if res.Status != interpret.StatusFailed || res.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", res.Status, res.EndReason)
			}
			if res.ErrorMessage == "" || !contains(res.ErrorMessage, tt.expectInMessage) {
				t.Errorf("Wrong match. expect message with %q, got: %q", tt.expectInMessage, res.ErrorMessage)
			}
			// what the caller asked for is kept for the report
			if res.OriginLanguage != tt.opts.OriginLanguage || res.PeerLanguage != tt.opts.PeerLanguage || res.OriginalAttenuationDB != tt.opts.OriginalAttenuationDB || res.Provider != tt.opts.Provider {
				t.Errorf("Wrong match. the requested options are not kept: %+v", res)
			}
			if res.TMEnd == nil || !res.TMEnd.Equal(testNow) {
				t.Errorf("Wrong match. tm_end: %v", res.TMEnd)
			}
			if ev := fm.eventList(); len(ev) != 1 || ev[0] != interpret.EventTypeInterpretEnded {
				t.Errorf("Wrong match. expect: [interpret_ended], got: %v", ev)
			}
			if got := fdb.get(idSession); got.Status != interpret.StatusFailed {
				t.Errorf("Wrong match. stored: %s", got.Status)
			}
		})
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

func Test_CreateForConfbridge_dbErrors(t *testing.T) {
	t.Run("create error", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		fx.useFakeCache()
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		boom := errors.New("insert failed")
		fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(boom)

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, testOpts)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
	})

	t.Run("failed row create error", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm)
		boom := errors.New("insert failed")
		fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(boom)

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, interpret.Options{})
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
	})

	t.Run("failed row get error", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm)
		boom := errors.New("get failed")
		fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, boom)

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, interpret.Options{})
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
	})
}

func Test_CreateForConfbridge_initiatingAndPromote(t *testing.T) {
	tests := []struct {
		name string

		origin *cmcall.Call
		peer   *cmcall.Call

		expectStatus  interpret.Status
		expectReason  interpret.EndReason
		expectEvents  []string
		expectKeyHeld bool
	}{
		{
			name:   "origin still ringing stays initiating",
			origin: mkCall(idOriginCall, cmcall.StatusRinging), peer: mkCall(idPeerCall, cmcall.StatusRinging),
			expectStatus: interpret.StatusInitiating, expectKeyHeld: true,
		},
		{
			name:   "peer not answered yet stays initiating",
			origin: mkCall(idOriginCall, cmcall.StatusProgressing), peer: mkCall(idPeerCall, cmcall.StatusRinging),
			expectStatus: interpret.StatusInitiating, expectKeyHeld: true,
		},
		{
			name:   "both answered already is promoted right away",
			origin: mkCall(idOriginCall, cmcall.StatusProgressing), peer: mkCall(idPeerCall, cmcall.StatusProgressing),
			expectStatus: interpret.StatusProgressing, expectEvents: []string{interpret.EventTypeInterpretCreated}, expectKeyHeld: true,
		},
		{
			name:   "origin call is gone ends with start_failed",
			origin: nil, peer: nil,
			expectStatus: interpret.StatusFailed, expectReason: interpret.EndReasonStartFailed, expectEvents: []string{interpret.EventTypeInterpretEnded},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession, idOriginTr, idPeerTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fdb := fx.useFakeDB()
			fc := fx.useFakeCache()
			fm := fx.useFakeMedia()
			fx.stubPair(tt.origin, tt.peer, cbPair())

			res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, testOpts)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != tt.expectStatus || res.EndReason != tt.expectReason {
				t.Errorf("Wrong match. expect: %s/%s, got: %s/%s", tt.expectStatus, tt.expectReason, res.Status, res.EndReason)
			}
			if got := fm.eventList(); len(got) != len(tt.expectEvents) || (len(got) > 0 && got[0] != tt.expectEvents[0]) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectEvents, got)
			}
			v, ok := fc.confbridgeHolder(idConfbridge)
			if ok != tt.expectKeyHeld || (ok && v != idSession) {
				t.Errorf("Wrong match. confbridge key held: %v (%s), expect: %v", ok, v, tt.expectKeyHeld)
			}
			// only the origin call is reserved at creation. the peer is taken when the session is promoted.
			_, peerHeld := fc.callHolder(idPeerCall)
			if peerHeld != (tt.expectStatus == interpret.StatusProgressing) {
				t.Errorf("Wrong match. peer key held: %v, status: %s", peerHeld, tt.expectStatus)
			}
			_ = fdb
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

	t.Run("confbridge of the origin call changed", func(t *testing.T) {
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

	t.Run("peer call belongs to another session", func(t *testing.T) {
		fx := newFixture(t)
		fdb := fx.useFakeDB(testRow(interpret.StatusInitiating))
		fc := fx.useFakeCache()
		fm := fx.useFakeMedia()
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		fc.preload(idOriginCall, idSession)
		fc.preloadConfbridge(idConfbridge, idSession)
		fc.preload(idPeerCall, tid(70))

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if res.Status != interpret.StatusFailed || res.EndReason != interpret.EndReasonStartFailed {
			t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", res.Status, res.EndReason)
		}
		if v, _ := fc.callHolder(idPeerCall); v != tid(70) {
			t.Errorf("Wrong match. the key of the other session must stay, got: %s", v)
		}
		if len(fm.starts) != 0 {
			t.Errorf("Wrong match. no media may be started, got: %d", len(fm.starts))
		}
		_ = fdb
	})

	t.Run("peer acquire error", func(t *testing.T) {
		fx := newFixture(t)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(testRow(interpret.StatusInitiating), nil)
		fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
		boom := errors.New("redis down")
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idPeerCall, idSession).Return(false, boom)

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
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idPeerCall, idSession).Return(true, nil)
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
		fx.cache.EXPECT().CallSessionAcquire(gomock.Any(), idPeerCall, idSession).Return(true, nil)
		boom := errors.New("cas failed")
		fx.db.EXPECT().InterpretStatusCAS(gomock.Any(), idSession, gomock.Any(), interpret.StatusStarting, gomock.Any(), gomock.Any()).Return(false, boom)

		res, err := fx.h.tryPromote(context.Background(), idSession)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. got: %v, %v", res, err)
		}
	})

	t.Run("concurrent promotions start the media once", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idOriginTr, idPeerTr)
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

		if len(fm.starts) != 2 {
			t.Errorf("Wrong match. expect: 2 transcribes (one promotion), got: %d", len(fm.starts))
		}
		if got := fdb.get(idSession); got.Status != interpret.StatusProgressing {
			t.Errorf("Wrong match. got: %s", got.Status)
		}
	})
}

var _ = cmconfbridge.TypeConnect

// Every step of the start that can fail ends the session with start_failed and cleans up.
func Test_start_stepFailures(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name string

		setup func(fdb *fakeDB, fc *fakeCache)

		expectDeletedSpeakings int
	}{
		{
			name:  "media ids cannot be saved",
			setup: func(fdb *fakeDB, fc *fakeCache) { fdb.updateErr = func(n int) error { return errIf(n == 0, boom) } },
		},
		{
			name:  "transcribe key cannot be saved",
			setup: func(fdb *fakeDB, fc *fakeCache) { fc.setErr = func(n int) error { return errIf(n == 1, boom) } },
		},
		{
			// the speaking exists but is not recorded: it is removed on the spot, the cleanup cannot find it
			name:                   "speaking ids cannot be saved",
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
			fx.sequenceUUIDs(idOriginTr, idPeerTr)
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
			for _, callID := range []uuid.UUID{idOriginCall, idPeerCall} {
				if v := fm.volumeOf(callID); len(v) == 0 || v[len(v)-1] != 0 {
					t.Errorf("Wrong match. the volume must end restored after a failed start, got: %v", v)
				}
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
func Test_resolvePair_transientLookupFailure(t *testing.T) {
	fx := newFixture(t)
	fx.req.EXPECT().CallV1CallGet(gomock.Any(), idOriginCall).Return(nil, errors.New("rpc timeout"))

	_, _, err := fx.h.resolvePair(context.Background(), idCustomer, idOriginCall)
	if err == nil || isNotFound(err) {
		t.Errorf("Wrong match. expect: an error that is not a not found, got: %v", err)
	}
}
