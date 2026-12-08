package interprethandler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	ttsstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

// ---------------------------------------------------------------------------
// fixtures of the leg scoped direction
// ---------------------------------------------------------------------------

// dirFixture is a handler with the fakes of the database, the cache and the media, and a connect of two answered
// calls (the origin call and the peer call).
type dirFixture struct {
	*fixture
	fdb *fakeDB
	fc  *fakeCache
	fm  *fakeMedia
}

// newDirFixture sets up the fakes. uuids are the ids that the handler creates, in the order of creation: the row,
// then the transcribe of every flow.
func newDirFixture(t *testing.T, uuids ...uuid.UUID) *dirFixture {
	t.Helper()

	fx := newFixture(t)
	fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
	if len(uuids) > 0 {
		fx.sequenceUUIDs(uuids...)
	}
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil).AnyTimes()

	return &dirFixture{fixture: fx, fdb: fx.useFakeDB(), fc: fx.useFakeCache(), fm: fx.useFakeMedia()}
}

// testBothRowMedia returns a progressing both session of the origin call with the media of both flows.
func testBothRowMedia(status interpret.Status) *interpret.Interpret {
	r := testRowMedia(status)
	r.Direction = interpret.DirectionBoth
	r.PeerVoiceID = "voice-peer"
	r.VoiceID = "voice-self"
	r.InTranscribeID = idInTr
	r.InSpeakingID = idInSpk
	r.InSpeakingPodID = "pod-in"

	return r
}

// testInRowMedia returns a progressing in session of the origin call: the out columns are empty.
func testInRowMedia(status interpret.Status) *interpret.Interpret {
	r := testBothRowMedia(status)
	r.Direction = interpret.DirectionIn
	r.PeerVoiceID = ""
	r.TranscribeID = uuid.Nil
	r.SpeakingID = uuid.Nil
	r.SpeakingPodID = ""

	return r
}

// holdKeys makes the keys of the row exist in the cache, like a started session has them.
func (fc *fakeCache) holdKeys(row *interpret.Interpret) {
	fc.preload(row.CallID, row.ID)
	for _, k := range flowKeysOf(row) {
		fc.preloadFlow(k.speaker, k.listener, row.ID, 0)
	}
	for _, f := range flowsOf(row) {
		fc.mu.Lock()
		if f.kind == interpret.FlowIn {
			fc.transcribesIn[f.transcribeID] = &activeTranscribe
		} else {
			fc.transcribes[f.transcribeID] = &activeTranscribe
		}
		fc.mu.Unlock()
	}
	if row.Direction.Normalize() == interpret.DirectionOut {
		fc.preloadConfbridge(row.ConfbridgeID, row.ID)
	} else {
		fc.mu.Lock()
		if fc.confbridgeDir[row.ConfbridgeID] == nil {
			fc.confbridgeDir[row.ConfbridgeID] = map[uuid.UUID]bool{}
		}
		fc.confbridgeDir[row.ConfbridgeID][row.ID] = true
		fc.mu.Unlock()
	}
}

// activeTranscribe is the key value of a live transcribe, copied by the fake cache.
var activeTranscribe = *activeValue()

// ---------------------------------------------------------------------------
// the options: direction and voices
// ---------------------------------------------------------------------------

