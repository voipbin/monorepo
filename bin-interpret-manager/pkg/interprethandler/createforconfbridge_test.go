package interprethandler

import (
	"context"
	"errors"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

var (
	idPeerSession = tid(130) // the row of the peer side of a connect
	optsOrigin    = interpret.Options{Language: "en-US", PeerLanguage: "es-ES", PeerVoiceID: "voice-es"}
	optsPeer      = interpret.Options{Language: "es-ES", PeerLanguage: "en-US", PeerVoiceID: "voice-en"}
)

// rowOf returns the created row with the id from the list.
func rowOf(t *testing.T, rows []*interpret.Interpret, id uuid.UUID) *interpret.Interpret {
	t.Helper()

	for _, r := range rows {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("Wrong match. the session %s is not in the result", id)

	return nil
}

func Test_CreateForConfbridge_noSide(t *testing.T) {
	// strict mocks: nothing is called when no side has options
	fx := newFixture(t)

	res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, nil, nil)
	if err != nil || res == nil || len(res) != 0 {
		t.Errorf("Wrong match. expect: an empty list, got: %v, %v", res, err)
	}
}

func Test_CreateForConfbridge_rowsBeforeTheAnswer(t *testing.T) {
	tests := []struct {
		name string

		origin *interpret.Options
		peer   *interpret.Options

		expectRows  int
		expectLimit int // rows counted against the limit
	}{
		{name: "origin only", origin: &optsOrigin, expectRows: 1, expectLimit: 1},
		{name: "peer only", peer: &optsPeer, expectRows: 1, expectLimit: 1},
		{name: "both", origin: &optsOrigin, peer: &optsPeer, expectRows: 2, expectLimit: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession, idPeerSession)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(10-tt.expectLimit, nil)
			fx.useFakeDB()
			fc := fx.useFakeCache()
			fx.useFakeMedia()
			// the origin call rings, nobody has answered
			fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

			res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.origin, tt.peer)
			if err != nil || len(res) != tt.expectRows {
				t.Fatalf("Wrong match. expect: %d rows, got: %v, %v", tt.expectRows, res, err)
			}

			for _, r := range res {
				if r.Status != interpret.StatusInitiating || r.ActiveflowID != idActiveflow || r.ConfbridgeID != idConfbridge || r.CustomerID != idCustomer {
					t.Errorf("Wrong match. got: %+v", r)
				}
				// every row routes the events of the confbridge
				if !fc.confbridgeHas(idConfbridge, r.ID) {
					t.Errorf("Wrong match. the row %s must be in the confbridge set", r.ID)
				}
			}

			if tt.origin != nil {
				o := rowOf(t, res, idSession)
				// the origin row has its call and learns its peer call at the promotion
				if o.CallID != idOriginCall || o.PeerCallID != uuid.Nil || o.Language != "en-US" || o.PeerLanguage != "es-ES" || o.PeerVoiceID != "voice-es" {
					t.Errorf("Wrong match. origin row: %+v", o)
				}
				if v, _ := fc.callHolder(idOriginCall); v != idSession {
					t.Errorf("Wrong match. the origin call key: %s", v)
				}
			}
			if tt.peer != nil {
				id := idPeerSession
				if tt.origin == nil {
					id = idSession
				}
				p := rowOf(t, res, id)
				// the peer row has no call yet. The origin call is its raw reference and it holds no call key
				if p.CallID != uuid.Nil || p.PeerCallID != idOriginCall || p.Language != "es-ES" || p.PeerLanguage != "en-US" || p.PeerVoiceID != "voice-en" {
					t.Errorf("Wrong match. peer row: %+v", p)
				}
			}
			if tt.origin == nil {
				if _, ok := fc.callHolder(idOriginCall); ok {
					t.Errorf("Wrong match. a peer only connect must not reserve the origin call")
				}
			}
		})
	}
}