func Test_validateOptions_direction(t *testing.T) {
	base := interpret.Options{Language: "en-US", PeerLanguage: "es-ES"}
	with := func(fn func(o *interpret.Options)) interpret.Options {
		o := base
		fn(&o)

		return o
	}

	tests := []struct {
		name string
		opts interpret.Options

		expectReason    string
		expectDirection interpret.Direction
	}{
		{name: "empty is out", opts: base, expectDirection: interpret.DirectionOut},
		{name: "out", opts: with(func(o *interpret.Options) { o.Direction = interpret.DirectionOut }), expectDirection: interpret.DirectionOut},
		{name: "in", opts: with(func(o *interpret.Options) { o.Direction = interpret.DirectionIn }), expectDirection: interpret.DirectionIn},
		{name: "both", opts: with(func(o *interpret.Options) { o.Direction = interpret.DirectionBoth }), expectDirection: interpret.DirectionBoth},
		{name: "unknown value", opts: with(func(o *interpret.Options) { o.Direction = "sideways" }), expectReason: "INVALID_DIRECTION"},
		{name: "upper case is unknown", opts: with(func(o *interpret.Options) { o.Direction = "IN" }), expectReason: "INVALID_DIRECTION"},

		// the voice of the peer is used by the out flow, the voice of the call by the in flow
		{name: "out with the peer voice", opts: with(func(o *interpret.Options) { o.PeerVoiceID = "v1" }), expectDirection: interpret.DirectionOut},
		{name: "out with the own voice is rejected", opts: with(func(o *interpret.Options) { o.VoiceID = "v1" }), expectReason: "INVALID_VOICE"},
		{name: "in with the own voice", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.VoiceID = "v1"
		}), expectDirection: interpret.DirectionIn},
		{name: "in with the peer voice is rejected", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.PeerVoiceID = "v1"
		}), expectReason: "INVALID_VOICE"},
		{name: "both with both voices", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionBoth
			o.VoiceID = "v1"
			o.PeerVoiceID = "v2"
		}), expectDirection: interpret.DirectionBoth},
		{name: "own voice with invalid characters", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionBoth
			o.VoiceID = "bad voice!"
		}), expectReason: "INVALID_VOICE"},
		{name: "own voice too long", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.VoiceID = fmt.Sprintf("%0129d", 1)
		}), expectReason: "INVALID_VOICE"},

		// the gcp voice is checked against the language that it is spoken in: voice_id in language, peer_voice_id in peer_language
		{name: "gcp own voice in the own language", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.Provider = "gcp"
			o.VoiceID = "en-US-Neural2-A"
		}), expectDirection: interpret.DirectionIn},
		{name: "gcp own voice in the peer language is rejected", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.Provider = "gcp"
			o.VoiceID = "es-ES-Standard-B"
		}), expectReason: "INVALID_VOICE"},
		{name: "gcp both voices in their languages", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionBoth
			o.Provider = "gcp"
			o.VoiceID = "en-US-Neural2-A"
			o.PeerVoiceID = "es-ES-Standard-B"
		}), expectDirection: interpret.DirectionBoth},
		{name: "gcp both, the peer voice in the own language is rejected", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionBoth
			o.Provider = "gcp"
			o.VoiceID = "en-US-Neural2-A"
			o.PeerVoiceID = "en-US-Neural2-A"
		}), expectReason: "INVALID_VOICE"},
		{name: "gcp both, the own voice in the peer language is rejected", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionBoth
			o.Provider = "gcp"
			o.VoiceID = "es-ES-Standard-B"
			o.PeerVoiceID = "es-ES-Standard-B"
		}), expectReason: "INVALID_VOICE"},
		{name: "another provider has no language prefix", opts: with(func(o *interpret.Options) {
			o.Direction = interpret.DirectionIn
			o.Provider = "elevenlabs"
			o.VoiceID = "anything"
		}), expectDirection: interpret.DirectionIn},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := validateOptions(tt.opts)
			if tt.expectReason != "" {
				assertErr(t, err, cerrors.StatusInvalidArgument, tt.expectReason)
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			// the stored direction is never empty
			if res.Direction != tt.expectDirection {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectDirection, res.Direction)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// the flows of a row
// ---------------------------------------------------------------------------

func Test_flowsOf(t *testing.T) {
	tests := []struct {
		name      string
		direction interpret.Direction

		expectKinds []interpret.Flow
	}{
		{"the row of the previous image is out", "", []interpret.Flow{interpret.FlowOut}},
		{"out", interpret.DirectionOut, []interpret.Flow{interpret.FlowOut}},
		{"in", interpret.DirectionIn, []interpret.Flow{interpret.FlowIn}},
		{"both, out first", interpret.DirectionBoth, []interpret.Flow{interpret.FlowOut, interpret.FlowIn}},
		{"an unknown direction is out", "sideways", []interpret.Flow{interpret.FlowOut}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := testBothRowMedia(interpret.StatusProgressing)
			row.Direction = tt.direction

			flows := flowsOf(row)
			if len(flows) != len(tt.expectKinds) {
				t.Fatalf("Wrong match. expect: %v, got: %d flows", tt.expectKinds, len(flows))
			}
			for i, f := range flows {
				if f.kind != tt.expectKinds[i] {
					t.Errorf("Wrong match. expect: %s, got: %s", tt.expectKinds[i], f.kind)
				}
			}
		})
	}
}

// Test_flowOf pins what a flow takes from the row: the out flow speaks from the call to the peer, the in flow from the
// peer to the call, and every media call is on the requested call.
func Test_flowOf(t *testing.T) {
	row := testBothRowMedia(interpret.StatusProgressing)
	row.InPrevTranscribeID = tid(31)
	row.InTranscribeGeneration = 5
	row.TranscribeGeneration = 2
	tm := testNow
	row.InTMRotate = &tm

	out := flowOf(row, interpret.FlowOut)
	if out.speakerCallID != idOriginCall || out.listenerCallID != idPeerCall || out.speakerLang != "en-US" || out.listenerLang != "es-ES" || out.voiceID != "voice-peer" {
		t.Errorf("Wrong match. out: %+v", out)
	}
	if out.transcribeID != idOriginTr || out.speakingID != idOriginSpk || out.speakingPodID != "pod-a" || out.generation != 2 {
		t.Errorf("Wrong match. out media: %+v", out)
	}
	if out.transcribeReference() != tmtranscribe.ReferenceTypeCall || out.speakingReference() != ttsstreaming.ReferenceTypeCallJoin {
		t.Errorf("Wrong match. out references: %s, %s", out.transcribeReference(), out.speakingReference())
	}
	if out.fieldTMRotate != interpret.FieldTMRotate || out.fieldTranscribeID != interpret.FieldTranscribeID {
		t.Errorf("Wrong match. out fields: %+v", out)
	}

	in := flowOf(row, interpret.FlowIn)
	if in.speakerCallID != idPeerCall || in.listenerCallID != idOriginCall || in.speakerLang != "es-ES" || in.listenerLang != "en-US" || in.voiceID != "voice-self" {
		t.Errorf("Wrong match. in: %+v", in)
	}
	if in.transcribeID != idInTr || in.prevTranscribeID != tid(31) || in.speakingID != idInSpk || in.speakingPodID != "pod-in" || in.generation != 5 || in.tmRotate != &tm {
		t.Errorf("Wrong match. in media: %+v", in)
	}
	if in.transcribeReference() != tmtranscribe.ReferenceTypeCallJoin || in.speakingReference() != ttsstreaming.ReferenceTypeCall {
		t.Errorf("Wrong match. in references: %s, %s", in.transcribeReference(), in.speakingReference())
	}
	if in.fieldTMRotate != interpret.FieldInTMRotate || in.fieldSpeakingPodID != interpret.FieldInSpeakingPodID {
		t.Errorf("Wrong match. in fields: %+v", in)
	}
}

func Test_flowKeysOf(t *testing.T) {
	// the two call ids are ordered so that the key strings are known
	a, b := tid(1001), tid(1002)

	tests := []struct {
		name      string
		call      uuid.UUID
		peer      uuid.UUID
		direction interpret.Direction

		expect []flowKey
	}{
		{"out on a", a, b, interpret.DirectionOut, []flowKey{{a, b}}},
		{"in on a", a, b, interpret.DirectionIn, []flowKey{{b, a}}},
		{"out on b", b, a, interpret.DirectionOut, []flowKey{{b, a}}},
		{"in on b", b, a, interpret.DirectionIn, []flowKey{{a, b}}},
		{"both on a: sorted", a, b, interpret.DirectionBoth, []flowKey{{a, b}, {b, a}}},
		{"both on b: the same order as on a", b, a, interpret.DirectionBoth, []flowKey{{a, b}, {b, a}}},
		{"the previous image row is out", a, b, "", []flowKey{{a, b}}},
		{"no peer call: no key", a, uuid.Nil, interpret.DirectionBoth, nil},
		{"no call: no key", uuid.Nil, b, interpret.DirectionOut, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			row := &interpret.Interpret{CallID: tt.call, PeerCallID: tt.peer, Direction: tt.direction}

			got := flowKeysOf(row)
			if len(got) != len(tt.expect) {
				t.Fatalf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
			for i := range got {
				if got[i] != tt.expect[i] {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
				}
			}
		})
	}
}

// The flows that conflict (the flow is the speaker and the listener call): a row on C with out and a row on P with in
// cover the same flow, a both row conflicts with any row on the other call, out and out do not conflict.
func Test_flowKeysOf_conflictMatrix(t *testing.T) {
	dirs := []interpret.Direction{interpret.DirectionOut, interpret.DirectionIn, interpret.DirectionBoth}
	conflict := func(c, p interpret.Direction) bool {
		return (c != interpret.DirectionOut || p != interpret.DirectionOut) && (c != interpret.DirectionIn || p != interpret.DirectionIn)
	}

	for _, c := range dirs {
		for _, p := range dirs {
			t.Run(fmt.Sprintf("%s_on_c_%s_on_p", c, p), func(t *testing.T) {
				onC := flowKeysOf(&interpret.Interpret{CallID: idOriginCall, PeerCallID: idPeerCall, Direction: c})
				onP := flowKeysOf(&interpret.Interpret{CallID: idPeerCall, PeerCallID: idOriginCall, Direction: p})

				overlap := false
				for _, x := range onC {
					for _, y := range onP {
						if x == y {
							overlap = true
						}
					}
				}
				if overlap != conflict(c, p) {
					t.Errorf("Wrong match. expect conflict: %v, got: %v", conflict(c, p), overlap)
				}
			})
		}
	}
}

// ---------------------------------------------------------------------------
// the start: the requests of every direction name the requested call only
// ---------------------------------------------------------------------------