// The calls are answered before the rows exist (an event that arrived early is not lost): both sessions are
// promoted at once, each on its own call.
func Test_CreateForConfbridge_answeredAlready(t *testing.T) {
	fx := newFixture(t)
	fx.sequenceUUIDs(idSession, idPeerSession, idOriginTr, idPeerTr)
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
	fx.useFakeDB()
	fc := fx.useFakeCache()
	fm := fx.useFakeMedia()
	fx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))

	res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, &optsPeer)
	if err != nil || len(res) != 2 {
		t.Fatalf("Wrong match. got: %v, %v", res, err)
	}

	o, p := rowOf(t, res, idSession), rowOf(t, res, idPeerSession)
	if o.Status != interpret.StatusProgressing || p.Status != interpret.StatusProgressing {
		t.Fatalf("Wrong match. expect: both progressing, got: %s, %s", o.Status, p.Status)
	}
	if o.CallID != idOriginCall || o.PeerCallID != idPeerCall {
		t.Errorf("Wrong match. origin row: call %s, peer call %s", o.CallID, o.PeerCallID)
	}
	// the peer row is bound to the answering call and keeps the origin call as its peer call
	if p.CallID != idPeerCall || p.PeerCallID != idOriginCall {
		t.Errorf("Wrong match. peer row: call %s, peer call %s", p.CallID, p.PeerCallID)
	}

	// each session streams its own call, in the language spoken there, and speaks in the language of the other
	if len(fm.starts) != 2 {
		t.Fatalf("Wrong match. expect: 2 transcribes, got: %+v", fm.starts)
	}
	for _, s := range fm.starts {
		switch s.callID {
		case idOriginCall:
			if s.language != "en-US" {
				t.Errorf("Wrong match. got: %+v", s)
			}
		case idPeerCall:
			if s.language != "es-ES" {
				t.Errorf("Wrong match. got: %+v", s)
			}
		default:
			t.Errorf("Wrong match. a transcribe on an unknown call: %+v", s)
		}
	}
	if len(fm.speakings) != 2 {
		t.Fatalf("Wrong match. expect: 2 speakings, got: %+v", fm.speakings)
	}
	for _, sp := range fm.speakings {
		if sp.refType != ttsstreaming.ReferenceTypeCallJoin {
			t.Errorf("Wrong match. got: %+v", sp)
		}
		switch sp.callID {
		case idOriginCall:
			if sp.language != "es-ES" || sp.voice != "voice-es" {
				t.Errorf("Wrong match. got: %+v", sp)
			}
		case idPeerCall:
			if sp.language != "en-US" || sp.voice != "voice-en" {
				t.Errorf("Wrong match. got: %+v", sp)
			}
		default:
			t.Errorf("Wrong match. a speaking on an unknown call: %+v", sp)
		}
	}
	// every call has exactly one volume change, from its own session
	for _, id := range []uuid.UUID{idOriginCall, idPeerCall} {
		if v := fm.volumeOf(id); len(v) != 1 || v[0] != -10000 {
			t.Errorf("Wrong match. call %s volume: %v", id, v)
		}
	}
	for _, v := range []struct {
		call    uuid.UUID
		session uuid.UUID
	}{{idOriginCall, idSession}, {idPeerCall, idPeerSession}} {
		if h, _ := fc.callHolder(v.call); h != v.session {
			t.Errorf("Wrong match. the key of the call %s: %s", v.call, h)
		}
	}
}

func Test_CreateForConfbridge_failedSession(t *testing.T) {
	bad := interpret.Options{Language: "en-US", PeerLanguage: "en-US", KeepOriginalAudio: true, OriginalAttenuationDB: 99, Provider: "elevenlabs"}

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

			opts := tt.opts
			opts.STTProvider = "moonshine" // kept in the failed row like the other requested options
			rows, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &opts, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("Wrong match. a validation problem must never fail the connect, got: %v, %v", rows, err)
			}
			res := rows[0]
			if res.Status != interpret.StatusFailed || res.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", res.Status, res.EndReason)
			}
			if res.ErrorMessage == "" || !contains(res.ErrorMessage, tt.expectInMessage) {
				t.Errorf("Wrong match. expect message with %q, got: %q", tt.expectInMessage, res.ErrorMessage)
			}
			// what the caller asked for is kept for the report
			if res.Language != tt.opts.Language || res.PeerLanguage != tt.opts.PeerLanguage || res.OriginalAttenuationDB != tt.opts.OriginalAttenuationDB || res.Provider != tt.opts.Provider || res.STTProvider != opts.STTProvider {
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

// The sides are independent: a failed side does not fail the other, and the failed peer row has no call.
func Test_CreateForConfbridge_sidesAreIndependent(t *testing.T) {
	bad := interpret.Options{Language: "en-US", PeerLanguage: "en-US"}

	t.Run("invalid origin, valid peer", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession, idPeerSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fx.useFakeDB()
		fx.useFakeCache()
		fx.useFakeMedia()
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &bad, &optsPeer)
		if err != nil || len(res) != 2 {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if o := rowOf(t, res, idSession); o.Status != interpret.StatusFailed || o.EndReason != interpret.EndReasonStartFailed {
			t.Errorf("Wrong match. origin: %s/%s", o.Status, o.EndReason)
		}
		if p := rowOf(t, res, idPeerSession); p.Status != interpret.StatusInitiating || p.PeerCallID != idOriginCall {
			t.Errorf("Wrong match. peer: %s", p.Status)
		}
	})

	t.Run("invalid peer, valid origin: the failed peer row has no call", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession, idPeerSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fx.useFakeDB()
		fx.useFakeCache()
		fx.useFakeMedia()
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, &bad)
		if err != nil || len(res) != 2 {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if o := rowOf(t, res, idSession); o.Status != interpret.StatusInitiating {
			t.Errorf("Wrong match. origin: %s", o.Status)
		}
		if p := rowOf(t, res, idPeerSession); p.Status != interpret.StatusFailed || p.CallID != uuid.Nil || p.PeerCallID != idOriginCall {
			t.Errorf("Wrong match. peer: %+v", p)
		}
	})

	t.Run("the origin call already has a session, the peer row is still created", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession, idPeerSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fx.useFakeDB()
		fc := fx.useFakeCache()
		fx.useFakeMedia()
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))
		fc.preload(idOriginCall, tid(71))

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, &optsPeer)
		if err != nil || len(res) != 2 {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if o := rowOf(t, res, idSession); o.Status != interpret.StatusFailed {
			t.Errorf("Wrong match. origin: %s", o.Status)
		}
		if p := rowOf(t, res, idPeerSession); p.Status != interpret.StatusInitiating {
			t.Errorf("Wrong match. peer: %s", p.Status)
		}
	})
}