func Test_Create_direction(t *testing.T) {
	tests := []struct {
		name string

		direction interpret.Direction
		uuids     []uuid.UUID

		expectOut bool
		expectIn  bool
	}{
		{"out", interpret.DirectionOut, []uuid.UUID{idSession, idOriginTr}, true, false},
		{"empty is out", "", []uuid.UUID{idSession, idOriginTr}, true, false},
		{"in", interpret.DirectionIn, []uuid.UUID{idSession, idInTr}, false, true},
		{"both", interpret.DirectionBoth, []uuid.UUID{idSession, idOriginTr, idInTr}, true, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t, tt.uuids...)

			opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Provider: "elevenlabs", Direction: tt.direction}
			if tt.expectOut {
				opts.PeerVoiceID = "voice-peer"
			}
			if tt.expectIn {
				opts.VoiceID = "voice-self"
			}

			res, err := dfx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.Status != interpret.StatusProgressing || res.Direction != tt.direction.Normalize() {
				t.Fatalf("Wrong match. expect: progressing %s, got: %s %s", tt.direction.Normalize(), res.Status, res.Direction)
			}

			// the requests, in the order of the flows
			expectStarts, expectSpeakings := 0, 0
			if tt.expectOut {
				expectStarts++
				expectSpeakings++
			}
			if tt.expectIn {
				expectStarts++
				expectSpeakings++
			}
			if len(dfx.fm.starts) != expectStarts || len(dfx.fm.speakings) != expectSpeakings {
				t.Fatalf("Wrong match. expect: %d transcribes and %d speakings, got: %+v, %+v", expectStarts, expectSpeakings, dfx.fm.starts, dfx.fm.speakings)
			}

			i := 0
			if tt.expectOut {
				s, sp := dfx.fm.starts[i], dfx.fm.speakings[i]
				if s != (startRecord{idOriginTr, cucustomer.IDInterpretManager, idOriginCall, "en-US", tmtranscribe.ReferenceTypeCall, tmtranscribe.DirectionIn}) {
					t.Errorf("Wrong match. out transcribe: %+v", s)
				}
				if sp.refType != ttsstreaming.ReferenceTypeCallJoin || sp.callID != idOriginCall || sp.language != "es-ES" || sp.voice != "voice-peer" || sp.direction != ttsstreaming.DirectionOutgoing || sp.provider != "elevenlabs" {
					t.Errorf("Wrong match. out speaking: %+v", sp)
				}
				i++
			}
			if tt.expectIn {
				// the speech of the peer is read on the join channel of the call, in the language of the peer, and the
				// interpreted voice is played on the call itself, in the language of the call
				s, sp := dfx.fm.starts[i], dfx.fm.speakings[i]
				if s != (startRecord{idInTr, cucustomer.IDInterpretManager, idOriginCall, "es-ES", tmtranscribe.ReferenceTypeCallJoin, tmtranscribe.DirectionIn}) {
					t.Errorf("Wrong match. in transcribe: %+v", s)
				}
				if sp.refType != ttsstreaming.ReferenceTypeCall || sp.callID != idOriginCall || sp.language != "en-US" || sp.voice != "voice-self" || sp.direction != ttsstreaming.DirectionOutgoing || sp.provider != "elevenlabs" {
					t.Errorf("Wrong match. in speaking: %+v", sp)
				}
			}

			// AC5: no media request names the peer call, and the volume is on the requested call
			for _, s := range dfx.fm.starts {
				if s.callID == idPeerCall {
					t.Errorf("Wrong match. a transcribe names the peer call: %+v", s)
				}
			}
			for _, sp := range dfx.fm.speakings {
				if sp.callID == idPeerCall {
					t.Errorf("Wrong match. a speaking names the peer call: %+v", sp)
				}
			}
			if v := dfx.fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call volume was set: %v", v)
			}
			if v := dfx.fm.joinVolumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer join volume was set: %v", v)
			}

			// the original voice is attenuated once per flow: the out flow on the call, the in flow on its join channel
			if tt.expectOut {
				if v := dfx.fm.volumeOf(idOriginCall); len(v) != 1 || v[0] != -10000 {
					t.Errorf("Wrong match. call volume: %v", v)
				}
			} else if v := dfx.fm.volumeOf(idOriginCall); len(v) != 0 {
				t.Errorf("Wrong match. an in only row must not set the volume of the call: %v", v)
			}
			if tt.expectIn {
				if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 1 || v[0] != -10000 {
					t.Errorf("Wrong match. join volume: %v", v)
				}
			} else if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 0 {
				t.Errorf("Wrong match. an out only row must not set the join volume: %v", v)
			}

			// the columns of the flows that the row has, and nothing in the others
			if tt.expectOut {
				if res.TranscribeID != idOriginTr || res.SpeakingID != idOriginSpk || res.SpeakingPodID != "pod-a" || res.TMRotate == nil || !res.TMRotate.Equal(testNow.Add(rotationAge)) {
					t.Errorf("Wrong match. out columns: %+v", res)
				}
			} else if res.TranscribeID != uuid.Nil || res.SpeakingID != uuid.Nil || res.SpeakingPodID != "" || res.TMRotate != nil {
				t.Errorf("Wrong match. an in only row must have no out column: %+v", res)
			}
			if tt.expectIn {
				if res.InTranscribeID != idInTr || res.InSpeakingID != idInSpk || res.InSpeakingPodID != "pod-in" || res.InTMRotate == nil || !res.InTMRotate.Equal(testNow.Add(rotationAge)) {
					t.Errorf("Wrong match. in columns: %+v", res)
				}
			} else if res.InTranscribeID != uuid.Nil || res.InSpeakingID != uuid.Nil || res.InSpeakingPodID != "" || res.InTMRotate != nil {
				t.Errorf("Wrong match. an out only row must have no in column: %+v", res)
			}

			// the keys: the call, the flows of the row, the right event set, the right transcribe key
			if v, _ := dfx.fc.callHolder(idOriginCall); v != idSession {
				t.Errorf("Wrong match. the call key: %s", v)
			}
			if _, ok := dfx.fc.callHolder(idPeerCall); ok {
				t.Errorf("Wrong match. the peer call must not be reserved")
			}
			if dfx.fc.flowCount() != tt.direction.Weight() {
				t.Errorf("Wrong match. expect %d flow keys, got: %d", tt.direction.Weight(), dfx.fc.flowCount())
			}
			if v, ok := dfx.fc.flowHolder(idOriginCall, idPeerCall); ok != tt.expectOut || (ok && v != idSession) {
				t.Errorf("Wrong match. the out flow key: %s, %v", v, ok)
			}
			if v, ok := dfx.fc.flowHolder(idPeerCall, idOriginCall); ok != tt.expectIn || (ok && v != idSession) {
				t.Errorf("Wrong match. the in flow key: %s, %v", v, ok)
			}
			if dfx.fc.confbridgeHas(idConfbridge, idSession) != (tt.direction.Normalize() == interpret.DirectionOut) {
				t.Errorf("Wrong match. the out set membership is wrong for %s", tt.direction)
			}
			if dfx.fc.confbridgeDirHas(idConfbridge, idSession) != (tt.direction.Normalize() != interpret.DirectionOut) {
				t.Errorf("Wrong match. the direction set membership is wrong for %s", tt.direction)
			}
			if _, ok := dfx.fc.transcribe(idOriginTr); ok != tt.expectOut {
				t.Errorf("Wrong match. the out transcribe key: %v", ok)
			}
			if v, ok := dfx.fc.transcribeIn(idInTr); ok != tt.expectIn || (ok && (v.State != "active" || v.Session != idSession)) {
				t.Errorf("Wrong match. the in transcribe key: %+v, %v", v, ok)
			}
			if _, ok := dfx.fc.transcribeIn(idOriginTr); ok {
				t.Errorf("Wrong match. the out transcribe must not have an in key")
			}

			// one transition to starting, one to progressing, one created event
			if got := dfx.fdb.casLog(); len(got) != 2 || got[0] != "initiating->starting:" || got[1] != "starting->progressing:" {
				t.Errorf("Wrong match. cas: %v", got)
			}
			if ev := dfx.fm.eventList(); len(ev) != 1 || ev[0] != interpret.EventTypeInterpretCreated {
				t.Errorf("Wrong match. events: %v", ev)
			}
		})
	}
}

// The keep mode attenuates by the configured value on the join channel too (AC4).
func Test_Create_inKeepModeGain(t *testing.T) {
	dfx := newDirFixture(t, idSession, idInTr)

	opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, KeepOriginalAudio: true, OriginalAttenuationDB: 20}
	if _, err := dfx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 1 || v[0] != -10 {
		t.Errorf("Wrong match. expect: [-10], got: %v", v)
	}
}

// A failure at any step of a both start fails the whole row and leaves nothing behind: every transcribe that was
// started is stopped, every speaking is deleted, both volumes end restored, and no key is left.
func Test_Create_bothStartFailureLeavesNothing(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name  string
		setup func(dfx *dirFixture)
	}{
		{"save of the out transcribe id", func(dfx *dirFixture) {
			dfx.fdb.updateErr = func(n int) error { return failAt(n, 0, boom) }
		}},
		{"save of the out speaking ids", func(dfx *dirFixture) {
			dfx.fdb.updateErr = func(n int) error { return failAt(n, 1, boom) }
		}},
		{"save of the in transcribe id", func(dfx *dirFixture) {
			dfx.fdb.updateErr = func(n int) error { return failAt(n, 2, boom) }
		}},
		{"save of the in speaking ids", func(dfx *dirFixture) {
			dfx.fdb.updateErr = func(n int) error { return failAt(n, 3, boom) }
		}},
		{"out transcribe key", func(dfx *dirFixture) {
			dfx.fc.setErr = func(n int) error { return failAt(n, 0, boom) }
		}},
		{"out transcribe start", func(dfx *dirFixture) {
			dfx.fm.startErr = func(n int) error { return failAt(n, 0, boom) }
		}},
		{"out speaking create", func(dfx *dirFixture) {
			dfx.fm.speakingErr = func(n int) error { return failAt(n, 0, boom) }
		}},
		{"in transcribe start", func(dfx *dirFixture) {
			dfx.fm.startErr = func(n int) error { return failAt(n, 1, boom) }
		}},
		{"in speaking create", func(dfx *dirFixture) {
			dfx.fm.speakingErr = func(n int) error { return failAt(n, 1, boom) }
		}},
		{"out volume", func(dfx *dirFixture) {
			dfx.fm.volumeErr = func(_ uuid.UUID, gain float64) error { return failWhen(gain != 0, boom) }
		}},
		{"in volume", func(dfx *dirFixture) {
			dfx.fm.joinVolumeErr = func(_ uuid.UUID, gain float64) error { return failWhen(gain != 0, boom) }
		}},
		{"in volume, the join channel is not found (an old call-manager or no join channel)", func(dfx *dirFixture) {
			dfx.fm.joinVolumeErr = func(_ uuid.UUID, gain float64) error { return failWhen(gain != 0, requesthandler.ErrNotFound) }
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t, idSession, idOriginTr, idInTr)
			tt.setup(dfx)

			opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth}
			res, err := dfx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
			if res != nil {
				t.Fatalf("Wrong match. expect: nil, got: %+v", res)
			}
			assertErr(t, err, cerrors.StatusUnavailable, "START_FAILED")

			if got := dfx.fdb.get(idSession); got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", got.Status, got.EndReason)
			}

			// everything that was started is stopped
			for _, s := range dfx.fm.starts {
				if !containsID(dfx.fm.stoppedTr, s.id) {
					t.Errorf("Wrong match. the transcribe %s was started and not stopped", s.id)
				}
			}
			for _, sp := range dfx.fm.speakings {
				if sp.id != uuid.Nil && !containsID(dfx.fm.deletedSpk, sp.id) {
					t.Errorf("Wrong match. the speaking %s was created and not deleted", sp.id)
				}
			}

			// both volumes end restored, whatever was set
			if v := dfx.fm.volumeOf(idOriginCall); len(v) == 0 || v[len(v)-1] != 0 {
				t.Errorf("Wrong match. the call volume must end restored, got: %v", v)
			}
			if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) == 0 || v[len(v)-1] != 0 {
				t.Errorf("Wrong match. the join volume must end restored, got: %v", v)
			}

			// the peer call is never touched
			if v := dfx.fm.volumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer call volume: %v", v)
			}
			if v := dfx.fm.joinVolumeOf(idPeerCall); len(v) != 0 {
				t.Errorf("Wrong match. the peer join volume: %v", v)
			}

			// no key is left
			if dfx.fc.flowCount() != 0 {
				t.Errorf("Wrong match. flow keys are left: %d", dfx.fc.flowCount())
			}
			if _, ok := dfx.fc.callHolder(idOriginCall); ok {
				t.Errorf("Wrong match. the call key is left")
			}
			if dfx.fc.confbridgeHas(idConfbridge, idSession) || dfx.fc.confbridgeDirHas(idConfbridge, idSession) {
				t.Errorf("Wrong match. the session is left in an event set")
			}
			if _, ok := dfx.fc.transcribe(idOriginTr); ok {
				t.Errorf("Wrong match. the out transcribe key is left")
			}
			if _, ok := dfx.fc.transcribeIn(idInTr); ok {
				t.Errorf("Wrong match. the in transcribe key is left")
			}
		})
	}
}

// failAt fails at the n-th call, and failWhen when the condition holds.
func failAt(n int, at int, err error) error {
	if n == at {
		return err
	}

	return nil
}

func failWhen(cond bool, err error) error {
	if cond {
		return err
	}

	return nil
}

func containsID(list []uuid.UUID, id uuid.UUID) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}

	return false
}

// ---------------------------------------------------------------------------
// the cleanup restores every flow
// ---------------------------------------------------------------------------