// The limit is count + rows to create <= limit, with the initiating rows counted by the database.
func Test_CreateForConfbridge_limit(t *testing.T) {
	tests := []struct {
		name string

		count  int
		origin *interpret.Options
		peer   *interpret.Options

		expectFailed int
	}{
		{name: "two rows, room for two", count: 8, origin: &optsOrigin, peer: &optsPeer, expectFailed: 0},
		{name: "two rows, room for one only", count: 9, origin: &optsOrigin, peer: &optsPeer, expectFailed: 2},
		{name: "two rows, full", count: 10, origin: &optsOrigin, peer: &optsPeer, expectFailed: 2},
		{name: "one row, room for one", count: 9, origin: &optsOrigin, expectFailed: 0},
		{name: "one row, full", count: 10, peer: &optsPeer, expectFailed: 1},
		{
			// the invalid side takes no slot: 9 + 1 valid row fits
			name: "an invalid side is not counted", count: 9, origin: &optsOrigin, peer: &interpret.Options{Language: "en-US", PeerLanguage: "en-US"}, expectFailed: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession, idPeerSession)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(tt.count, nil)
			fx.useFakeDB()
			fx.useFakeCache()
			fx.useFakeMedia()
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()
			fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

			res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.origin, tt.peer)
			if err != nil {
				t.Fatalf("Wrong match. the limit must never fail the connect, got: %v", err)
			}
			failed := 0
			for _, r := range res {
				if r.Status == interpret.StatusFailed {
					failed++
				}
			}
			if failed != tt.expectFailed {
				t.Errorf("Wrong match. expect: %d failed, got: %d (%v)", tt.expectFailed, failed, res)
			}
		})
	}
}

func Test_CreateForConfbridge_insertErrors(t *testing.T) {
	boom := errors.New("insert failed")

	t.Run("the origin insert fails: nothing is created", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession, idPeerSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fdb := fx.useFakeDB()
		fdb.createErr = func(n int) error { return errIf(n == 0, boom) }
		fc := fx.useFakeCache()
		fx.useFakeMedia()

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, &optsPeer)
		if res != nil || !errors.Is(err, boom) {
			t.Fatalf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
		if fdb.creates != 1 {
			t.Errorf("Wrong match. the peer row must not be created, inserts: %d", fdb.creates)
		}
		if _, ok := fc.callHolder(idOriginCall); ok || fc.confbridgeHas(idConfbridge, idSession) {
			t.Errorf("Wrong match. the keys must be released")
		}
	})

	t.Run("the peer insert fails: the origin session continues", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession, idPeerSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fdb := fx.useFakeDB()
		fdb.createErr = func(n int) error { return errIf(n == 1, boom) }
		fc := fx.useFakeCache()
		fx.useFakeMedia()
		fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, &optsPeer)
		if err != nil || len(res) != 1 || res[0].ID != idSession || res[0].Status != interpret.StatusInitiating {
			t.Fatalf("Wrong match. got: %v, %v", res, err)
		}
		if fc.confbridgeHas(idConfbridge, idPeerSession) {
			t.Errorf("Wrong match. the failed peer row must not stay in the confbridge set")
		}
	})

	t.Run("the peer only insert fails: the error is returned", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fdb := fx.useFakeDB()
		fdb.createErr = func(n int) error { return boom }
		fx.useFakeCache()

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, nil, &optsPeer)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
	})

	t.Run("the failed row of the origin cannot be stored: the error is returned", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm)
		fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(boom)

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &interpret.Options{}, nil)
		if res != nil || !errors.Is(err, boom) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", boom, res, err)
		}
	})

	t.Run("the failed row cannot be read back: the error is returned", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		tm := testNow
		fx.util.EXPECT().TimeNow().Return(&tm)
		getErr := errors.New("get failed")
		fx.db.EXPECT().InterpretCreate(gomock.Any(), gomock.Any()).Return(nil)
		fx.db.EXPECT().InterpretGet(gomock.Any(), idSession).Return(nil, getErr)

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &interpret.Options{}, nil)
		if res != nil || !errors.Is(err, getErr) {
			t.Errorf("Wrong match. expect: %v, got: %v, %v", getErr, res, err)
		}
	})

	t.Run("a row that cannot be advanced or read back is not fatal", func(t *testing.T) {
		fx := newFixture(t)
		fx.sequenceUUIDs(idSession)
		fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
		fdb := fx.useFakeDB()
		fx.useFakeCache()
		fx.useFakeMedia()
		fdb.getErr = func(n int) error { return errors.New("db down") }

		res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &optsOrigin, nil)
		if err != nil || len(res) != 0 {
			t.Errorf("Wrong match. the connect must go on, got: %v, %v", res, err)
		}
	})
}