func Test_cleanupMedia_restoresEveryFlowBeforeStopping(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name  string
		setup func(fm *fakeMedia)

		expectErr bool
	}{
		{"both restore", func(fm *fakeMedia) {}, false},
		{"the out restore fails, the in flow is still restored", func(fm *fakeMedia) {
			fm.volumeErr = func(uuid.UUID, float64) error { return boom }
		}, true},
		{"the in restore fails, the out flow is still restored", func(fm *fakeMedia) {
			fm.joinVolumeErr = func(uuid.UUID, float64) error { return boom }
		}, true},
		{"both fail", func(fm *fakeMedia) {
			fm.volumeErr = func(uuid.UUID, float64) error { return boom }
			fm.joinVolumeErr = func(uuid.UUID, float64) error { return boom }
		}, true},
		{"a join channel that is gone restores as success", func(fm *fakeMedia) {
			fm.joinVolumeErr = func(uuid.UUID, float64) error { return requesthandler.ErrNotFound }
		}, false},
		{"a call that is gone restores as success", func(fm *fakeMedia) {
			fm.volumeErr = func(uuid.UUID, float64) error { return requesthandler.ErrNotFound }
		}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dfx := newDirFixture(t)
			tt.setup(dfx.fm)

			row := testBothRowMedia(interpret.StatusEnding)
			row.PrevTranscribeID = tid(33)
			row.InPrevTranscribeID = tid(34)
			dfx.fc.holdKeys(row)

			err := dfx.h.cleanupMedia(context.Background(), row)
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}

			// every flow was attempted whatever the other did
			if v := dfx.fm.volumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
				t.Errorf("Wrong match. the call volume: %v", v)
			}
			if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
				t.Errorf("Wrong match. the join volume: %v", v)
			}

			if tt.expectErr {
				// the original audio must not stay attenuated: nothing is stopped or released, the reaper retries
				if len(dfx.fm.stoppedTr) != 0 || len(dfx.fm.deletedSpk) != 0 || dfx.fc.flowCount() == 0 {
					t.Errorf("Wrong match. a failed restore must stop the cleanup. stopped: %v, deleted: %v, flows: %d", dfx.fm.stoppedTr, dfx.fm.deletedSpk, dfx.fc.flowCount())
				}
				return
			}

			// both transcribes and the previous ones, both speakings
			for _, id := range []uuid.UUID{idOriginTr, idInTr, tid(33), tid(34)} {
				if !containsID(dfx.fm.stoppedTr, id) || !containsID(dfx.fm.deletedTr, id) {
					t.Errorf("Wrong match. the transcribe %s was not stopped and deleted", id)
				}
			}
			for _, id := range []uuid.UUID{idOriginSpk, idInSpk} {
				if !containsID(dfx.fm.stoppedSpk, id) || !containsID(dfx.fm.deletedSpk, id) {
					t.Errorf("Wrong match. the speaking %s was not stopped and deleted", id)
				}
			}
			// both flow keys, both event sets and both transcribe keys are released
			if dfx.fc.flowCount() != 0 {
				t.Errorf("Wrong match. flow keys are left: %d", dfx.fc.flowCount())
			}
			if dfx.fc.confbridgeDirHas(idConfbridge, row.ID) || dfx.fc.confbridgeHas(idConfbridge, row.ID) {
				t.Errorf("Wrong match. the session is left in an event set")
			}
			if _, ok := dfx.fc.transcribe(idOriginTr); ok {
				t.Errorf("Wrong match. the out transcribe key is left")
			}
			if _, ok := dfx.fc.transcribeIn(idInTr); ok {
				t.Errorf("Wrong match. the in transcribe key is left")
			}
		})
	}
}

// A both row whose in volume restore fails keeps ending, and the reaper finishes it when the restore works.
func Test_cleanup_inRestoreFailureIsRetried(t *testing.T) {
	dfx := newDirFixture(t)
	boom := errors.New("boom")
	dfx.fm.joinVolumeErr = func(uuid.UUID, float64) error { return boom }

	row := testBothRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	won, err := dfx.h.endAndCleanup(context.Background(), row.ID, interpret.EndReasonAPIStop, "", true)
	if err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	if got := dfx.fdb.get(row.ID); got.Status != interpret.StatusEnding {
		t.Fatalf("Wrong match. a failed restore must keep the row ending, got: %s", got.Status)
	}

	// the join channel is back: the next pass finishes the end
	dfx.fm.mu.Lock()
	dfx.fm.joinVolumeErr = nil
	dfx.fm.mu.Unlock()
	if err := dfx.h.cleanup(context.Background(), row.ID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got := dfx.fdb.get(row.ID); got.Status != interpret.StatusEnded {
		t.Errorf("Wrong match. expect: ended, got: %s", got.Status)
	}
	if dfx.fc.flowCount() != 0 {
		t.Errorf("Wrong match. flow keys are left: %d", dfx.fc.flowCount())
	}
}

// A row of the previous image (no direction) is cleaned up as an out row: nothing is asked of the join channel.
func Test_cleanup_oldRowWithoutDirectionIsOut(t *testing.T) {
	dfx := newDirFixture(t)

	row := testRowMedia(interpret.StatusProgressing)
	row.Direction = ""
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	if won, err := dfx.h.endAndCleanup(context.Background(), row.ID, interpret.EndReasonAPIStop, "", true); err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	if v := dfx.fm.volumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
		t.Errorf("Wrong match. the call volume: %v", v)
	}
	if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 0 {
		t.Errorf("Wrong match. the join channel must not be touched: %v", v)
	}
	if !containsID(dfx.fm.stoppedTr, idOriginTr) || !containsID(dfx.fm.deletedSpk, idOriginSpk) {
		t.Errorf("Wrong match. stopped: %v, deleted: %v", dfx.fm.stoppedTr, dfx.fm.deletedSpk)
	}
	if dfx.fc.flowCount() != 0 {
		t.Errorf("Wrong match. flow keys are left: %d", dfx.fc.flowCount())
	}
}

// An in only row has no out column: its cleanup does not touch the volume of the call.
func Test_cleanup_inOnlyRow(t *testing.T) {
	dfx := newDirFixture(t)

	row := testInRowMedia(interpret.StatusProgressing)
	dfx.fdb.rows[row.ID] = row
	dfx.fc.holdKeys(row)

	if won, err := dfx.h.endAndCleanup(context.Background(), row.ID, interpret.EndReasonCallHangup, "", true); err != nil || !won {
		t.Fatalf("Wrong match. expect: true, got: %v, err: %v", won, err)
	}
	if v := dfx.fm.volumeOf(idOriginCall); len(v) != 0 {
		t.Errorf("Wrong match. the call volume must not be touched: %v", v)
	}
	if v := dfx.fm.joinVolumeOf(idOriginCall); len(v) != 1 || v[0] != 0 {
		t.Errorf("Wrong match. the join volume: %v", v)
	}
	if !containsID(dfx.fm.stoppedTr, idInTr) || !containsID(dfx.fm.deletedSpk, idInSpk) {
		t.Errorf("Wrong match. stopped: %v, deleted: %v", dfx.fm.stoppedTr, dfx.fm.deletedSpk)
	}
	if got := dfx.fdb.get(row.ID); got.Status != interpret.StatusEnded {
		t.Errorf("Wrong match. expect: ended, got: %s", got.Status)
	}
}

// release removes the session from both event sets and its flow keys, and a key of another session stays.
func Test_release_removesEveryKey(t *testing.T) {
	dfx := newDirFixture(t)

	row := testBothRowMedia(interpret.StatusEnding)
	dfx.fc.holdKeys(row)
	dfx.fc.preloadConfbridge(idConfbridge, row.ID) // a row that was in both sets by a mistake is cleaned too
	other := tid(77)
	dfx.fc.preloadConfbridge(idConfbridge, other)

	dfx.h.release(context.Background(), row)

	if dfx.fc.confbridgeHas(idConfbridge, row.ID) || dfx.fc.confbridgeDirHas(idConfbridge, row.ID) {
		t.Errorf("Wrong match. the row is left in an event set")
	}
	if !dfx.fc.confbridgeHas(idConfbridge, other) {
		t.Errorf("Wrong match. the other session must stay in the set")
	}
	if dfx.fc.flowCount() != 0 {
		t.Errorf("Wrong match. flow keys are left: %d", dfx.fc.flowCount())
	}
	if _, ok := dfx.fc.callHolder(idOriginCall); ok {
		t.Errorf("Wrong match. the call key is left")
	}

	// the release is a compare delete: the flow key of another session stays
	dfx.fc.preloadFlow(idOriginCall, idPeerCall, other, 0)
	dfx.h.release(context.Background(), row)
	if v, ok := dfx.fc.flowHolder(idOriginCall, idPeerCall); !ok || v != other {
		t.Errorf("Wrong match. the flow key of another session must stay, got: %s, %v", v, ok)
	}
}

// sessionsByConfbridge reads the union of the two sets once per session.
func Test_sessionsByConfbridge_union(t *testing.T) {
	dfx := newDirFixture(t)

	outRow := testRowMedia(interpret.StatusProgressing)
	inRow := testInRowMedia(interpret.StatusProgressing)
	inRow.ID = tid(41)
	bothRow := testBothRowMedia(interpret.StatusProgressing)
	bothRow.ID = tid(42)
	for _, r := range []*interpret.Interpret{outRow, inRow, bothRow} {
		dfx.fdb.rows[r.ID] = r
	}
	dfx.fc.preloadConfbridge(idConfbridge, outRow.ID)
	dfx.fc.preloadConfbridge(idConfbridge, bothRow.ID) // in both sets: one row
	dfx.fc.mu.Lock()
	dfx.fc.confbridgeDir[idConfbridge] = map[uuid.UUID]bool{inRow.ID: true, bothRow.ID: true, tid(99): true} // tid(99) has no row
	dfx.fc.mu.Unlock()

	rows, err := dfx.h.sessionsByConfbridge(context.Background(), idConfbridge)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	got := map[uuid.UUID]int{}
	for _, r := range rows {
		got[r.ID]++
	}
	if len(rows) != 3 || got[outRow.ID] != 1 || got[inRow.ID] != 1 || got[bothRow.ID] != 1 {
		t.Errorf("Wrong match. expect: the three rows once, got: %v", got)
	}
}

// ---------------------------------------------------------------------------
// the limit (AC12): a both session uses two slots
// ---------------------------------------------------------------------------

func Test_Create_limitWeight(t *testing.T) {
	tests := []struct {
		name string

		direction interpret.Direction
		count     int

		expectOK bool
	}{
		{"out at the limit", interpret.DirectionOut, 9, true},
		{"out over the limit", interpret.DirectionOut, 10, false},
		{"in at the limit", interpret.DirectionIn, 9, true},
		{"both at the limit", interpret.DirectionBoth, 8, true},
		{"both one over the limit", interpret.DirectionBoth, 9, false},
		{"both over the limit", interpret.DirectionBoth, 10, false},
		{"empty direction is one slot", "", 9, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(tt.count, nil)

			opts := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: tt.direction}

			if !tt.expectOK {
				// strict: nothing is created or reserved after the limit
				res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts)
				if res != nil {
					t.Fatalf("Wrong match. expect: nil, got: %+v", res)
				}
				assertErr(t, err, cerrors.StatusResourceExhausted, "TOO_MANY_SESSIONS")
				return
			}

			fx.sequenceUUIDs(idSession, idOriginTr, idInTr)
			fx.useFakeDB()
			fx.useFakeCache()
			fx.useFakeMedia()
			if res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, opts); err != nil || res == nil {
				t.Fatalf("Wrong match. expect: ok, got: %v, %v", res, err)
			}
		})
	}
}

func Test_CreateForConfbridge_limitWeight(t *testing.T) {
	both := interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth}
	out := interpret.Options{Language: "en-US", PeerLanguage: "es-ES"}
	bad := interpret.Options{Language: "en-US", PeerLanguage: "en-US", Direction: interpret.DirectionBoth} // invalid: counts for nothing

	tests := []struct {
		name string

		count  int
		origin *interpret.Options
		peer   *interpret.Options

		expectFailedRows int
	}{
		{"one both row fits", 8, &both, nil, 0},
		{"one both row does not fit", 9, &both, nil, 1},
		{"the weights add up (both and out, 3 slots)", 8, &both, &out, 2},
		{"the weights add up and fit", 7, &both, &out, 0},
		{"an invalid row does not count against the limit", 8, &bad, &out, 1},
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
			// the origin call rings, nobody has answered
			fx.stubCalls(cbConnect(map[string]uuid.UUID{"a": idOriginCall}), mkCall(idOriginCall, cmcall.StatusRinging))

			rows, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.origin, tt.peer)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			failed := 0
			for _, r := range rows {
				if r.Status == interpret.StatusFailed {
					failed++
				}
			}
			if failed != tt.expectFailedRows {
				t.Errorf("Wrong match. expect %d failed rows, got: %d of %d", tt.expectFailedRows, failed, len(rows))
			}
		})
	}
}

// ---------------------------------------------------------------------------
// newRow and createFailed
// ---------------------------------------------------------------------------

func Test_newRow_directionAndVoice(t *testing.T) {
	tests := []struct {
		name string
		opts interpret.Options

		expectDirection interpret.Direction
	}{
		{"empty is stored as out", interpret.Options{}, interpret.DirectionOut},
		{"in", interpret.Options{Direction: interpret.DirectionIn, VoiceID: "v1"}, interpret.DirectionIn},
		{"both", interpret.Options{Direction: interpret.DirectionBoth, VoiceID: "v1", PeerVoiceID: "v2"}, interpret.DirectionBoth},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession)

			row := fx.h.newRow(idCustomer, idActiveflow, idConfbridge, idOriginCall, tt.opts)
			if row.Direction != tt.expectDirection || row.VoiceID != tt.opts.VoiceID || row.PeerVoiceID != tt.opts.PeerVoiceID {
				t.Errorf("Wrong match. got: %+v", row)
			}
			if row.Status != interpret.StatusInitiating || row.ID != idSession || row.CustomerID != idCustomer {
				t.Errorf("Wrong match. got: %+v", row)
			}
		})
	}
}

func Test_createFailed_storesNormalizedValues(t *testing.T) {
	long := strings.Repeat("v", 200)

	tests := []struct {
		name string
		opts interpret.Options

		expectDirection interpret.Direction
		expectVoice     string
		expectPeerVoice string
		expectInMessage string
	}{
		{
			name:            "an invalid direction is stored as out",
			opts:            interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: "sideways", VoiceID: "ok-voice", PeerVoiceID: "ok-peer"},
			expectDirection: interpret.DirectionOut, expectVoice: "ok-voice", expectPeerVoice: "ok-peer", expectInMessage: "direction",
		},
		{
			name:            "a voice that is too long is dropped",
			opts:            interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, VoiceID: long, PeerVoiceID: long},
			expectDirection: interpret.DirectionBoth, expectVoice: "", expectPeerVoice: "", expectInMessage: "voice id",
		},
		{
			name:            "a voice with invalid characters is dropped, the other voice stays",
			opts:            interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, VoiceID: "bad voice!", PeerVoiceID: "good"},
			expectDirection: interpret.DirectionBoth, expectVoice: "", expectPeerVoice: "good", expectInMessage: "voice id",
		},
		{
			name:            "a voice that the direction does not use is stored as asked, the reason is in the message",
			opts:            interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionIn, PeerVoiceID: "good"},
			expectDirection: interpret.DirectionIn, expectVoice: "", expectPeerVoice: "good", expectInMessage: "not used",
		},
		{
			name:            "an empty direction is stored as out",
			opts:            interpret.Options{Language: "en-US", PeerLanguage: "en-US"},
			expectDirection: interpret.DirectionOut, expectInMessage: "different",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.sequenceUUIDs(idSession)
			fdb := fx.useFakeDB()
			fx.useFakeCache()
			fx.useFakeMedia()
			tm := testNow
			fx.util.EXPECT().TimeNow().Return(&tm).AnyTimes()

			rows, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &tt.opts, nil)
			if err != nil || len(rows) != 1 {
				t.Fatalf("Wrong match. expect: one failed row, got: %v, %v", rows, err)
			}

			got := fdb.get(rows[0].ID)
			if got.Status != interpret.StatusFailed || got.EndReason != interpret.EndReasonStartFailed {
				t.Errorf("Wrong match. expect: failed/start_failed, got: %s/%s", got.Status, got.EndReason)
			}
			if got.Direction != tt.expectDirection || got.VoiceID != tt.expectVoice || got.PeerVoiceID != tt.expectPeerVoice {
				t.Errorf("Wrong match. direction: %q, voice: %q, peer voice: %q", got.Direction, got.VoiceID, got.PeerVoiceID)
			}
			if !strings.Contains(got.ErrorMessage, tt.expectInMessage) {
				t.Errorf("Wrong match. expect %q in: %s", tt.expectInMessage, got.ErrorMessage)
			}
		})
	}
}
